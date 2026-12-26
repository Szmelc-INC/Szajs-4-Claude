// Package szmelcrouter probes szmelc-router, the Szmelc stack's one model
// endpoint: every tool asks it (route aliases such as auto, fast, code) and
// WrAPI's web chats sit inside it as wrapi/<driver>. GET /v1/health says
// which of its providers can answer now. No key on loopback, no tokens.
package szmelcrouter

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/provider"
	"github.com/Szmelc-INC/Agentic-101/internal/provider/httpx"
)

// Name is the registry name.
const Name = "szmelc-router"

// DefaultURL is used when $SZMELC_ROUTER_URL is unset (8787 is WrAPI's).
const DefaultURL = "http://127.0.0.1:8788"

func init() { provider.Register(Name, func() provider.Source { return New() }) }

// Source probes one router.
type Source struct {
	BaseURL string              // "" = $SZMELC_ROUTER_URL or DefaultURL
	Client  *http.Client        // nil = default (8 s timeout)
	Getenv  func(string) string // nil = os.Getenv
	Now     func() time.Time    // nil = time.Now
}

// New returns the default Source.
func New() *Source { return &Source{} }

// Name implements provider.Source.
func (s *Source) Name() string { return Name }

// Kind returns the provider kind: a gateway on this machine.
func (s *Source) Kind() string { return provider.KindLocal }

// KeyEnv lists the env vars holding a key (none on loopback; a server with
// auth.mode bearer reads SZMELC_ROUTER_KEY, which a health probe never needs).
func (s *Source) KeyEnv() []string { return nil }

// URL resolves the base: $SZMELC_ROUTER_URL without a trailing / or /v1.
func URL(env string) string {
	u := strings.TrimRight(strings.TrimSpace(env), "/")
	u = strings.TrimSuffix(u, "/v1")
	if u == "" {
		return DefaultURL
	}
	return u
}

type health struct {
	Status    string `json:"status"`
	Version   string `json:"version"`
	Providers []struct {
		Name      string `json:"name"`
		Available bool   `json:"available"`
	} `json:"providers"`
}

// Probe implements provider.Source.
func (s *Source) Probe(ctx context.Context) (provider.Status, error) {
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	getenv := s.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	base := s.BaseURL
	if base == "" {
		base = URL(getenv("SZMELC_ROUTER_URL"))
	}
	base = strings.TrimRight(base, "/")
	st := provider.Status{Provider: Name, Kind: provider.KindLocal, State: provider.StateUnknown,
		Windows: []provider.Window{}, Source: "local " + base, At: now}

	r, err := httpx.Get(ctx, s.Client, base+"/v1/health", nil, "")
	if err != nil {
		st.State = provider.StateDown
		if httpx.IsRefused(err) || strings.Contains(err.Error(), "connection refused") {
			st.Summary = "not running (szmelc-router serve)"
			return st, nil
		}
		st.Summary = "not reachable (" + httpx.NetError(err) + ")"
		return st, err
	}
	var h health
	if r.Status != http.StatusOK || json.Unmarshal(r.Body, &h) != nil || h.Providers == nil {
		// WrAPI on the router's port answers too, but not with this shape.
		st.State = provider.StateDown
		st.Err = httpx.HTTPError(r, "")
		st.Summary = "not szmelc-router (or an unexpected /v1/health reply)"
		return st, fmt.Errorf("%s", st.Summary)
	}
	var up []string
	wrapi := false
	for _, p := range h.Providers {
		if p.Available {
			up = append(up, p.Name)
			wrapi = wrapi || p.Name == "wrapi"
		}
	}
	sort.Strings(up)
	st.State = provider.StateOK
	if len(up) == 0 {
		st.State = provider.StateDown
	}
	web := "WrAPI web chats not available"
	if wrapi {
		web = "WrAPI web chats inside (wrapi/auto)"
	}
	st.Summary = fmt.Sprintf("%d/%d providers available; %s", len(up), len(h.Providers), web)
	st.Extra = map[string]any{"available": up, "version": h.Version, "wrapi": wrapi, "base_url": base + "/v1"}
	return st, nil
}
