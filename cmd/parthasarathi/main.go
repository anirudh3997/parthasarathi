package main

import (
	"context"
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
			appPassword = "app_secure_password"
		}
		if err := postgres.RunMigrations(ctx, databaseURL, appPassword); err != nil {
			log.Fatalf("FATAL: migration failed: %v", err)
		}
		log.Println("Migrations completed successfully.")

	case "serve":
		log.Println("Connecting to PostgreSQL and running migrations...")
		appPassword := os.Getenv("APP_DB_PASSWORD")
		if appPassword == "" {
			appPassword = "app_secure_password"
		}
		if err := postgres.RunMigrations(ctx, databaseURL, appPassword); err != nil {
			log.Fatalf("FATAL: startup migration failed: %v", err)
		}

		// Connect as app role for serving requests
		appConnURL := os.Getenv("APP_DATABASE_URL")
		if appConnURL == "" {
			appConnURL = "postgres://parthasarathi_app:" + appPassword + "@" + parseHostFromURL(databaseURL) + "/parthasarathi?sslmode=disable"
		}

		pool, err := postgres.NewPool(context.Background(), appConnURL)
		if err != nil {
			log.Fatalf("FATAL: failed to connect to database as app role: %v", err)
		}
		defer pool.Close()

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
