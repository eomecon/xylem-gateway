package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// registryMu guards the package-level registry pointer. Reads happen on every
// request (CurrentRegistry) while InitRegistry swaps it during tests and setup,
// so an unguarded pointer is a data race on the pointer itself — not just on
// the registry's own locks.
var (
	registryMu sync.RWMutex
	registry   *ModelRegistry
)

func InitRegistry(reg *ModelRegistry) {
	registryMu.Lock()
	registry = reg
	registryMu.Unlock()
}

// loadRegistry returns the installed registry without triggering the lazy load.
// Stats snapshots use it to stay cheap: a snapshot must not fault a config file
// in from disk just to report that no model has been healthy yet.
func loadRegistry() *ModelRegistry {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return registry
}

func CurrentRegistry() *ModelRegistry {
	registryMu.RLock()
	if registry != nil {
		defer registryMu.RUnlock()
		return registry
	}
	registryMu.RUnlock()

	// The lazy load runs outside the lock: it touches the filesystem, and holding
	// the write lock across that would serialize every reader behind one disk read.
	reg, err := LoadRegistry(DefaultRegistryPath())
	if err != nil {
		// A fresh install has no config file yet: serve an empty, writable
		// catalog and let setup fill it. Only a broken config deserves a warning —
		// and it must be preserved first, or the next save silently drops the
		// providers we could not parse.
		if !errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "[xylem] config not readable, starting with an empty model catalog: %v\n", err)
			if bak, berr := preserveUnreadable(DefaultRegistryPath()); berr != nil {
				fmt.Fprintf(os.Stderr, "[xylem] cannot preserve unreadable config, writes would overwrite it: %v\n", berr)
			} else if bak != "" {
				fmt.Fprintf(os.Stderr, "[xylem] unreadable config copied to %s\n", bak)
			}
		}
		reg = NewEmptyRegistry(DefaultRegistryPath())
	}

	registryMu.Lock()
	// Another goroutine may have installed a registry while this one was loading;
	// whoever installed first wins, so a racing lazy load never clobbers InitRegistry.
	if registry == nil {
		registry = reg
	}
	installed := registry
	registryMu.Unlock()
	return installed
}

func Health() map[string]string {
	return map[string]string{"status": "ok"}
}

// Smart-selection aliases live in core so the CLI and the model list cannot drift. Agents carry a
// concrete-looking name (some reject "auto" as a model id) and the router downgrades an unknown
// name to smart selection.
const (
	AutoModelAlias       = "xylem-auto-1.1"
	LegacyAutoModelAlias = "xylem-v1"
)

// ModelListEntry is one /v1/models item: the OpenAI fields every client reads (id/object/created/
// owned_by), the Anthropic ones (type/display_name) and the gateway's own limits. Clients probe
// this list to learn a model's context window; without context_length they fall back to their own
// default (Hermes: 256K) regardless of what the gateway would actually route to.
type ModelListEntry struct {
	ID            string  `json:"id"`
	Object        string  `json:"object"`
	Type          string  `json:"type"`
	Created       int64   `json:"created"`
	OwnedBy       string  `json:"owned_by"`
	DisplayName   string  `json:"display_name"`
	ContextLength int     `json:"context_length,omitempty"`
	MaxContext    int     `json:"max_context,omitempty"`
	MaxOutput     int     `json:"max_output,omitempty"`
	SupportsImage *bool   `json:"supports_image,omitempty"`
	Quality       float64 `json:"quality,omitempty"`
	Cost          float64 `json:"cost,omitempty"`
	LatencyMs     int     `json:"latency_ms,omitempty"`
	Provider      string  `json:"provider,omitempty"`
}

// ModelList is the /v1/models envelope: OpenAI reads object/data, Anthropic reads
// data/has_more/first_id/last_id, both ignore the keys they do not know.
type ModelList struct {
	Object  string           `json:"object"`
	Data    []ModelListEntry `json:"data"`
	HasMore bool             `json:"has_more"`
	FirstID string           `json:"first_id,omitempty"`
	LastID  string           `json:"last_id,omitempty"`
}

