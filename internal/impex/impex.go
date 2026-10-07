// Package impex writes CSV rows and checked vendor hits into the asset store.
package impex

import (
	"context"
	"io"
	"net/http"
	"strings"

	"harbor-asset/internal/collect"
	"harbor-asset/internal/csvx"
	"harbor-asset/internal/enrich"
	"harbor-asset/internal/model"
	"harbor-asset/internal/store"
	"harbor-asset/internal/vendor"
)

// CSV parses a whole template file before it upserts anything.
func CSV(st *store.Store, r io.Reader) ([]model.Asset, error) {
	assets, err := csvx.Parse(r)
	if err != nil {
		return nil, err
	}
	return saveAll(st, assets)
}

// CollectURL collects one Harbor origin and upserts the repositories.
func CollectURL(ctx context.Context, st *store.Store, client *http.Client, icpBase, harborURL string, hint enrich.Hint) ([]model.Asset, error) {
	assets, err := collect.Collect(ctx, client, icpBase, harborURL, hint)
	if err != nil {
		return nil, err
	}
	return saveAll(st, assets)
}

// Hits collects only the Harbor origins in hits and upserts those repositories.
// Origins are collected before any upsert, so a registry error does not report a partial success
// for the origins that have not been saved yet. Already-collected origins in this batch are
// saved only after every origin in the batch has been read.
func Hits(ctx context.Context, st *store.Store, client *http.Client, icpBase string, hits []vendor.Hit) ([]model.Asset, error) {
	seen := map[string]struct{}{}
	var pending []model.Asset
	for _, hit := range hits {
		raw := strings.TrimSpace(hit.HarborURL)
		if raw == "" {
			continue
		}
		base, err := model.NormalizeHarborURL(raw)
		if err != nil {
			return nil, err
		}
		if _, ok := seen[base]; ok {
			continue
		}
		seen[base] = struct{}{}
		assets, err := collect.Collect(ctx, client, icpBase, base, enrich.Hint{
			Company: hit.Company,
			Domains: hit.Domains,
		})
		if err != nil {
			return nil, err
		}
		pending = append(pending, assets...)
	}
	return saveAll(st, pending)
}

func saveAll(st *store.Store, assets []model.Asset) ([]model.Asset, error) {
	if assets == nil {
		assets = []model.Asset{}
	}
	saved := make([]model.Asset, 0, len(assets))
	for _, a := range assets {
		row, err := st.Upsert(a)
		if err != nil {
			return nil, err
		}
		saved = append(saved, row)
	}
	return saved, nil
}
