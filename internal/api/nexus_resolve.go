package api

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"sync"
	"time"

	"harbor-asset/internal/nexus"
)

func nexusProbeClient() *http.Client {
	return &http.Client{
		Timeout: 8 * time.Second,
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout:   5 * time.Second,
			ResponseHeaderTimeout: 6 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
			ForceAttemptHTTP2:     true,
			TLSClientConfig: &tls.Config{
				MinVersion:         tls.VersionTLS12,
				InsecureSkipVerify: true,
			},
		},
	}
}

func (s *server) nexusHTTP(timeout time.Duration) *http.Client {
	base := s.nexusClient
	if base == nil {
		base = s.client
	}
	if base == nil || timeout <= 0 {
		return base
	}
	copy := *base
	copy.Timeout = timeout
	return &copy
}

func (s *server) resolveNexus() {
	for {
		batch, err := s.store.NextNexus(32)
		if err != nil || len(batch) == 0 {
			time.Sleep(5 * time.Second)
			continue
		}
		var wg sync.WaitGroup
		sem := make(chan struct{}, 16)
		for _, project := range batch {
			wg.Add(1)
			sem <- struct{}{}
			go func(project nexus.Project) {
				defer wg.Done()
				defer func() { <-sem }()
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				s.finishNexus(ctx, project)
			}(project)
		}
		wg.Wait()
	}
}

func (s *server) finishNexus(ctx context.Context, project nexus.Project) {
	assets, drop, err := nexus.PromoteOrigin(ctx, s.nexusHTTP(8*time.Second), project.Origin, project.Company, project.Domains)
	if err != nil && !drop {
		removed, _ := s.store.RetryNexus(project.ID)
		if removed {
			_ = s.store.AddNexusCheck(project.Origin, "failed", err.Error(), 0)
		}
		return
	}
	n := 0
	for _, asset := range assets {
		if _, upErr := s.store.UpsertNexusRepo(asset); upErr != nil {
			_, _ = s.store.RetryNexus(project.ID)
			return
		}
		n++
	}
	if dropErr := s.store.DropNexus(project.ID); dropErr != nil {
		return
	}
	if err != nil {
		_ = s.store.AddNexusCheck(project.Origin, "failed", err.Error(), 0)
		return
	}
	if n == 0 {
		_ = s.store.AddNexusCheck(project.Origin, "empty", "", 0)
		return
	}
	_ = s.store.AddNexusCheck(project.Origin, "confirmed", "", n)
}
