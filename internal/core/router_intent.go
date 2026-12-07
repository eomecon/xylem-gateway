package core

import "strings"

// Intent is the classified task type of a request. The router weights capability against cost and
// latency per intent (see router_scorer.go), so the same candidate pool yields different picks for
// a chat turn and a tool-driven coding turn.
type Intent string

const (
	IntentChat      Intent = "chat"      // simple Q&A, short replies
	IntentCode      Intent = "code"      // code generation, debugging, tool calls
	IntentReasoning Intent = "reasoning" // analysis, multi-step logic, trade-offs
	IntentLong      Intent = "long"      // long document processing
)

const (
	// intentLongMinBytes is the conversation size in bytes (len() on string content) above which a
	// request counts as long-document work. ~200KB is roughly 50k tokens of English or 60-100k
	// tokens of CJK, i.e. clearly past "a few files in context" territory.
	intentLongMinBytes = 200000
	// intentLongMinContext is the smallest window a long-document candidate must offer.
	intentLongMinContext = 200000
)

// classifyIntent assigns a task type using request shape (tools, size) plus the LAST user message.
//
// It deliberately ignores the whole transcript: agent system prompts and long histories carry code
// vocabulary on every turn, so scoring the transcript would label everything "code". Rule-based on
// purpose — it runs in microseconds per request, costs nothing, and is deterministic; a model-based
// classifier would add a round trip to every turn to answer a question whose answer is already
// visible in the request shape.
func classifyIntent(req *ChatRequest) Intent {
	if req == nil || len(req.Messages) == 0 {
		return IntentChat
	}
	totalBytes := 0
	for _, m := range req.Messages {
		totalBytes += len(m.Content)
	}
	if totalBytes >= intentLongMinBytes {
		return IntentLong
	}
	// A request that carries tool definitions is an agent turn: correctness and multi-step
	// tool use matter more than price.
	if len(req.Tools) > 0 {
		return IntentCode
	}
	last := lastUserContent(req.Messages)
	code := keywordScore(last, codeSignals)
	reason := keywordScore(last, reasoningSignals)
	switch {
	case code == 0 && reason == 0:
		return IntentChat
	case code >= reason: // ties go to code: a wrong code pick is more visible than a wrong chat pick
		return IntentCode
	default:
		return IntentReasoning
	}
}

// signal pairs a keyword with its weight. Strong signals are shapes only code (fences, declarations)
// or shapes only analysis (trade-off phrasing) produce; weak ones are everyday words.
type signal struct {
	word   string
	weight int
}

var codeSignals = []signal{
	{"```", 3}, {"func ", 3}, {"def ", 3}, {"class ", 3}, {"import ", 3}, {"package ", 3},
	{"traceback", 3}, {"stack trace", 3}, {"编译错误", 3}, {"<html", 3}, {"select ", 2},
	{"code", 1}, {"bug", 1}, {"error", 1}, {"fix", 1}, {"debug", 1}, {"refactor", 1},
	{"compile", 1}, {"syntax", 1}, {"test", 1}, {"api", 1}, {"sql", 1}, {"json", 1},
	{"regex", 1}, {"git ", 1}, {"docker", 1}, {"curl ", 1}, {"代码", 2}, {"报错", 2},
	{"调试", 2}, {"重构", 2}, {"编译", 2}, {"函数", 1}, {"接口", 1}, {"部署", 1},
	{"脚本", 1}, {"单元测试", 2}, {"异常", 1},
}

var reasoningSignals = []signal{
	{"pros and cons", 3}, {"trade-off", 3}, {"tradeoff", 3}, {"compare", 2}, {"analyze", 2},
	{"evaluate", 2}, {"why ", 2}, {"推理", 3}, {"权衡", 3}, {"优缺点", 3}, {"论证", 2},
	{"explain", 1}, {"analysis", 1}, {"complex", 1}, {"strategy", 1}, {"分析", 2},
	{"为什么", 2}, {"比较", 2}, {"评估", 2}, {"方案", 1}, {"解释", 1}, {"影响", 1},
	{"结论", 1}, {"依据", 1},
}

// keywordScore sums the weights of matched signals (0 when none match).
func keywordScore(s string, signals []signal) int {
	if s == "" {
		return 0
	}
	low := strings.ToLower(s)
	score := 0
	for _, sig := range signals {
		if strings.Contains(low, strings.ToLower(sig.word)) {
			score += sig.weight
		}
	}
	return score
}

// lastUserContent returns the content of the most recent user message ("" when there is none).
func lastUserContent(messages []Message) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			return messages[i].Content
		}
	}
	return ""
}
