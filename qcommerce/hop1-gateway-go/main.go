package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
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

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func genReqID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "qc_" + hex.EncodeToString(b)
}

func writeFailure(w http.ResponseWriter, httpStatus int, env CheckoutEnvelope, hopName, msg string) {
	env.StatusCode = 1
	env.FailedHop = hopName
	env.Error = msg
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(httpStatus)
	_ = json.NewEncoder(w).Encode(env)
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	listenAddr := envOrDefault("LISTEN_ADDR", "127.0.0.1:8091")
	nextHopURL := envOrDefault("HOP2_URL", "http://127.0.0.1:8092/internal/cart")

	client := &http.Client{Timeout: 4000 * time.Millisecond}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})

	mux.HandleFunc("POST /api/v1/checkout", func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		r.Body = http.MaxBytesReader(w, r.Body, 256<<10)

		var env CheckoutEnvelope
		if err := json.NewDecoder(r.Body).Decode(&env); err != nil {
			writeFailure(w, http.StatusBadRequest, env, "hop1-gateway", "invalid JSON payload")
			return
		}

		if env.RequestID == "" {
			if hdr := r.Header.Get("X-Request-ID"); hdr != "" {
				env.RequestID = hdr
			} else {
				env.RequestID = genReqID()
			}
		}

		if env.CustomerID == "" || env.Pincode == "" || env.SKU == "" || env.Qty <= 0 || env.AmountINR <= 0 || env.PaymentToken == "" {
			writeFailure(w, http.StatusBadRequest, env, "hop1-gateway", "missing required checkout fields")
			return
		}

		bodyBytes, _ := json.Marshal(env)
		req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, nextHopURL, bytes.NewReader(bodyBytes))
		if err != nil {
			writeFailure(w, http.StatusInternalServerError, env, "hop1-gateway", "failed to construct hop2 request")
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Request-ID", env.RequestID)

		resp, err := client.Do(req)
		if err != nil {
			slog.Error("hop2 call failed", "request_id", env.RequestID, "error", err)
			writeFailure(w, http.StatusBadGateway, env, "hop2-darkstore", err.Error())
			return
		}
		defer resp.Body.Close()

		var downstream CheckoutEnvelope
		if err := json.NewDecoder(resp.Body).Decode(&downstream); err != nil {
			writeFailure(w, http.StatusBadGateway, env, "hop2-darkstore", "malformed response from hop2")
			return
		}

		hop1Trace := HopTrace{
			Hop:        1,
			Service:    "hop1-gateway-go",
			PID:        os.Getpid(),
			LatencyMS:  time.Since(start).Milliseconds(),
			StatusCode: 0,
		}
		downstream.Hops = append([]HopTrace{hop1Trace}, downstream.Hops...)

		if downstream.StatusCode != 0 || len(downstream.Hops) != 5 {
			if downstream.StatusCode == 0 {
				downstream.StatusCode = 1
				downstream.FailedHop = "chain-verification"
				downstream.Error = "incomplete hop traversal"
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_ = json.NewEncoder(w).Encode(downstream)
			return
		}

		slog.Info("checkout completed", "request_id", downstream.RequestID, "order_id", downstream.OrderID, "hops", len(downstream.Hops))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(downstream)
	})

	srv := &http.Server{Addr: listenAddr, Handler: mux, ReadHeaderTimeout: 3 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		slog.Info("hop1-gateway starting", "addr", listenAddr, "next", nextHopURL)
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
