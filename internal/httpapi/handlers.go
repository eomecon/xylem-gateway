package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/eomecon/xylem/internal/core"
	"github.com/eomecon/xylem/internal/i18n"
	"github.com/eomecon/xylem/internal/install"
	"github.com/eomecon/xylem/internal/protocol"
	"github.com/eomecon/xylem/internal/web"
)

// writeJSON writes JSON output consistently.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeRawJSON(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// Health GET /health
func Health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, core.Health())
}

// ListModels GET /v1/models
func ListModels(w http.ResponseWriter, r *http.Request) {
	resp, err := core.ListModels()
	if err != nil {
		writeJSON(w, core.ErrStatus(err), core.ErrorResponse(err))
		return
	}
	writeJSON(w, 200, resp)
}

// ChatCompletions POST /v1/chat/completions
func ChatCompletions(w http.ResponseWriter, r *http.Request) {
	client, _ := core.DetectClient(r)
	if !core.Authorize(r) {
		core.RecordRejected("openai", client, "", "invalid api key")
		writeJSON(w, 401, core.Unauthorized())
		return
	}
	req := &core.ChatRequest{}
	if err := core.DecodeBody(r, req); err != nil {
		core.RecordRejected("openai", client, "", "invalid request body: "+err.Error())
		writeJSON(w, 400, core.BadRequest(err))
		return
	}
	req.Source = "openai"
	req.Client = client
	req.Headers = core.ExtractAuthHeaders(r)
	if req.Stream {
		StreamChatCompletions(w, req)
		return
	}
	resp, err := core.HandleChat(req)
	if err != nil {
		writeJSON(w, core.ErrStatus(err), core.ErrorResponse(err))
		return
	}
	writeJSON(w, 200, resp)
}

// Messages handles POST /v1/messages (Anthropic protocol entry).
func Messages(w http.ResponseWriter, r *http.Request) {
	client, _ := core.DetectClient(r)
	if !core.Authorize(r) {
		core.RecordRejected("anthropic", client, "", "invalid api key or auth token")
		writeJSON(w, 401, protocol.AnthropicUnauthorized())
		return
	}
	req := &protocol.AnthropicIncomingRequest{}
	if err := core.DecodeBody(r, req); err != nil {
		core.RecordRejected("anthropic", client, "", "invalid request body: "+err.Error())
		writeJSON(w, 400, protocol.AnthropicError(err))
		return
	}
	chat, err := protocol.ToChatRequest(req)
	if err != nil {
		core.RecordRejected("anthropic", client, req.Model, err.Error())
		writeJSON(w, core.ErrStatus(err), protocol.AnthropicError(err))
		return
	}
	chat.Source = "anthropic"
	chat.Client = client
	chat.Headers = core.ExtractAuthHeaders(r)
	if req.Stream {
		StreamMessages(w, chat, req.Model)
		return
	}
	resp, err := core.HandleChat(chat)
	if err != nil {
		writeJSON(w, core.ErrStatus(err), protocol.AnthropicError(err))
		return
	}
	writeJSON(w, 200, protocol.ToAnthropicResponse(resp))
}

// Responses handles POST /v1/responses (OpenAI Responses protocol entry).
func Responses(w http.ResponseWriter, r *http.Request) {
	client, _ := core.DetectClient(r)
	if !core.Authorize(r) {
		core.RecordRejected("responses", client, "", "invalid api key")
		writeJSON(w, 401, core.Unauthorized())
		return
	}
	protocol.HandleResponses(w, r)
}

// GetConfig GET /api/config
func GetConfig(w http.ResponseWriter, r *http.Request) {
	body, err := core.GetConfig()
	if err != nil {
		writeJSON(w, core.ErrStatus(err), core.ErrorResponse(err))
		return
	}
	writeRawJSON(w, 200, body)
}