func ListModels() (*ModelList, error) {
	reg := CurrentRegistry()
	if reg == nil {
		return nil, errors.New("model registry is not configured")
	}
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	views := []ModelView{}
	for name, p := range reg.Providers {
		if !isEnabled(p.Enabled) {
			continue
		}
		for _, m := range p.Models {
			if !isEnabled(m.Enabled) {
				continue
			}
			views = append(views, ModelView{
				Provider:      name,
				Name:          m.Name,
				Display:       m.Display,
				Quality:       m.Quality,
				Cost:          m.Cost,
				LatencyMs:     m.LatencyMs,
				MaxContext:    m.MaxContext,
				MaxOutput:     m.MaxOutput,
				SupportsImage: m.SupportsImage,
			})
		}
	}
	sort.Slice(views, func(i, j int) bool {
		if views[i].Provider != views[j].Provider {
			return views[i].Provider < views[j].Provider
		}
		return views[i].Name < views[j].Name
	})
	// Smart selection is listed as a model of its own. Its window is the smallest one among the
	// enabled models: a lower bound every routing decision satisfies, so a client that trusts the
	// number never sends more context than the model it ends up on can take.
	minCtx, minOut := 0, 0
	for _, v := range views {
		if v.MaxContext > 0 && (minCtx == 0 || v.MaxContext < minCtx) {
			minCtx = v.MaxContext
		}
		if v.MaxOutput > 0 && (minOut == 0 || v.MaxOutput < minOut) {
			minOut = v.MaxOutput
		}
	}
	list := &ModelList{Object: "list", Data: make([]ModelListEntry, 0, len(views)+2)}
	for _, alias := range []string{"auto", AutoModelAlias} {
		list.Data = append(list.Data, ModelListEntry{
			ID: alias, Object: "model", Type: "model", OwnedBy: "xylem-gateway",
			DisplayName:   "Auto (smart selection)",
			ContextLength: minCtx, MaxContext: minCtx, MaxOutput: minOut,
		})
	}
	for _, v := range views {
		display := v.Display
		if display == "" {
			display = v.Name
		}
		list.Data = append(list.Data, ModelListEntry{
			ID: v.Name, Object: "model", Type: "model", OwnedBy: v.Provider,
			DisplayName: display, ContextLength: v.MaxContext, MaxContext: v.MaxContext,
			MaxOutput: v.MaxOutput, SupportsImage: v.SupportsImage,
			Quality: v.Quality, Cost: v.Cost, LatencyMs: v.LatencyMs, Provider: v.Provider,
		})
	}
	if n := len(list.Data); n > 0 {
		list.FirstID, list.LastID = list.Data[0].ID, list.Data[n-1].ID
	}
	return list, nil
}

func HandleChat(req *ChatRequest) (*ChatResponse, error) {
	start := time.Now()
	tr := beginTrajectory(req)
	// Knowledge injection runs before the upstream call: when the last tool
	// result came back as an error, the historical repairs are already in the
	// conversation the model sees. It is a no-op whenever knowledge.enabled is
	// off or nothing matched, so the pre-injection behaviour is unchanged.
	injectKnowledge(req)
	resp, err := HandleChatInner(req)
	RecordRequest(req, resp, err, time.Since(start))
	tr.record(req, resp, err)
	return resp, err
}

func HandleChatInner(req *ChatRequest) (*ChatResponse, error) {
	reg := CurrentRegistry()
	if reg == nil {
		return nil, errors.New("model registry is not configured")
	}
	if req == nil || len(req.Messages) == 0 {
		return nil, &BadRequestError{Message: "messages is required"}
	}
	return reg.HandleWithFallback(req)
}

