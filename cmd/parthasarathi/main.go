package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/anirudh3997/parthasarathi/internal/adapters/postgres"
	"github.com/anirudh3997/parthasarathi/internal/adapters/server"
	"github.com/anirudh3997/parthasarathi/internal/adapters/worker"
	"github.com/anirudh3997/parthasarathi/internal/app"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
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

	webhookSecret := os.Getenv("TELEGRAM_WEBHOOK_SECRET")
	botToken := os.Getenv("TELEGRAM_BOT_TOKEN")
	botIDStr := os.Getenv("TELEGRAM_BOT_ID")
	var botID int64
	if botIDStr != "" {
		botID, _ = strconv.ParseInt(botIDStr, 10, 64)
	}
	allowedUsersStr := os.Getenv("TELEGRAM_ALLOWED_USERS")
	var allowedUsers []int64
	for _, u := range strings.Split(allowedUsersStr, ",") {
		if strings.TrimSpace(u) != "" {
			if id, err := strconv.ParseInt(strings.TrimSpace(u), 10, 64); err == nil {
				allowedUsers = append(allowedUsers, id)
			}
		}
	}

	agentGateway := os.Getenv("AGENT_GATEWAY_URL")
	if agentGateway == "" {
		agentGateway = "http://localhost:8081"
	}
	primaryModel := os.Getenv("PRIMARY_MODEL")
	if primaryModel == "" {
		primaryModel = "gpt-4"
	}
	fallbackModel := os.Getenv("FALLBACK_MODEL")

	cfg := app.Config{
		WebhookSecret: webhookSecret,
		AllowedUsers:  allowedUsers,
		BotToken:      botToken,
		BotID:         botID,
		AgentGateway:  agentGateway,
		PrimaryModel:  primaryModel,
		FallbackModel: fallbackModel,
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

		dbStd, err := sql.Open("pgx", databaseURL)
		if err != nil {
			log.Fatalf("FATAL: failed to open standard sql db for privilege check: %v", err)
		}
		defer dbStd.Close()

		if err := postgres.VerifyNonSuperuser(ctx, dbStd); err != nil {
			log.Fatalf("FATAL: security violation: %v", err)
		}

		// Initialize River client for InsertTx
		riverClient, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
			Schema: "river",
		})
		if err != nil {
			log.Fatalf("FATAL: failed to initialize River client: %v", err)
		}

		handler := server.NewRouter(pool, cfg, riverClient)

		log.Printf("Starting Parthasarathi server on port %s...", port)
		log.Fatal(http.ListenAndServe(":"+port, handler))

	case "worker":
		log.Println("Starting Parthasarathi River worker...")
		pool, err := postgres.NewPool(context.Background(), databaseURL)
		if err != nil {
			log.Fatalf("FATAL: failed to connect to database: %v", err)
		}
		defer pool.Close()

		workers := river.NewWorkers()
		pmWorker := worker.NewProcessMessageWorker(pool, agentGateway, botToken, primaryModel, fallbackModel)
		if err := river.AddWorkerSafely(workers, pmWorker); err != nil {
			log.Fatalf("FATAL: failed to register worker: %v", err)
		}

		riverClient, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
			Workers: workers,
			Queues: map[string]river.QueueConfig{
				"default": {MaxWorkers: 5},
			},
			Schema: "river",
		})
		if err != nil {
			log.Fatalf("FATAL: failed to create worker River client: %v", err)
		}

		ctxRun, cancelRun := context.WithCancel(context.Background())
		defer cancelRun()

		if err := riverClient.Start(ctxRun); err != nil {
			log.Fatalf("FATAL: failed to start River worker client: %v", err)
		}
		log.Println("River worker started successfully.")

		<-riverClient.Stopped()
		log.Println("River worker stopped.")

	default:
		fmt.Printf("Unknown mode: %s\n", mode)
		os.Exit(1)
	}
}
