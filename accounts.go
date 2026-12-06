package main

// 账号级路由：同一厂商接入多个账号（多组 key）时的选择与故障转移。

import (
	"sync/atomic"
	"time"
)

// accountCooldown 是账号失败后的冷却时长，期间轮询会跳过它。
const accountCooldown = 60 * time.Second

// enabledAccounts 返回厂商的可用账号列表（兼容单 api_key 字段）。
func enabledAccounts(p *ProviderConfig) []AccountConfig {
	if len(p.Accounts) > 0 {
		out := make([]AccountConfig, 0, len(p.Accounts))
		for _, a := range p.Accounts {
			if a.Enabled != nil && !*a.Enabled {
				continue
			}
			out = append(out, a)
		}
		return out
	}
	if p.APIKey != "" {
		return []AccountConfig{{Name: "default", APIKey: p.APIKey, Weight: 1}}
	}
	return nil
}

// accountKey 是账号在运行时状态中的标识（name 优先，退回 key 本身）。
func accountKey(a AccountConfig) string {
	if a.Name != "" {
		return a.Name
	}
	return a.APIKey
}

// accountOrder 返回本次请求的账号尝试顺序：
// 按权重展开后从轮询起点开始，去重并以冷却期状态过滤；
// 若全部账号都在冷却，则仍返回它们（避免整体不可用）。
func (r *ModelRegistry) accountOrder(p *ProviderConfig) []AccountConfig {
	accounts := enabledAccounts(p)
	if len(accounts) == 0 {
		return nil
	}
	// 权重展开成槽位
	slots := make([]AccountConfig, 0, len(accounts))
	for _, a := range accounts {
		w := a.Weight
		if w <= 0 {
			w = 1
		}
		for i := 0; i < w; i++ {
			slots = append(slots, a)
		}
	}

	r.stateMu.Lock()
	counter := r.rr[p.Name]
	if counter == nil {
		counter = new(uint64)
		r.rr[p.Name] = counter
	}
	start := atomic.AddUint64(counter, 1) - 1
	cool := r.cooldown[p.Name]
	now := time.Now()
	r.stateMu.Unlock()

	start %= uint64(len(slots))
	seen := map[string]bool{}
	ordered := make([]AccountConfig, 0, len(accounts))
	cooled := make([]AccountConfig, 0, len(accounts))
	for i := 0; i < len(slots); i++ {
		a := slots[(start+uint64(i))%uint64(len(slots))]
		k := accountKey(a)
		if seen[k] {
			continue
		}
		seen[k] = true
		if until, ok := cool[k]; ok && now.Before(until) {
			cooled = append(cooled, a)
			continue
		}
		ordered = append(ordered, a)
	}
	if len(ordered) == 0 {
		return cooled
	}
	return ordered
}

// markAccountFailure 给失败账号打上冷却标记。
func (r *ModelRegistry) markAccountFailure(provider string, a AccountConfig) {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	if r.cooldown[provider] == nil {
		r.cooldown[provider] = map[string]time.Time{}
	}
	r.cooldown[provider][accountKey(a)] = time.Now().Add(accountCooldown)
}

// markAccountSuccess 清除账号冷却。
func (r *ModelRegistry) markAccountSuccess(provider string, a AccountConfig) {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	if m := r.cooldown[provider]; m != nil {
		delete(m, accountKey(a))
	}
}
