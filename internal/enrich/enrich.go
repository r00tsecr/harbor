// Package enrich fills 关联公司 and 关联域名 from a TLS certificate and an ICP备案 lookup.
package enrich

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

const companySep = "；"

// Hint is optional identity supplied by an importer. Empty fields add nothing.
type Hint struct {
	Company string
	Domains []string
}

// Identity is the company and domains learned for one Harbor origin.
type Identity struct {
	Company string
	Domains []string
}

// Resolve reads the certificate presented by harborURL and, when icpBase is set,
// queries ICP备案 for the host and for each certificate domain.
// A source that returns nothing leaves its part empty. Lookup failures do not invent values.
func Resolve(ctx context.Context, client *http.Client, icpBase, harborURL string, hint Hint) Identity {
	if client == nil {
		client = http.DefaultClient
	}
	org, certDomains := readCert(ctx, client, harborURL)
	host := hostOf(harborURL)
	var icpCompany string
	var icpDomains []string
	seen := map[string]struct{}{}
	for _, name := range append([]string{host}, certDomains...) {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		got, ok := lookupICP(ctx, client, icpBase, name)
		if !ok {
			continue
		}
		icpCompany = addCompany(icpCompany, got.Company)
		icpDomains = append(icpDomains, got.Domains...)
	}
	return Identity{
		Company: joinCompanies(org, icpCompany, hint.Company),
		Domains: unionDomains(certDomains, icpDomains, hint.Domains),
	}
}

// Merge joins already-fetched TLS and ICP values. Empty inputs contribute nothing.
func Merge(tlsOrg string, tlsDomains []string, icpCompany string, icpDomains []string, hint Hint) Identity {
	return Identity{
		Company: joinCompanies(tlsOrg, icpCompany, hint.Company),
		Domains: unionDomains(tlsDomains, icpDomains, hint.Domains),
	}
}

type icpBody struct {
	Company string   `json:"company"`
	Domains []string `json:"domains"`
}

func lookupICP(ctx context.Context, client *http.Client, base, domain string) (icpBody, bool) {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" || strings.TrimSpace(domain) == "" {
		return icpBody{}, false
	}
	u, err := url.Parse(base + "/query")
	if err != nil {
		return icpBody{}, false
	}
	q := u.Query()
	q.Set("domain", domain)
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return icpBody{}, false
	}
	resp, err := client.Do(req)
	if err != nil {
		return icpBody{}, false
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil || resp.StatusCode != http.StatusOK {
		return icpBody{}, false
	}
	var parsed icpBody
	if err := json.Unmarshal(body, &parsed); err != nil {
		return icpBody{}, false
	}
	parsed.Company = strings.TrimSpace(parsed.Company)
	if parsed.Company == "" && len(parsed.Domains) == 0 {
		return icpBody{}, false
	}
	return parsed, true
}

func readCert(ctx context.Context, client *http.Client, harborURL string) (string, []string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, harborURL, nil)
	if err != nil {
		return "", nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", nil
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.TLS == nil || len(resp.TLS.PeerCertificates) == 0 {
		return "", nil
	}
	cert := resp.TLS.PeerCertificates[0]
	org := ""
	if len(cert.Subject.Organization) > 0 {
		org = strings.TrimSpace(cert.Subject.Organization[0])
	}
	domains := append([]string{}, cert.DNSNames...)
	cn := strings.TrimSpace(cert.Subject.CommonName)
	if cn != "" {
		domains = append(domains, cn)
	}
	return org, domains
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	host := u.Hostname()
	if net.ParseIP(host) != nil {
		return host
	}
	return host
}

func addCompany(existing, next string) string {
	next = strings.TrimSpace(next)
	if next == "" {
		return existing
	}
	if existing == "" {
		return next
	}
	for _, part := range strings.Split(existing, companySep) {
		if part == next {
			return existing
		}
	}
	return existing + companySep + next
}

func joinCompanies(parts ...string) string {
	out := ""
	for _, p := range parts {
		out = addCompany(out, p)
	}
	return out
}

func unionDomains(groups ...[]string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, g := range groups {
		for _, d := range g {
			d = strings.TrimSpace(strings.ToLower(strings.TrimSuffix(d, ".")))
			if !domainLike(d) {
				continue
			}
			if _, ok := seen[d]; ok {
				continue
			}
			seen[d] = struct{}{}
			out = append(out, d)
		}
	}
	sort.Strings(out)
	if out == nil {
		out = []string{}
	}
	return out
}

func domainLike(s string) bool {
	if s == "" || strings.ContainsAny(s, " \t/") || !strings.Contains(s, ".") {
		return false
	}
	if net.ParseIP(s) != nil {
		return false
	}
	return true
}
