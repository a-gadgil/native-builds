package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
)

type HopTrace struct {
	Hop        int    `json:"hop"`
	Service    string `json:"service"`
	PID        int    `json:"pid"`
	LatencyMS  int64  `json:"latency_ms"`
	StatusCode int    `json:"status_code"`
}

type CheckoutEnvelope struct {
	RequestID     string     `json:"request_id"`
	CustomerID    string     `json:"customer_id"`
	Pincode       string     `json:"pincode"`
	SKU           string     `json:"sku"`
	Qty           int        `json:"qty"`
	AmountINR     float64    `json:"amount_inr"`
	PaymentToken  string     `json:"payment_token"`
	StoreID       string     `json:"store_id,omitempty"`
	ReservationID string     `json:"reservation_id,omitempty"`
	PaymentRef    string     `json:"payment_ref,omitempty"`
	OrderID       int64      `json:"order_id,omitempty"`
	StatusCode    int        `json:"status_code"`
	FailedHop     string     `json:"failed_hop,omitempty"`
	Error         string     `json:"error,omitempty"`
	Hops          []HopTrace `json:"hops"`
}

// Atomic Lua script: initializes stock to 100 if key is absent, then decrements if sufficient.
var reserveLua = redis.NewScript(`
local key = KEYS[1]
local qty = tonumber(ARGV[1])
if redis.call("EXISTS", key) == 0 then
    redis.call("SET", key, 100)
end
local current = tonumber(redis.call("GET", key))
if current < qty then
    return -1
end
return redis.call("DECRBY", key, qty)
`)

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func genResID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "res_" + hex.EncodeToString(b)
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	listenAddr := envOrDefault("LISTEN_ADDR", "127.0.0.1:8093")
	redisAddr := envOrDefault("REDIS_ADDR", "127.0.0.1:6379")
	hop4URL := envOrDefault("HOP4_URL", "http://127.0.0.1:8094/internal/payment")

	rdb := redis.NewClient(&redis.Options{Addr: redisAddr, DialTimeout: 2 * time.Second})
	defer rdb.Close()

	client := &http.Client{Timeout: 2000 * time.Millisecond}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})

	mux.HandleFunc("POST /internal/inventory", func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		var env CheckoutEnvelope
		if err := json.NewDecoder(r.Body).Decode(&env); err != nil {
			http.Error(w, "invalid JSON at hop3", http.StatusBadRequest)
			return
		}

		stockKey := fmt.Sprintf("qc:stock:%s:%s", env.StoreID, env.SKU)
		ctx, cancel := context.WithTimeout(r.Context(), 1*time.Second)
		remaining, err := reserveLua.Run(ctx, rdb, []string{stockKey}, env.Qty).Int64()
		cancel()

		if err != nil {
			env.StatusCode = 1
			env.FailedHop = "hop3-inventory-go"
			env.Error = "redis stock lock error: " + err.Error()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_ = json.NewEncoder(w).Encode(env)
			return
		}

		if remaining < 0 {
			env.StatusCode = 1
			env.FailedHop = "hop3-inventory-go"
			env.Error = fmt.Sprintf("insufficient stock for %s at %s", env.SKU, env.StoreID)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(env)
			return
		}

		env.ReservationID = genResID()

		bodyBytes, _ := json.Marshal(env)
		req, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, hop4URL, bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Request-ID", env.RequestID)

		resp, err := client.Do(req)
		if err != nil {
			// Compensating rollback: restore reserved stock if downstream hop fails
			_ = rdb.IncrBy(context.Background(), stockKey, int64(env.Qty)).Err()
			env.StatusCode = 1
			env.FailedHop = "hop4-payment-py"
			env.Error = err.Error()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_ = json.NewEncoder(w).Encode(env)
			return
		}
		defer resp.Body.Close()

		var downstream CheckoutEnvelope
		_ = json.NewDecoder(resp.Body).Decode(&downstream)

		if downstream.StatusCode != 0 {
			_ = rdb.IncrBy(context.Background(), stockKey, int64(env.Qty)).Err()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(resp.StatusCode)
			_ = json.NewEncoder(w).Encode(downstream)
			return
		}

		hop3Trace := HopTrace{
			Hop:        3,
			Service:    "hop3-inventory-go",
			PID:        os.Getpid(),
			LatencyMS:  time.Since(start).Milliseconds(),
			StatusCode: 0,
		}
		downstream.Hops = append([]HopTrace{hop3Trace}, downstream.Hops...)

		slog.Info("stock reserved", "request_id", downstream.RequestID, "reservation_id", downstream.ReservationID, "remaining", remaining)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(downstream)
	})

	srv := &http.Server{Addr: listenAddr, Handler: mux, ReadHeaderTimeout: 3 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		slog.Info("hop3-inventory starting", "addr", listenAddr, "next", hop4URL)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server error", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}
