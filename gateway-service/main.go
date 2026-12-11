package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	listenAddr := os.Getenv("LISTEN_ADDR")
	if listenAddr == "" {
		listenAddr = "0.0.0.0:8080"
	}

	upstreamRaw := os.Getenv("ORDER_SERVICE_URL")
	if upstreamRaw == "" {
		upstreamRaw = "http://127.0.0.1:8081"
	}

	upstreamURL, err := url.Parse(upstreamRaw)
	if err != nil {
		log.Fatalf("[gateway-service] Invalid ORDER_SERVICE_URL: %v", err)
	}

	proxy := httputil.NewSingleHostReverseProxy(upstreamURL)
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		log.Printf("[gateway-service] Upstream error on %s %s: %v", r.Method, r.URL.Path, err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "upstream order-service unavailable"})
	}

	mux := http.NewServeMux()

	// Gateway edge health endpoint
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status":  "ok",
			"service": "gateway-service",
			"version": "v1.0.1"
		})
	})

	// Proxy all /api/v1/* critical-path traffic to order-service
	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		proxy.ServeHTTP(w, r)
		log.Printf("[gateway-service] %s %s -> %s (%s)", r.Method, r.URL.Path, upstreamURL.Host, time.Since(start))
	})

	srv := &http.Server{
		Addr:         listenAddr,
		Handler:      mux,
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Graceful shutdown on SIGTERM/SIGINT from systemd
	go func() {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
		sig := <-sigCh
		log.Printf("[gateway-service] Received %s, draining active connections...", sig)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			log.Printf("[gateway-service] Forced shutdown error: %v", err)
		}
	}()

	log.Printf("[gateway-service] Listening on %s -> proxying /api/v1/* to %s", listenAddr, upstreamURL)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("[gateway-service] Server failed: %v", err)
	}
	log.Println("[gateway-service] Clean shutdown complete.")
}
