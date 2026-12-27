package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/anirudh3997/parthasarathi/internal/adapters/postgres"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Println("Usage: parthasarathi [serve|worker|migrate]")
		os.Exit(1)
	}

	mode := os.Args[1]
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	databaseURL := os.Getenv("DATABASE_URL")

	switch mode {
	case "serve":
		log.Printf("Starting Parthasarathi server on port %s...", port)
		if databaseURL != "" {
			ctx := context.Background()
			pool, err := postgres.NewPool(ctx, databaseURL)
			if err != nil {
				log.Printf("Warning: failed to connect to database: %v", err)
			} else {
				defer pool.Close()
				log.Println("Database connection pool established successfully with RLS support.")
			}
		}

		http.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"healthy","service":"parthasarathi"}`))
		})

		log.Fatal(http.ListenAndServe(":"+port, nil))

	case "worker":
		log.Println("Starting Parthasarathi background worker...")
		select {}

	case "migrate":
		log.Println("Running database migrations...")
		// Migration runner logic

	default:
		fmt.Printf("Unknown mode: %s\n", mode)
		os.Exit(1)
	}
}
