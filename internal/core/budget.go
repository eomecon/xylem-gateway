package core

import (
	"sync"
	"time"
)

// Estimated token allowances.
//
// Some providers bill a fixed daily/monthly pool, and when it is gone every request is a hard
// 429. Knowing "this provider is already over its configured allowance" before trying it is
// worth more than learning it from the failure.
//
// It is an ESTIMATE and nothing else: none of the vendors expose a remaining-balance API, so the
// numbers here are this gateway's own ledger (tokens in + out it has seen) bucketed by day and
// month. Someone else spending the same account, a key used by another machine, or a plan reset
// the ledger never saw will all make the estimate wrong — which is exactly why exceeding it only
// reorders candidates (see preferWithinBudget) instead of dropping them or refusing the request.

// usageBucket holds token counts for the current day and month, per provider and per model.
type usageBucket struct {
	dayKey   string // 2006-01-02
	monthKey string // 2006-01
	// provider-day / provider-month and "provider/model"-day / -month counts.
	dayProvider   map[string]int64
	monthProvider map[string]int64
	dayModel      map[string]int64
	monthModel    map[string]int64
}

var (
	usageMu     sync.Mutex
	usageCounts = newUsageBucket()
)

func newUsageBucket() *usageBucket {
	return &usageBucket{
		dayProvider:   map[string]int64{},
		monthProvider: map[string]int64{},
		dayModel:      map[string]int64{},
		monthModel:    map[string]int64{},
	}
}

// roll resets the buckets when the calendar day/month changed. The month bucket is recomputed
// from scratch on a month boundary because the previous month's total is not carried over.
func (b *usageBucket) roll(now time.Time) {
	day, month := now.Format("2006-01-02"), now.Format("2006-01")
	if b.dayKey != day {
		b.dayKey = day
		b.dayProvider = map[string]int64{}
		b.dayModel = map[string]int64{}
	}
	if b.monthKey != month {
		b.monthKey = month
		b.monthProvider = map[string]int64{}
		b.monthModel = map[string]int64{}
	}
}

// add counts one request's tokens. It is called from applyStatLocked, so the ledger replay at
// startup seeds the same buckets as live traffic.
func (b *usageBucket) add(at time.Time, provider, model string, tokens int64) {
	if provider == "" || tokens <= 0 {
		return
	}
	b.roll(at)
	b.dayProvider[provider] += tokens
	b.monthProvider[provider] += tokens
	key := provider + "/" + model
	b.dayModel[key] += tokens
	b.monthModel[key] += tokens
}

// usage returns the day and month totals for a provider and for one of its models.
func (b *usageBucket) usage(now time.Time, provider, model string) (dayProvider, monthProvider, dayModel, monthModel int64) {
	b.roll(now)
	key := provider + "/" + model
	return b.dayProvider[provider], b.monthProvider[provider], b.dayModel[key], b.monthModel[key]
}

// budgetAdd counts the tokens of one recorded request. The ledger line's own timestamp is used so
// a replayed file lands in the bucket it belongs to instead of inflating today's number.
func budgetAdd(l RequestLog) {
	tokens := int64(l.TokensIn + l.TokensOut)
	if tokens <= 0 || l.Provider == "" {
		return
	}
	at := time.Now()
	if t, err := time.Parse("2006-01-02 15:04:05", l.Time); err == nil {
		at = t
	}
	usageMu.Lock()
	usageCounts.add(at, l.Provider, l.Model, tokens)
	usageMu.Unlock()
}

// overBudget reports whether a provider/model has used up its configured allowance.
//
// A provider-level limit covers all of that provider's models; a model-level limit covers only
// itself. Either one being exceeded is enough — the provider limit is the account, the model
// limit is a per-model cap the user asked for on top.
func (r *ModelRegistry) overBudget(p *ProviderConfig, m *ModelConfig) bool {
	if p == nil {
		return false
	}
	providerDay, providerMonth := p.DailyTokenLimit, p.MonthlyTokenLimit
	var modelDay, modelMonth int64
	if m != nil {
		modelDay, modelMonth = m.DailyTokenLimit, m.MonthlyTokenLimit
	}
	if providerDay <= 0 && providerMonth <= 0 && modelDay <= 0 && modelMonth <= 0 {
		return false
	}
	modelName := ""
	if m != nil {
		modelName = m.Name
	}
	now := time.Now()
	usageMu.Lock()
	usedDayP, usedMonthP, usedDayM, usedMonthM := usageCounts.usage(now, p.Name, modelName)
	usageMu.Unlock()
	if providerDay > 0 && usedDayP >= providerDay {
		return true
	}
	if providerMonth > 0 && usedMonthP >= providerMonth {
		return true
	}
	if modelDay > 0 && usedDayM >= modelDay {
		return true
	}
	if modelMonth > 0 && usedMonthM >= modelMonth {
		return true
	}
	return false
}

// BudgetView is one provider/model's estimated consumption, for the console.
type BudgetView struct {
	Provider    string `json:"provider"`
	Model       string `json:"model"`
	UsedDay     int64  `json:"used_day"`
	UsedMonth   int64  `json:"used_month"`
	DayLimit    int64  `json:"day_limit,omitempty"`
	MonthLimit  int64  `json:"month_limit,omitempty"`
	OverBudget  bool   `json:"over_budget"`
	LimitSource string `json:"limit_source,omitempty"` // "provider" / "model" when a limit applies
}

// budgetViews lists the estimated usage of every configured model that has a limit on it or on
// its provider. A gateway with no limits configured returns nothing, which is the honest answer:
// there is no allowance to report.
func (r *ModelRegistry) budgetViews() []BudgetView {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := []BudgetView{}
	now := time.Now()
	for _, name := range r.providerPriority() {
		p, ok := r.Providers[name]
		if !ok {
			continue
		}
		for i := range p.Models {
			m := &p.Models[i]
			if p.DailyTokenLimit <= 0 && p.MonthlyTokenLimit <= 0 &&
				m.DailyTokenLimit <= 0 && m.MonthlyTokenLimit <= 0 {
				continue
			}
			usageMu.Lock()
			usedDayP, usedMonthP, usedDayM, usedMonthM := usageCounts.usage(now, p.Name, m.Name)
			usageMu.Unlock()
			view := BudgetView{
				Provider:   p.Name,
				Model:      m.Name,
				UsedDay:    usedDayP,
				UsedMonth:  usedMonthP,
				DayLimit:   p.DailyTokenLimit,
				MonthLimit: p.MonthlyTokenLimit,
				OverBudget: r.overBudget(p, m),
			}
			if view.DayLimit > 0 || view.MonthLimit > 0 {
				view.LimitSource = "provider"
			}
			if m.DailyTokenLimit > 0 || m.MonthlyTokenLimit > 0 {
				view.UsedDay, view.UsedMonth = usedDayM, usedMonthM
				if view.DayLimit == 0 {
					view.DayLimit = m.DailyTokenLimit
				}
				if view.MonthLimit == 0 {
					view.MonthLimit = m.MonthlyTokenLimit
				}
				view.LimitSource = "model"
			}
			out = append(out, view)
		}
	}
	return out
}