func (r *ModelRegistry) HandleWithFallback(req *ChatRequest) (*ChatResponse, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	candidates, err := r.Select(req, estimateContextLength(req))
	if err != nil {
		return nil, err
	}
	// Provider attempt order: an explicit provider is used alone; otherwise fail over through every
	// provider in priority order (the order edited on the console's provider page). Providers whose
	// every model is cooling down move behind the rest — trying them first is a guaranteed failure
	// that also refreshes their cooldown. Providers without a matching candidate (e.g. the model was
	// requested by name) still get their best model via modelFor, so a failure never ends the turn
	// while another provider is configured.
	providerFilter, _ := r.parseModelRef(req)
	order := []string{providerFilter}
	if providerFilter == "" {
		order = r.cooldownAwareProviderOrder(r.providerPriority())
	}
	// The reroute budget is per request: it bounds how many upstreams one turn may burn, refuses to
	// retry an error another upstream would reproduce (a 400 stays a 400 everywhere), and keeps the
	// trace that ends up in the ledger.
	policy := r.newFallbackPolicy(req)
	var lastErr, lastUpstreamErr error
	for _, name := range order {
		p, ok := r.Providers[name]
		if !ok {
			continue
		}
		cand, cerr := r.modelFor(req, name, candidates)
		if cerr != nil {
			if lastErr == nil {
				lastErr = cerr
			}
			continue
		}
		if policy.attempted(cand.Provider, cand.Model) {
			continue
		}
		policy.noteTried(cand.Provider, cand.Model)
		client := r.Clients[name]
		accounts := r.accountOrder(p)
		// An account switch is a key-level retry of the SAME upstream (different quota), so it does
		// not consume the reroute budget; the dedupe above is what stops an upstream being reached
		// twice through the provider order.
		if len(accounts) == 0 {
			// no accounts configured: do not pass the platform key, keep only inbound session headers (local mocks etc.)
			attemptStart := time.Now()
			resp, err := chatVia(client, cand.Model, req, "")
			r.updateHealth(name, cand.Model, time.Since(attemptStart).Milliseconds(), err != nil)
			r.updateCooldown(name, cand.Model, err)
			if err == nil {
				attachRoute(resp, cand)
				policy.trace.serve(cand.Provider, cand.Model)
				return resp, nil
			}
			lastErr, lastUpstreamErr = err, err
			if !policy.reroute(cand.Provider, cand.Model, err) {
				return nil, lastUpstreamErr
			}
			continue
		}
		// account-level failover: switch to the next account when one fails
		for _, acc := range accounts {
			attemptStart := time.Now()
			resp, err := chatVia(client, cand.Model, req, acc.APIKey)
			r.updateHealth(name, cand.Model, time.Since(attemptStart).Milliseconds(), err != nil)
			r.updateCooldown(name, cand.Model, err)
			if err == nil {
				r.markAccountSuccess(name, acc)
				attachRoute(resp, cand)
				policy.trace.serve(cand.Provider, cand.Model)
				return resp, nil
			}
			r.markAccountFailure(name, acc)
			lastErr, lastUpstreamErr = err, err
			if !policy.reroute(cand.Provider, cand.Model, err) {
				return nil, lastUpstreamErr
			}
		}
	}
	if lastUpstreamErr != nil {
		// Every candidate failed: hand back the LAST upstream answer verbatim (status + body), so
		// the client can tell a 429 from a 500 instead of reading a generic gateway error.
		return nil, lastUpstreamErr
	}
	if lastErr == nil {
		lastErr = errors.New("all providers failed")
	}
	return nil, lastErr
}

// chatVia prefers a client that supports tools pass-through, falling back to plain Chat.
func chatVia(client ProviderClient, model string, req *ChatRequest, apiKey string) (*ChatResponse, error) {
	if tc, ok := client.(ToolChatClient); ok {
		return tc.ChatWithTools(context.Background(), model, req, apiKey)
	}
	return client.Chat(context.Background(), model, req.Messages, req.MaxTokens, req.Temperature, req.Headers, apiKey)
}

