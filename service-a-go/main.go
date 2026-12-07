package main

import (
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

	"github.com/redis/go-redis/v9"
)

type EventRequest struct {
	EventID   string          `json:"event_id,omitempty"`
	EventType string          `json:"event_type"`
	Payload   json.RawMessage `json:"payload"`
}

func envOrDefault(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}

func generateEventID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "evt_" + hex.EncodeToString(b)
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	listenAddr := envOrDefault("LISTEN_ADDR", "127.0.0.1:8081")
	redisAddr := envOrDefault("REDIS_ADDR", "127.0.0.1:6379")
	streamKey := envOrDefault("REDIS_STREAM", "events:stream")

	rdb := redis.NewClient(&redis.Options{
		Addr:         redisAddr,
		DialTimeout:  2 * time.Second,
		ReadTimeout:  2 * time.Second,
		WriteTimeout: 2 * time.Second,
	})
	defer rdb.Close()

	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 1*time.Second)
		defer cancel()
		if err := rdb.Ping(ctx).Err(); err != nil {
			http.Error(w, "redis unreachable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})

	mux.HandleFunc("POST /events", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1 MB max payload

		var req EventRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid JSON body", http.StatusBadRequest)
			return
		}
		if req.EventType == "" || len(req.Payload) == 0 {
			http.Error(w, "event_type and payload are required", http.StatusBadRequest)
			return
		}
		if req.EventID == "" {
			req.EventID = generateEventID()
		}

		receivedAt := time.Now().UTC().Format(time.RFC3339Nano)

		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()

		streamID, err := rdb.XAdd(ctx, &redis.XAddArgs{
			Stream: streamKey,
			MaxLen: 100000,
			Approx: true,
			Values: map[string]any{
				"event_id":    req.EventID,
				"event_type":  req.EventType,
				"payload":     string(req.Payload),
				"received_at": receivedAt,
			},
		}).Result()
		if err != nil {
			slog.Error("failed to enqueue event", "error", err, "event_id", req.EventID)
			http.Error(w, "broker write failed", http.StatusBadGateway)
			return
		}

		slog.Info("event enqueued", "event_id", req.EventID, "stream_id", streamID, "event_type", req.EventType)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status":    "accepted",
		"version":   "v2",
			"event_id":  req.EventID,
			"stream_id": streamID,
		})
	})

	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		slog.Info("service-a starting", "listen_addr", listenAddr, "redis_addr", redisAddr, "stream", streamKey)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server error", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	slog.Info("shutdown signal received, draining connections")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("graceful shutdown failed", "error", err)
	}
	slog.Info("service-a stopped cleanly")
}
