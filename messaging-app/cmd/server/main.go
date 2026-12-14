package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

type Message struct {
	Sender  string `json:"sender"`
	Room    string `json:"room"`
	Content string `json:"content"`
	SentAt  string `json:"sent_at"`
}

var (
	upgrader = websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}
	clientsMu sync.RWMutex
	clients   = make(map[*websocket.Conn]bool)
	db        *pgxpool.Pool
	rdb       *redis.Client
)

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	ctx := context.Background()

	pgURL := envOr("DATABASE_URL", "postgres://msgd:msgd_pass@127.0.0.1:5432/msgd")
	redisAddr := envOr("REDIS_ADDR", "127.0.0.1:6379")
	listenAddr := envOr("LISTEN_ADDR", "127.0.0.1:8080")

	var err error
	db, err = pgxpool.New(ctx, pgURL)
	if err != nil {
		log.Fatalf("postgres connect failed: %v", err)
	}
	defer db.Close()

	rdb = redis.NewClient(&redis.Options{Addr: redisAddr})
	if err := rdb.Ping(ctx).Err(); err != nil {
		log.Fatalf("redis ping failed: %v", err)
	}

	// Ensure table exists
	_, err = db.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS messages (
			id BIGSERIAL PRIMARY KEY,
			room TEXT NOT NULL,
			sender TEXT NOT NULL,
			content TEXT NOT NULL,
			sent_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
	`)
	if err != nil {
		log.Fatalf("schema init failed: %v", err)
	}

	// Fan-out Redis Pub/Sub messages to all connected WebSocket clients
	go subscribeAndBroadcast(ctx)

	http.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})

	http.HandleFunc("/ws", handleWS)

	log.Printf("msgd listening on %s", listenAddr)
	log.Fatal(http.ListenAndServe(listenAddr, nil))
}

func handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("upgrade error: %v", err)
		return
	}
	defer func() {
		clientsMu.Lock()
		delete(clients, conn)
		clientsMu.Unlock()
		_ = conn.Close()
	}()

	clientsMu.Lock()
	clients[conn] = true
	clientsMu.Unlock()

	for {
		var msg Message
		if err := conn.ReadJSON(&msg); err != nil {
			break
		}
		if msg.Room == "" {
			msg.Room = "general"
		}
		msg.SentAt = time.Now().UTC().Format(time.RFC3339)

		// 1. Persist to PostgreSQL
		_, err := db.Exec(context.Background(),
			`INSERT INTO messages (room, sender, content) VALUES ($1, $2, $3)`,
			msg.Room, msg.Sender, msg.Content,
		)
		if err != nil {
			log.Printf("db insert error: %v", err)
			continue
		}

		// 2. Publish to Redis so all app nodes broadcast it
		payload, _ := json.Marshal(msg)
		if err := rdb.Publish(context.Background(), "chat:broadcast", payload).Err(); err != nil {
			log.Printf("redis publish error: %v", err)
		}
	}
}

func subscribeAndBroadcast(ctx context.Context) {
	sub := rdb.Subscribe(ctx, "chat:broadcast")
	defer sub.Close()

	for redisMsg := range sub.Channel() {
		clientsMu.RLock()
		for conn := range clients {
			if err := conn.WriteMessage(websocket.TextMessage, []byte(redisMsg.Payload)); err != nil {
				log.Printf("ws write error: %v", err)
			}
		}
		clientsMu.RUnlock()
	}
}
