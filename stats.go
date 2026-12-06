package main

import (
	"net/http"
	"strings"
	"sync"
	"time"
)

// RequestLog 是单次请求的留痕：客户端请求了什么模型、实际路由到哪、结果如何。
// Status=ok 表示请求到达网关并被上游成功处理；error 带原因。
type RequestLog struct {
	Time      string `json:"time"`
	Source    string `json:"source"` // openai / anthropic / responses
	Client    string `json:"client"` // Claude Code / Codex CLI / curl …（由 User-Agent 识别）
	UserAgent string `json:"user_agent,omitempty"`
	Requested string `json:"requested"`
	Provider  string `json:"provider"`
	Model     string `json:"model"`
	Status    string `json:"status"`
	Error     string `json:"error,omitempty"`
	LatencyMs int64  `json:"latency_ms"`
	TokensIn  int    `json:"tokens_in"`
	TokensOut int    `json:"tokens_out"`
}

type StatsSnapshot struct {
	Total      int64            `json:"total"`
	OK         int64            `json:"ok"`
	Err        int64            `json:"err"`
	BySource   map[string]int64 `json:"by_source"`
	ByClient   map[string]int64 `json:"by_client"`
	ByProvider map[string]int64 `json:"by_provider"`
	ByModel    map[string]int64 `json:"by_model"`
	Recent     []RequestLog     `json:"recent"`
}

const maxRecentLogs = 200

var (
	statsMu     sync.Mutex
	statsTotal  int64
	statsOK     int64
	statsErr    int64
	statsSource = map[string]int64{}
	statsClient = map[string]int64{}
	statsProv   = map[string]int64{}
	statsModel  = map[string]int64{}
	statsRecent []RequestLog
)

func recordStat(l RequestLog) {
	statsMu.Lock()
	defer statsMu.Unlock()
	statsTotal++
	if l.Status == "ok" {
		statsOK++
	} else {
		statsErr++
	}
	src := l.Source
	if src == "" {
		src = "unknown"
	}
	statsSource[src]++
	client := l.Client
	if client == "" {
		client = "unknown"
	}
	statsClient[client]++
	if l.Provider != "" {
		statsProv[l.Provider]++
	}
	if l.Model != "" {
		statsModel[l.Provider+"/"+l.Model]++
	}
	statsRecent = append(statsRecent, RequestLog{})
	copy(statsRecent[1:], statsRecent[:len(statsRecent)-1])
	statsRecent[0] = l
	if len(statsRecent) > maxRecentLogs {
		statsRecent = statsRecent[:maxRecentLogs]
	}
}

// RecordRequest 记录一次经过网关的对话请求（成功或失败）。
func RecordRequest(req *ChatRequest, resp *ChatResponse, err error, d time.Duration) {
	l := RequestLog{
		Time:      time.Now().Format("2006-01-02 15:04:05"),
		LatencyMs: d.Milliseconds(),
		Status:    "ok",
	}
	if req != nil {
		l.Source = req.Source
		l.Client = req.Client
		l.Requested = req.Model
		if l.Requested == "" {
			l.Requested = "auto"
		}
	}
	if resp != nil {
		if resp.Route != nil {
			l.Provider = resp.Route.Provider
			l.Model = resp.Route.Model
		}
		if l.Model == "" {
			l.Model = resp.Model
		}
		l.TokensIn = resp.Usage.PromptTokens
		l.TokensOut = resp.Usage.CompletionTokens
	}
	if err != nil {
		l.Status = "error"
		l.Error = err.Error()
	}
	recordStat(l)
}

// RecordRejected 记录被网关直接拒绝的请求（鉴权失败、请求体不合法等）。
func RecordRejected(source, client, requested, reason string) {
	if requested == "" {
		requested = "-"
	}
	recordStat(RequestLog{
		Time:      time.Now().Format("2006-01-02 15:04:05"),
		Source:    source,
		Client:    client,
		Requested: requested,
		Status:    "rejected",
		Error:     reason,
	})
}

// DetectClient 根据 User-Agent 识别客户端类型，返回展示名与原始 UA。
func DetectClient(r *http.Request) (name, ua string) {
	if r == nil {
		return "", ""
	}
	ua = strings.TrimSpace(r.Header.Get("User-Agent"))
	low := strings.ToLower(ua)
	switch {
	case low == "":
		return "unknown", ""
	case strings.Contains(low, "claude-cli"), strings.Contains(low, "claude-code"):
		return "Claude Code", ua
	case strings.Contains(low, "codex"):
		return "Codex CLI", ua
	case strings.Contains(low, "cursor"):
		return "Cursor", ua
	case strings.Contains(low, "windsurf"):
		return "Windsurf", ua
	case strings.Contains(low, "cline"):
		return "Cline", ua
	case strings.Contains(low, "continue"):
		return "Continue", ua
	case strings.Contains(low, "aider"):
		return "Aider", ua
	case strings.Contains(low, "xylem-cli"):
		return "xylem CLI", ua
	case strings.Contains(low, "openai-python"), strings.Contains(low, "openai/"):
		return "OpenAI SDK", ua
	case strings.Contains(low, "anthropic-python"), strings.Contains(low, "anthropic/"):
		return "Anthropic SDK", ua
	case strings.Contains(low, "curl"):
		return "curl", ua
	case strings.Contains(low, "python-requests"), strings.Contains(low, "httpx"), strings.Contains(low, "go-http-client"):
		return "HTTP client", ua
	}
	if i := strings.IndexByte(ua, ' '); i > 0 {
		return ua[:minInt(i, 32)], ua
	}
	return ua[:minInt(len(ua), 32)], ua
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// GetStats 返回累计计数与最近请求留痕。
func GetStats() StatsSnapshot {
	statsMu.Lock()
	defer statsMu.Unlock()
	cp := func(m map[string]int64) map[string]int64 {
		out := make(map[string]int64, len(m))
		for k, v := range m {
			out[k] = v
		}
		return out
	}
	recent := make([]RequestLog, len(statsRecent))
	copy(recent, statsRecent)
	return StatsSnapshot{
		Total:      statsTotal,
		OK:         statsOK,
		Err:        statsErr,
		BySource:   cp(statsSource),
		ByClient:   cp(statsClient),
		ByProvider: cp(statsProv),
		ByModel:    cp(statsModel),
		Recent:     recent,
	}
}

// ResetStats 清空统计（供控制台使用）。
func ResetStats() {
	statsMu.Lock()
	defer statsMu.Unlock()
	statsTotal, statsOK, statsErr = 0, 0, 0
	statsSource = map[string]int64{}
	statsClient = map[string]int64{}
	statsProv = map[string]int64{}
	statsModel = map[string]int64{}
	statsRecent = nil
}
