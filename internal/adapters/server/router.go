package server

import (
	"context"
	"net/http"

	"github.com/anirudh3997/parthasarathi/internal/app"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func NewRouter(db *pgxpool.Pool, cfg app.Config) http.Handler {
	r := chi.NewRouter()

	appServer := app.NewServer(db, cfg)

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"healthy"}`))
	})

	r.Post("/webhook/telegram", appServer.HandleWebhook)

	return r
}
