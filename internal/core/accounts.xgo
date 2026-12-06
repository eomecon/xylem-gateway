package core

// Account-level routing: selection and failover when one provider has multiple accounts (multiple keys).

import (
	"sync/atomic"
	"time"
)

// accountCooldown is the cooldown after an account failure; round-robin skips the account while cooling down.
const accountCooldown = 60 * time.Second

// enabledAccounts returns the provider's usable accounts (also handling the single api_key field).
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

// accountKey identifies an account in runtime state (name first, falling back to the key itself).
func accountKey(a AccountConfig) string {
	if a.Name != "" {
		return a.Name
	}
	return a.APIKey
}

// accountOrder returns the account attempt order for this request:
// expanded by weight, starting from the round-robin cursor, deduped and filtered by cooldown state;
// if every account is cooling down they are still returned (to avoid total unavailability).
func (r *ModelRegistry) accountOrder(p *ProviderConfig) []AccountConfig {
	accounts := enabledAccounts(p)
	if len(accounts) == 0 {
		return nil
	}
	// expand weights into slots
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

// markAccountFailure marks a failed account as cooling down.
func (r *ModelRegistry) markAccountFailure(provider string, a AccountConfig) {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	if r.cooldown[provider] == nil {
		r.cooldown[provider] = map[string]time.Time{}
	}
	r.cooldown[provider][accountKey(a)] = time.Now().Add(accountCooldown)
}

// markAccountSuccess clears the account cooldown.
func (r *ModelRegistry) markAccountSuccess(provider string, a AccountConfig) {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	if m := r.cooldown[provider]; m != nil {
		delete(m, accountKey(a))
	}
}