// SaveConfig PUT /api/config
func SaveConfig(w http.ResponseWriter, r *http.Request) {
	body, err := core.ReadBody(r)
	if err != nil {
		writeJSON(w, 400, core.BadRequest(err))
		return
	}
	if err := core.SaveConfig(body); err != nil {
		// A body the client got wrong is a 400, not a gateway failure: the
		// console sends the whole config back and a malformed one must not
		// read as "the server is broken".
		if !json.Valid(body) {
			writeJSON(w, 400, core.BadRequest(err))
			return
		}
		writeJSON(w, core.ErrStatus(err), core.ErrorResponse(err))
		return
	}
	writeJSON(w, 200, map[string]string{"ok": "config saved"})
}

// ListProviders GET /api/providers
func ListProviders(w http.ResponseWriter, r *http.Request) {
	views, err := core.ListProviders()
	if err != nil {
		writeJSON(w, core.ErrStatus(err), core.ErrorResponse(err))
		return
	}
	writeJSON(w, 200, views)
}

// AddProvider POST /api/providers
func AddProvider(w http.ResponseWriter, r *http.Request) {
	p := &core.ProviderConfig{}
	if err := core.DecodeBody(r, p); err != nil {
		writeJSON(w, 400, core.BadRequest(err))
		return
	}
	if err := core.AddProvider(*p); err != nil {
		writeJSON(w, core.ErrStatus(err), core.ErrorResponse(err))
		return
	}
	writeJSON(w, 200, map[string]string{"ok": "provider created"})
}

// DeleteProvider DELETE /api/providers/:name
func DeleteProvider(w http.ResponseWriter, r *http.Request, name string) {
	if err := core.DeleteProvider(name); err != nil {
		writeJSON(w, core.ErrStatus(err), core.ErrorResponse(err))
		return
	}
	writeJSON(w, 200, map[string]string{"ok": "provider deleted"})
}

// UpdateProvider PUT /api/providers/:name
func UpdateProvider(w http.ResponseWriter, r *http.Request, name string) {
	p := &core.ProviderConfig{}
	if err := core.DecodeBody(r, p); err != nil {
		writeJSON(w, 400, core.BadRequest(err))
		return
	}
	if err := core.UpdateProvider(name, *p); err != nil {
		writeJSON(w, core.ErrStatus(err), core.ErrorResponse(err))
		return
	}
	writeJSON(w, 200, map[string]string{"ok": "provider updated"})
}

// TestProvider POST /api/providers/:name/test
func TestProvider(w http.ResponseWriter, r *http.Request, name string) {
	result, err := core.TestProvider(name)
	if err != nil {
		writeJSON(w, core.ErrStatus(err), core.ErrorResponse(err))
		return
	}
	writeJSON(w, 200, result)
}

// AddModel POST /api/models
func AddModel(w http.ResponseWriter, r *http.Request) {
	req := &core.ModelAddRequest{}
	if err := core.DecodeBody(r, req); err != nil {
		writeJSON(w, 400, core.BadRequest(err))
		return
	}
	if err := core.AddModel(*req); err != nil {
		writeJSON(w, core.ErrStatus(err), core.ErrorResponse(err))
		return
	}
	writeJSON(w, 200, map[string]string{"ok": "model added"})
}

// DeleteModel DELETE /api/models?provider=&name=
// Query params, not a path segment: model names are upstream ids and routinely
// contain a slash ("coding-zhipu/glm-5.3"), which no path route can carry.
func DeleteModel(w http.ResponseWriter, r *http.Request) {
	provider := r.URL.Query().Get("provider")
	name := r.URL.Query().Get("name")
	if provider == "" || name == "" {
		err := &core.BadRequestError{Message: "provider and name are required"}
		writeJSON(w, core.ErrStatus(err), core.ErrorResponse(err))
		return
	}
	if err := core.DeleteModel(provider, name); err != nil {
		writeJSON(w, core.ErrStatus(err), core.ErrorResponse(err))
		return
	}
	writeJSON(w, 200, map[string]string{"ok": "model deleted"})
}

// ProviderModels GET /api/providers/:name/models
// Proxies the provider's own /models endpoint so the console can offer a dropdown.
func ProviderModels(w http.ResponseWriter, r *http.Request, name string) {
	models, err := core.UpstreamModels(name)
	if err != nil {
		writeJSON(w, core.ErrStatus(err), core.ErrorResponse(err))
		return
	}
	writeJSON(w, 200, map[string]any{"models": models})
}

