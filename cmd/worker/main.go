package main

import (
	"context"
	"database/sql"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/lib/pq"
)

func main() {
	dsn := os.Getenv("DATABASE_URL")
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		log.Fatalf("db open: %v", err)
	}
	defer db.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Println("order-worker started")
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Println("SIGTERM received, shutting down cleanly")
			return
		case <-ticker.C:
			processOne(ctx, db)
		}
	}
}

func processOne(ctx context.Context, db *sql.DB) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		log.Printf("tx begin: %v", err)
		return
	}
	defer tx.Rollback()

	var id int64
	var item string
	err = tx.QueryRowContext(ctx, `
		SELECT id, item FROM orders
		WHERE status = 'PENDING'
		ORDER BY created_at
		FOR UPDATE SKIP LOCKED
		LIMIT 1
	`).Scan(&id, &item)
	if err == sql.ErrNoRows {
		return
	} else if err != nil {
		log.Printf("select pending: %v", err)
		return
	}

	log.Printf("processing order %d (%s)", id, item)
	_, err = tx.ExecContext(ctx,
		"UPDATE orders SET status = 'COMPLETED', updated_at = NOW() WHERE id = $1",
		id,
	)
	if err != nil {
		log.Printf("update order %d: %v", id, err)
		return
	}
	if err := tx.Commit(); err != nil {
		log.Printf("tx commit: %v", err)
	}
}
