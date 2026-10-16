package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"harbor-asset/internal/api"
	"harbor-asset/internal/auth"
	"harbor-asset/internal/library"
	"harbor-asset/internal/nexus"
	"harbor-asset/internal/store"
	"harbor-asset/internal/vendor"
)

func main() {
	addr := env("ADDR", "127.0.0.1:8080")
	dataFile := env("DATA_FILE", "data/harbor.db")
	images, err := library.Open(env("IMAGE_DIR", "images"))
	if err != nil {
		log.Fatalf("open images: %v", err)
	}
	nexusFiles, err := nexus.OpenFiles(env("NEXUS_DIR", "nexus"))
	if err != nil {
		log.Fatalf("open nexus: %v", err)
	}
	st, err := store.Open(dataFile)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	user, pass, err := auth.EnsureAccount(st, env("AUTH_USER", "admin"))
	if err != nil {
		log.Fatalf("account: %v", err)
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
			Stream: env("SHODAN_STREAM_BASE", ""),
			Trends: env("SHODAN_TRENDS_BASE", ""),
			FOFA:   env("FOFA_BASE", ""),
			Hunter: env("HUNTER_BASE", ""),
		},
		Images:  images,
		Nexus:   nexusFiles,
		Resolve: true,
	})
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	fmt.Printf("登录账号 %s\n", user)
	fmt.Printf("登录密码 %s\n", pass)
	log.Printf("登录账号 %s", user)
	log.Printf("登录密码 %s", pass)
	log.Printf("数据文件 %s", dataFile)
	log.Printf("制品目录 %s", images.Dir())
	log.Printf("Nexus 目录 %s", nexusFiles.Dir())
	log.Printf("harbor-asset listening on http://%s", addr)
	log.Fatal(srv.ListenAndServe())
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
