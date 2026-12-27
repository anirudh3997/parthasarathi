package server

import (
	"net/http"

	"github.com/anirudh3997/parthasarathi/internal/app"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
)

func NewRouter(db *pgxpool.Pool, cfg app.Config, riverClient *river.Client[pgx.Tx]) http.Handler {
	r := chi.NewRouter()

	appServer := app.NewServer(db, cfg, riverClient)

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{\"status\":\"healthy\"}`))
	})

	r.Post("/webhook/telegram", appServer.HandleWebhook)

	return r
}
