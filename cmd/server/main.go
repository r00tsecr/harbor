package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"harbor-asset/internal/api"
	"harbor-asset/internal/auth"
	"harbor-asset/internal/store"
	"harbor-asset/internal/vendor"
)

func main() {
	addr := env("ADDR", "127.0.0.1:8080")
	dataFile := env("DATA_FILE", "data/assets.json")
	user := env("AUTH_USER", "admin")
	pass := env("AUTH_PASS", "")

	st, err := store.Open(dataFile)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	mgr, err := auth.New(user, pass)
	if err != nil {
		log.Fatalf("auth: %v", err)
	}
	handler := api.New(api.Config{
		Store:   st,
		Auth:    mgr,
		ICPBase: env("ICP_BASE", ""),
		Bases: vendor.Bases{
			Shodan: env("SHODAN_BASE", ""),
			FOFA:   env("FOFA_BASE", ""),
			Hunter: env("HUNTER_BASE", ""),
		},
	})
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("harbor-asset listening on http://%s", addr)
	log.Fatal(srv.ListenAndServe())
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