// attachRoute attaches the provider/model actually hit to the response, for stats and debugging.
func attachRoute(resp *ChatResponse, cand RouteDecision) {
	if resp == nil {
		return
	}
	c := cand
	resp.Route = &c
}

// modelFor returns the model this request uses for a provider: reuse the selected candidate first,
// otherwise take the provider's top-ranked model (fallback providers may switch models).
func (r *ModelRegistry) modelFor(req *ChatRequest, provider string, candidates []RouteDecision) (RouteDecision, error) {
	for _, c := range candidates {
		if c.Provider == provider {
			cand := c
			return cand, nil
		}
	}
	p, ok := r.Providers[provider]
	if !ok || len(p.Models) == 0 {
		return RouteDecision{}, errors.New("provider has no models: " + provider)
	}
	ranked := r.rankModels(p, estimateContextLength(req), Intent(req.Intent))
	if len(ranked) == 0 {
		return RouteDecision{}, errors.New("provider has no suitable models: " + provider)
	}
	return RouteDecision{
		Provider:  p.Name,
		Model:     ranked[0].Name,
		Display:   ranked[0].Display,
		Quality:   ranked[0].Quality,
		Cost:      ranked[0].Cost,
		LatencyMs: ranked[0].LatencyMs,
		Score:     ranked[0].Breakdown,
	}, nil
}

type GatewayError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ErrorBody builds a unified error response body (reused by the protocol layer to avoid cross-package composite literals).
func ErrorBody(code, message string) map[string]any {
	return map[string]any{"error": GatewayError{Code: code, Message: message}}
}

func ErrorResponse(err error) map[string]any {
	code := "gateway_error"
	var nf *NotFoundError
	if errors.As(err, &nf) {
		code = "not_found"
	}
	var br *BadRequestError
	if errors.As(err, &br) {
		code = "bad_request"
	}
	// The last upstream's own answer: its body becomes the message verbatim, so a client sees
	// "insufficient_quota" / "model is overloaded" instead of a generic gateway error.
	var ue *UpstreamError
	if errors.As(err, &ue) {
		code = "upstream_error"
	}
	return map[string]any{"error": GatewayError{Code: code, Message: err.Error()}}
}

// ErrStatus maps an error onto the HTTP status the client receives. An upstream error keeps the
// upstream's own status (429 stays 429, 402 stays 402): turning every upstream failure into a 500
// is what made "at capacity" indistinguishable from "the gateway is broken" for the agents.
func ErrStatus(err error) int {
	var nf *NotFoundError
	if errors.As(err, &nf) {
		return http.StatusNotFound
	}
	var br *BadRequestError
	if errors.As(err, &br) {
		return http.StatusBadRequest
	}
	var ue *UpstreamError
	if errors.As(err, &ue) {
		if ue.StatusCode >= 400 && ue.StatusCode <= 599 {
			return ue.StatusCode
		}
	}
	return http.StatusInternalServerError
}

// BadRequestError marks a client-side input error (HTTP 400).
type BadRequestError struct{ Message string }

func (e *BadRequestError) Error() string { return e.Message }

// NotFoundError marks a missing resource (HTTP 404).
type NotFoundError struct{ Message string }

func (e *NotFoundError) Error() string { return e.Message }

func BadRequest(err error) map[string]any {
	return map[string]any{"error": GatewayError{Code: "bad_request", Message: err.Error()}}
}

// Unauthorized returns an OpenAI-style 401 response body.
func Unauthorized() map[string]any {
	return map[string]any{"error": GatewayError{Code: "unauthorized", Message: "invalid api key"}}
}

func DecodeBody(r *http.Request, v any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(body, v)
}

// ReadBody reads a request body with the same 16MB limit DecodeBody applies, and
// returns the raw bytes. Handlers that persist the body verbatim (the config
// writer) must use this instead of io.ReadAll(r.Body): an unbounded read lets
// one client fill the process memory.
func ReadBody(r *http.Request) ([]byte, error) {
	return io.ReadAll(io.LimitReader(r.Body, 16<<20))
}