// Stats GET /api/stats
func Stats(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, core.GetStats())
}

// statsQueryRequest is the POST /api/stats/query body.
type statsQueryRequest struct {
	SQL string `json:"sql"`
}

// StatsQuery POST /api/stats/query
//
// Executes a raw SurrealQL query against the stats database. Gated behind the
// storage.surrealdb.allow_raw_sql config flag: a query endpoint that accepts
// arbitrary SurrealQL can run DELETE and DEFINE, which is a remote-write
// surface the moment the gateway is reachable from anywhere but loopback.
func StatsQuery(w http.ResponseWriter, r *http.Request) {
	reg := core.CurrentRegistry()
	if reg == nil || !reg.StorageConfig().SurrealDB.AllowRawSQL {
		writeJSON(w, 403, map[string]string{
			"error": "raw SurrealQL queries are disabled; set storage.surrealdb.allow_raw_sql = true to enable",
		})
		return
	}
	var req statsQueryRequest
	if err := core.DecodeBody(r, &req); err != nil {
		writeJSON(w, 400, core.BadRequest(err))
		return
	}
	if req.SQL == "" {
		writeJSON(w, 400, core.BadRequest(&core.BadRequestError{Message: "sql is required"}))
		return
	}
	results, err := core.QueryStatsRaw(req.SQL)
	if err != nil {
		if core.StatsUnavailable(err) {
			writeJSON(w, 503, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	if results == nil {
		results = []map[string]any{}
	}
	writeJSON(w, 200, map[string]any{"results": results})
}

// cooldownResponse is the GET /api/cooldown payload: every cooling model keyed
// by "provider/model", with the same per-entry shape as ~/.xylem/cooldown.json.
type cooldownResponse struct {
	Cooldown map[string]core.CooldownView `json:"cooldown"`
}

// Cooldown GET /api/cooldown
//
// Returns every model currently cooling down. When SurrealDB is reachable the
// list is read from the database (the durable copy); otherwise it falls back to
// the in-memory cooldown map, so the endpoint keeps working in degraded mode.
func Cooldown(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, cooldownResponse{Cooldown: core.GetActiveCooldowns()})
}

// fallbackResponse is the /api/fallback payload: the aggregate counters plus the reason labels
// (localized here, so a CLI or a script reading the endpoint needs no translation table).
type fallbackResponse struct {
	core.FallbackReport
	Reasons []core.FallbackReasonView `json:"reasons"`
	Note    string                    `json:"note"`
}

// Fallback GET /api/fallback
//
// Failure-aware rerouting: how many requests had to change upstream, why, and which upstream
// absorbed them — plus the estimated token allowances behind the budget ordering. The numbers
// come from the request ledger; the allowances are an estimate of this gateway's own traffic
// (no vendor exposes a real balance), which the note says in so many words.
func Fallback(w http.ResponseWriter, r *http.Request) {
	report := core.GetFallbackReport(50)
	out := fallbackResponse{FallbackReport: report, Note: i18n.T("fallback.note")}
	out.Reasons = []core.FallbackReasonView{}
	for _, reason := range []core.FallbackReason{
		core.ReasonRateLimited, core.ReasonQuota, core.ReasonCapacity,
		core.ReasonUpstream, core.ReasonNetwork, core.ReasonClientError,
		core.ReasonBudget,
	} {
		count := report.ByReason[string(reason)]
		if count == 0 {
			continue
		}
		out.Reasons = append(out.Reasons, core.FallbackReasonView{
			Code:  string(reason),
			Label: i18n.T("fallback.reason." + string(reason)),
			Count: count,
		})
	}
	writeJSON(w, 200, out)
}

// InstallScript GET /install
func InstallScript(w http.ResponseWriter, r *http.Request) {
	install.HandleInstallScript(w, r)
}

// DownloadCLI GET /download/xylem
func DownloadCLI(w http.ResponseWriter, r *http.Request) {
	install.HandleDownloadCLI(w, r)
}

// ServeUI handles GET /ui/* — console static assets (embedded in the binary).
func ServeUI(w http.ResponseWriter, r *http.Request) {
	web.ServeUI(w, r)
}
