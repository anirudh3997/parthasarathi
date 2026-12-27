package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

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
	if databaseURL == "" {
		log.Fatal("FATAL: DATABASE_URL environment variable is required")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	switch mode {
	case "migrate":
		log.Println("Running database migrations...")
		appPassword := os.Getenv("APP_DB_PASSWORD")
		if appPassword == "" {
			log.Fatal("FATAL: APP_DB_PASSWORD environment variable is required")
		}
		if err := postgres.RunMigrations(ctx, databaseURL, appPassword); err != nil {
			log.Fatalf("FATAL: migration failed: %v", err)
		}
		log.Println("Migrations completed successfully.")

	case "serve":
		log.Println("Connecting to PostgreSQL as app role...")
		pool, err := postgres.NewPool(context.Background(), databaseURL)
		if err != nil {
			log.Fatalf("FATAL: failed to connect to database: %v", err)
		}
		defer pool.Close()

		// Verify non-superuser and no BYPASSRLS
		dbStd, err := sql.Open("pgx", databaseURL)
		if err != nil {
			log.Fatalf("FATAL: failed to open standard sql db for privilege check: %v", err)
		}
		defer dbStd.Close()

		if err := postgres.VerifyNonSuperuser(ctx, dbStd); err != nil {
			log.Fatalf("FATAL: security violation: %v", err)
		}

		log.Printf("Starting Parthasarathi server on port %s...", port)

		http.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
			pingCtx, pingCancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer pingCancel()

			if err := pool.Ping(pingCtx); err != nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				w.Write([]byte(fmt.Sprintf(`{"status":"unhealthy","error":"%v"}`, err)))
				return
			}

			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"healthy","service":"parthasarathi"}`))
		})

		log.Fatal(http.ListenAndServe(":"+port, nil))

	case "worker":
		log.Println("not implemented")
		os.Exit(1)

	default:
		fmt.Printf("Unknown mode: %s\n", mode)
		os.Exit(1)
	}
}

func parseHostFromURL(urlStr string) string {
	if idx := strings.Index(urlStr, "@"); idx != -1 {
		part := urlStr[idx+1:]
		if slash := strings.Index(part, "/"); slash != -1 {
			return part[:slash]
		}
		return part
	}
	return "localhost:5432"
}