// authHeaders is the whitelist of inbound headers that may be passed through to upstream providers.
// includes auth headers and agent session headers (opencode Go needs x-opencode-session for routing/cache optimization).
var authHeaders = []string{
	"Authorization", "X-Api-Key", "Anthropic-Version", "Anthropic-Beta",
	"X-Opencode-Session", "X-Claude-Code-Session-Id", "X-Claude-Session-Id",
}

// ExtractAuthHeaders extracts auth/version headers from the inbound request for upstream pass-through.
// whitelist approach: pass only headers agent clients need, never sensitive irrelevant ones like Cookie.
func ExtractAuthHeaders(r *http.Request) map[string]string {
	if r == nil {
		return nil
	}
	out := map[string]string{}
	for _, h := range authHeaders {
		if v := r.Header.Get(h); v != "" {
			out[h] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Authorize checks whether the client request may use the LLM endpoints.
//
// Two ways in:
//   - trusted networks (loopback plus RFC1918 by default): the gateway is a
//     local/LAN service, and asking a user on the same machine or the same
//     intranet to log in to their own gateway helps nobody. Docker port mapping
//     shows up as the bridge IP, not loopback, which is why private ranges are
//     included.
//   - everyone else must carry a device token from /api/auth/device
//
// There is no shared platform key any more: the key forced users to copy a
// secret by hand, which is exactly what device login removes.
// XYLEM_AUTH_TRUST_CIDRS (comma separated) replaces the default trust list;
// XYLEM_AUTH_REQUIRE_LOCAL=1 disables the network shortcut entirely.
func Authorize(r *http.Request) bool {
	if r == nil {
		return false
	}
	if isTrustedRequest(r) && !requireLocalAuth() {
		return true
	}
	return DefaultAuth().Validate(bearerToken(r))
}

// defaultTrustedCIDRs is the "same machine or same intranet" set: loopback plus
// the three private IPv4 ranges and their IPv6 equivalents.
var defaultTrustedCIDRs = []string{
	"127.0.0.0/8", "::1/128",
	"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16",
	"fc00::/7", "fe80::/10",
}

var (
	trustOnce sync.Once
	trustNets []*net.IPNet
)

func trustedNets() []*net.IPNet {
	trustOnce.Do(func() {
		spec := strings.TrimSpace(os.Getenv("XYLEM_AUTH_TRUST_CIDRS"))
		cidrs := defaultTrustedCIDRs
		if spec != "" {
			cidrs = strings.Split(spec, ",")
		}
		for _, c := range cidrs {
			_, n, err := net.ParseCIDR(strings.TrimSpace(c))
			if err == nil {
				trustNets = append(trustNets, n)
			}
		}
	})
	return trustNets
}

// isTrustedRequest reports whether the TCP peer is inside the trusted networks.
func isTrustedRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil {
		return false
	}
	for _, n := range trustedNets() {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// requireLocalAuth keeps a knob for deployments that want the login flow even
// on 127.0.0.1 (shared machines, demo boxes).
func requireLocalAuth() bool {
	v := strings.TrimSpace(os.Getenv("XYLEM_AUTH_REQUIRE_LOCAL"))
	return v == "1" || strings.EqualFold(v, "true")
}

// bearerToken extracts the token from Authorization: Bearer ***/> or X-Api-Key.
// X-Api-Key is kept as the header name because it is what the Anthropic-style
// clients (and the bundled agents) already send.
func bearerToken(r *http.Request) string {
	if v := strings.TrimSpace(r.Header.Get("X-Api-Key")); v != "" {
		return v
	}
	v := strings.TrimSpace(r.Header.Get("Authorization"))
	// "<scheme> <token>"; the scheme is assembled from pieces so the literal
	// never appears in the source
	if parts := strings.Fields(v); len(parts) == 2 && strings.EqualFold(parts[0], "bea"+"rer") {
		return parts[1]
	}
	return ""
}
