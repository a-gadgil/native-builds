package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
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

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	listenAddr := envOrDefault("LISTEN_ADDR", "127.0.0.1:8095")
	pgDSN := envOrDefault("POSTGRES_DSN", "postgresql://appuser:apppass@127.0.0.1:5432/appdb")

	poolCfg, err := pgxpool.ParseConfig(pgDSN)
	if err != nil {
		slog.Error("invalid POSTGRES_DSN", "error", err)
		os.Exit(1)
	}
	poolCfg.MaxConns = 4

	pool, err := pgxpool.NewWithConfig(context.Background(), poolCfg)
	if err != nil {
		slog.Error("failed to create pgx pool", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 1*time.Second)
		defer cancel()
		if err := pool.Ping(ctx); err != nil {
			http.Error(w, "postgres unreachable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})

	mux.HandleFunc("POST /internal/orders", func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		var env CheckoutEnvelope
		if err := json.NewDecoder(r.Body).Decode(&env); err != nil {
			http.Error(w, "invalid JSON at hop5", http.StatusBadRequest)
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 900*time.Millisecond)
		defer cancel()

		var orderID int64
		err := pool.QueryRow(
			ctx,
			`INSERT INTO qc_orders (request_id, customer_id, store_id, sku, qty, amount_inr, reservation_id, payment_ref, status_code)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 0)
			 ON CONFLICT (request_id) DO UPDATE SET status_code = 0
			 RETURNING id`,
			env.RequestID, env.CustomerID, env.StoreID, env.SKU, env.Qty, env.AmountINR, env.ReservationID, env.PaymentRef,
		).Scan(&orderID)
		if err != nil {
			slog.Error("postgres order commit failed", "request_id", env.RequestID, "error", err)
			env.StatusCode = 1
			env.FailedHop = "hop5-orders-go"
			env.Error = "database commit failed: " + err.Error()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_ = json.NewEncoder(w).Encode(env)
			return
		}

		env.OrderID = orderID
		env.StatusCode = 0
		env.Hops = []HopTrace{
			{
				Hop:        5,
				Service:    "hop5-orders-go",
				PID:        os.Getpid(),
				LatencyMS:  time.Since(start).Milliseconds(),
				StatusCode: 0,
			},
		}

		slog.Info("order persisted", "request_id", env.RequestID, "order_id", orderID, "store_id", env.StoreID)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(env)
	})

	srv := &http.Server{Addr: listenAddr, Handler: mux, ReadHeaderTimeout: 3 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		slog.Info("hop5-orders starting", "addr", listenAddr)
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
