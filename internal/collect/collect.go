// Package collect turns one Harbor origin into stored repository assets.
package collect

import (
	"context"
	"net/http"

	"harbor-asset/internal/enrich"
	"harbor-asset/internal/harbor"
	"harbor-asset/internal/model"
)

// Collect lists repositories on harborURL and stamps company and domains from
// the TLS certificate, an optional ICP备案 service, and any import hint.
func Collect(ctx context.Context, client *http.Client, icpBase, harborURL string, hint enrich.Hint) ([]model.Asset, error) {
	base, err := model.NormalizeHarborURL(harborURL)
	if err != nil {
		return nil, err
	}
	id := enrich.Resolve(ctx, client, icpBase, base, hint)
	return harbor.ListRepositories(ctx, client, base, id.Company, id.Domains)
}
