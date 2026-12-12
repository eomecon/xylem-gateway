package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/eomecon/xylem/internal/fsx"
)

// modelCooldown 是「provider/model 现在能不能试」的运行时判断。
// 跟 healthStats 平级，同一个 key 空间（"provider/model"）。
type modelCooldown struct {
	Until      time.Time `json:"until"`       // 这个时刻之前别试
	Level      int       `json:"level"`       // 冷却阶梯第几档（0 起）
	Streak     int       `json:"streak"`      // 连续失败（正）或连续恢复（负）次数
	HardReason string    `json:"hard_reason"` // 401/403/429/402 的原因描述
}

// cooldownFile 是持久化到 ~/.xylem/cooldown.json 的形状。
type cooldownFile struct {
	Version  int                      `json:"version"`
	Cooldown map[string]modelCooldown `json:"cooldown"`
}

// errorKind 是上游错误的分类，决定升不升档、用不用 Retry-After。
type errorKind int

const (
	errorKindNetwork errorKind = iota
	errorKindRateLimit
	errorKindAuth
	errorKindQuota
	errorKindUpstream
	errorKindOther
)

func (k errorKind) String() string {
	switch k {
	case errorKindRateLimit:
		return "rate limited"
	case errorKindAuth:
		return "auth failed"
	case errorKindQuota:
		return "quota exceeded"
	case errorKindUpstream:
		return "upstream error"
	case errorKindNetwork:
		return "network error"
	default:
		return "unknown error"
	}
}

// classifyUpstreamError 把上游错误分类，决定升不升档、用不用 Retry-After。
func classifyUpstreamError(err error) (errorKind, time.Duration) {
	if err == nil {
		return errorKindOther, 0
	}
	var ue *UpstreamError
	if !errors.As(err, &ue) {
		return errorKindNetwork, 0
	}
	switch ue.StatusCode {
	case 429:
		return errorKindRateLimit, extractRetryAfter(ue)
	case 401, 403:
		return errorKindAuth, 0
	case 402:
		return errorKindQuota, 0
	default:
		if ue.StatusCode >= 500 {
			return errorKindUpstream, 0
		}
		return errorKindOther, 0
	}
}

// maxRetryAfter caps an upstream-supplied Retry-After. The value bypasses the
// cooldown ladder entirely, so an unbounded one (a hostile or broken upstream
// answering 86400) would park a model for a day.
const maxRetryAfter = 1 * time.Hour

// extractRetryAfter 从上游错误里提取恢复时间。优先看 HTTP 头 Retry-After，
// 其次看错误体里的 retry_after / resets_in / reset_at 字段。
func extractRetryAfter(ue *UpstreamError) time.Duration {
	if ue == nil {
		return 0
	}
	if d := retryAfterFromHeader(ue.Header); d > 0 {
		return d
	}
	return retryAfterFromBody(ue.Message)
}

// retryAfterFromHeader reads the Retry-After header in either wire form:
// delta-seconds ("120") or an HTTP date ("Wed, 21 Oct 2015 07:28:00 GMT").
func retryAfterFromHeader(h http.Header) time.Duration {
	if h == nil {
		return 0
	}
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if at, err := http.ParseTime(v); err == nil {
		if d := time.Until(at); d > 0 {
			return d
		}
	}
	return 0
}

// retryAfterFromBody reads the vendor fields an upstream may put in the error
// body instead of the header: OpenAI's retry_after, and the resets_in /
// reset_at pair some rate limiters use.
func retryAfterFromBody(body string) time.Duration {
	body = strings.TrimSpace(body)
	if body == "" {
		return 0
	}
	var fields map[string]any
	if json.Unmarshal([]byte(body), &fields) != nil {
		return 0
	}
	num := func(key string) (time.Duration, bool) {
		raw, ok := fields[key]
		if !ok {
			return 0, false
		}
		f, ok := raw.(float64)
		if !ok || f <= 0 {
			return 0, false
		}
		return time.Duration(f * float64(time.Second)), true
	}
	for _, key := range []string{"retry_after", "resets_in", "reset_after"} {
		if d, ok := num(key); ok {
			return d
		}
	}
	// reset_at is an absolute epoch second, not a delta.
	if raw, ok := fields["reset_at"]; ok {
		if f, ok := raw.(float64); ok && f > 0 {
			if d := time.Until(time.Unix(int64(f), 0)); d > 0 {
				return d
			}
		}
	}
	return 0
}

// updateCooldown 记一次尝试的结果，决定升档还是降档。
// 由 updateHealth 的调用点顺带调（gateway.go / stream_registry.go 那四处）。
//
// 持久化走 SurrealDB（cooldown + health 同一事务）；数据库不可用时降级写回
// cooldown.json，保证降级期间也不丢冷却状态。
func (r *ModelRegistry) updateCooldown(provider, model string, err error) {
	key := provider + "/" + model
	kind, retryAfter := classifyUpstreamError(err)

	r.stateMu.Lock()
	if r.modelCooldowns == nil {
		r.modelCooldowns = make(map[string]*modelCooldown)
	}
	c := r.modelCooldowns[key]
	// Lazy entry creation: only allocate on failure or when an existing entry must be updated
	if c == nil && err == nil {
		r.stateMu.Unlock()
		return
	}
	if c == nil {
		c = &modelCooldown{}
		r.modelCooldowns[key] = c
	}

	cfg := r.cooldownConfig()

	if err == nil {
		// 成功：连续恢复。streak 变负，到阈值降一档。
		if c.Streak > 0 {
			c.Streak = 0
		}
		c.Streak--
		if c.Streak <= -cfg.StreakDown && c.Level > 0 {
			c.Level--
			c.Streak = 0
			// Clean up fully recovered entries
			if c.Level == 0 {
				delete(r.modelCooldowns, key)
				r.stateMu.Unlock()
				r.persistCooldownDeleted(key)
				return
			}
			rec, health := r.cooldownSnapshotLocked(key)
			r.stateMu.Unlock()
			r.persistCooldown(rec, health)
			return
		}
		r.stateMu.Unlock()
		return
	}

	// 失败：连续失败。streak 变正。
	if c.Streak < 0 {
		c.Streak = 0
	}
	c.Streak++

	// 429 带 Retry-After：直接用上游给的时间，不走阶梯。
	if retryAfter > 0 {
		if retryAfter > maxRetryAfter {
			retryAfter = maxRetryAfter
		}
		c.Until = time.Now().Add(retryAfter)
		c.HardReason = kind.String()
		rec, health := r.cooldownSnapshotLocked(key)
		r.stateMu.Unlock()
		r.persistCooldown(rec, health)
		return
	}

	// 升档判断：连续失败 / 错误率 / 硬错误，任一触发。
	shouldUp := c.Streak >= cfg.StreakUp ||
		(kind == errorKindAuth || kind == errorKindRateLimit || kind == errorKindQuota)

	if !shouldUp {
		// 再查错误率（样本够才算）— 在锁内直接读，避免 TOCTOU
		stats := r.healthStats[key]
		if stats != nil &&
			stats.RequestCount >= int64(cfg.MinSamples) &&
			stats.ErrorRate >= cfg.ErrorRateUp {
			shouldUp = true
		}
	}

	if shouldUp {
		steps := cfg.StepsOrDefault()
		if c.Level < len(steps) {
			c.Level++
			c.Until = time.Now().Add(steps[c.Level-1])
			c.Streak = 0 // 升档后重新数
			c.HardReason = kind.String()
		} else {
			// 已到最高档，只刷新冷却时间
			c.Until = time.Now().Add(steps[len(steps)-1])
		}
		rec, health := r.cooldownSnapshotLocked(key)
		r.stateMu.Unlock()
		r.persistCooldown(rec, health)
		return
	}
	r.stateMu.Unlock()
}

// cooldownSnapshotLocked copies one model's cooldown record and health stats so
// they can be persisted after the lock is released (a network write must not
// run while holding stateMu). The caller holds stateMu.
func (r *ModelRegistry) cooldownSnapshotLocked(key string) (CooldownRecord, *HealthSnapshot) {
	var rec CooldownRecord
	if c := r.modelCooldowns[key]; c != nil {
		rec = CooldownRecord{
			Model:      key,
			Until:      c.Until,
			Level:      c.Level,
			Streak:     c.Streak,
			HardReason: c.HardReason,
		}
	}
	var health *HealthSnapshot
	if h := r.healthStats[key]; h != nil {
		health = &HealthSnapshot{
			RequestCount:   h.RequestCount,
			ErrorCount:     h.ErrorCount,
			TotalLatencyMs: h.TotalLatencyMs,
			LatencyMs:      h.LatencyMs,
			ErrorRate:      h.ErrorRate,
			LastUpdated:    h.LastUpdated,
		}
	}
	return rec, health
}

// persistCooldown writes one model's cooldown + health to SurrealDB in a single
// transaction. When the database is unavailable it falls back to cooldown.json,
// so no cooldown is lost in degraded mode.
func (r *ModelRegistry) persistCooldown(rec CooldownRecord, health *HealthSnapshot) {
	if rec.Model == "" {
		return
	}
	if writeCooldownTxToSurreal(rec.Model, rec, health) {
		return // SurrealDB is the source of truth; never write the file too
	}
	if err := r.saveCooldowns(); err != nil {
		fmt.Fprintf(os.Stderr, "[xylem] cooldown persist failed: %v\n", err)
	}
}

// persistCooldownDeleted removes one model's cooldown from SurrealDB. When the
// database is unavailable it falls back to rewriting cooldown.json.
func (r *ModelRegistry) persistCooldownDeleted(key string) {
	if deleteCooldownFromSurreal(key) {
		return
	}
	if err := r.saveCooldowns(); err != nil {
		fmt.Fprintf(os.Stderr, "[xylem] cooldown persist failed: %v\n", err)
	}
}

// isCoolingDown 报告 provider/model 现在该不该跳过。
func (r *ModelRegistry) isCoolingDown(provider, model string) bool {
	key := provider + "/" + model

	r.stateMu.RLock()
	c := r.modelCooldowns[key]
	r.stateMu.RUnlock()

	if c == nil {
		return false
	}
	return time.Now().Before(c.Until)
}

// providerAllCooling reports whether every enabled model of p is cooling down.
// A provider with no models (or none enabled) is NOT cooling: there is nothing
// to avoid, and treating it as cooling would let a misconfiguration reorder
// providers for no reason. The caller must not hold stateMu.
func (r *ModelRegistry) providerAllCooling(p *ProviderConfig) bool {
	if p == nil {
		return false
	}
	r.stateMu.RLock()
	defer r.stateMu.RUnlock()
	now := time.Now()
	enabled := 0
	for _, m := range p.Models {
		if !isEnabled(m.Enabled) {
			continue
		}
		enabled++
		c := r.modelCooldowns[p.Name+"/"+m.Name]
		if c == nil || !now.Before(c.Until) {
			return false
		}
	}
	return enabled > 0
}

// cooldownAwareProviderOrder moves providers whose every enabled model is
// cooling down behind the rest, preserving the configured priority order
// inside both groups. It never drops a provider and never returns an empty
// order: when all providers are cooling the original order comes back, so the
// request still reaches the first provider and its real upstream error is what
// the client sees (instead of a misleading "no available models").
//
// Providers that are unknown or have no usable model stay in place — "no
// models" is not "all models cooling".
//
// The caller holds r.mu (read) for the duration; this only takes stateMu, in
// the mu -> stateMu order used everywhere else, and never goes back to r.mu.
func (r *ModelRegistry) cooldownAwareProviderOrder(order []string) []string {
	if len(order) < 2 {
		return order
	}
	ready := make([]string, 0, len(order))
	cooling := make([]string, 0, len(order))
	for _, name := range order {
		if p, ok := r.Providers[name]; ok && r.providerAllCooling(p) {
			cooling = append(cooling, name)
			continue
		}
		ready = append(ready, name)
	}
	if len(cooling) == 0 || len(ready) == 0 {
		// Nothing to reorder, or everything is cooling: keep the configured
		// order so the first provider is still attempted.
		return order
	}
	return append(ready, cooling...)
}

// getCooldownInfo returns cooldown information for a model, or nil if not cooling down.
func (r *ModelRegistry) getCooldownInfo(key string) *CooldownInfo {
	r.stateMu.RLock()
	defer r.stateMu.RUnlock()

	cd, ok := r.modelCooldowns[key]
	if !ok || cd == nil {
		return nil
	}

	now := time.Now()
	if now.After(cd.Until) {
		return nil // cooldown expired
	}

	// Copy the value to avoid returning a pointer into shared state
	until := cd.Until
	return &CooldownInfo{
		Until:      &until,
		Level:      cd.Level,
		HardReason: cd.HardReason,
	}
}

// CooldownInfo carries cooldown information for display.
type CooldownInfo struct {
	Until      *time.Time
	Level      int
	HardReason string
}

// healthSnapshot 拿一个模型的错误率快照（给 updateCooldown 用）。
// 返回副本以避免共享指针。
func (r *ModelRegistry) healthSnapshot(key string) *HealthStats {
	r.stateMu.RLock()
	defer r.stateMu.RUnlock()
	if s := r.healthStats[key]; s != nil {
		cp := *s
		return &cp
	}
	return nil
}

// cooldownConfig 返回当前生效的冷却配置（零值走默认）。
// 返回的 CooldownConfig 所有字段都已填充默认值，调用方直接用即可。
func (r *ModelRegistry) cooldownConfig() CooldownConfig {
	var c CooldownConfig
	r.mu.RLock()
	if r.Routing.Cooldown != nil {
		c = *r.Routing.Cooldown
	}
	r.mu.RUnlock()
	// 填充默认值
	if len(c.Steps) == 0 {
		c.Steps = []int{60, 300, 600, 1800, 3600, 5400, 7200}
	}
	if c.StreakUp <= 0 {
		c.StreakUp = 3
	}
	if c.StreakDown <= 0 {
		c.StreakDown = 3
	}
	if c.ErrorRateUp <= 0 {
		c.ErrorRateUp = 0.30
	}
	if c.ErrorRateDown <= 0 {
		c.ErrorRateDown = 0.10
	}
	if c.MinSamples <= 0 {
		c.MinSamples = 10
	}
	return c
}

// saveCooldowns 把当前状态原子写进 cooldownPath()。
// 升档、降档、到点清除时调；写失败只 log 不中断。
func (r *ModelRegistry) saveCooldowns() error {
	r.stateMu.RLock()
	file := cooldownFile{
		Version:  1,
		Cooldown: make(map[string]modelCooldown, len(r.modelCooldowns)),
	}
	for k, v := range r.modelCooldowns {
		file.Cooldown[k] = *v
	}
	r.stateMu.RUnlock()

	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	return fsx.WriteFileAtomic(cooldownPath(), data, 0o600)
}

// loadCooldowns 启动时从 cooldownPath() 读回，过滤过期的。
func (r *ModelRegistry) loadCooldowns() {
	data, err := os.ReadFile(cooldownPath())
	if err != nil {
		return // 文件不存在不算错误（首次运行）
	}

	var file cooldownFile
	if err := json.Unmarshal(data, &file); err != nil {
		return
	}

	r.stateMu.Lock()
	defer r.stateMu.Unlock()

	if r.modelCooldowns == nil {
		r.modelCooldowns = make(map[string]*modelCooldown)
	}

	now := time.Now()
	for k, v := range file.Cooldown {
		// 过滤过期的
		if now.Before(v.Until) {
			c := v
			r.modelCooldowns[k] = &c
		}
	}
}

// cooldownPath 返回冷却状态持久化的路径。
func cooldownPath() string {
	if p := os.Getenv("XYLEM_COOLDOWN"); p != "" {
		return p
	}
	return filepath.Join(ConfigDir(), "cooldown.json")
}

// LoadCooldownsFromSurreal replaces the in-memory cooldown map with the active
// set held in SurrealDB. Called once after the cooldown sink is attached, so a
// restart picks up the cooldowns written to the database instead of an empty
// map (the file is no longer written while the database is reachable). When the
// database is unavailable the call is a no-op and the file-loaded state stands.
func (r *ModelRegistry) LoadCooldownsFromSurreal() {
	recs, ok := listCooldownsFromSurreal()
	if !ok {
		return
	}
	now := time.Now()
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	// The database is the durable source of truth once reachable: replace the
	// file-loaded map with the active set it holds (possibly empty).
	r.modelCooldowns = make(map[string]*modelCooldown, len(recs))
	for _, rec := range recs {
		if rec.Model == "" || !now.Before(rec.Until) {
			continue
		}
		r.modelCooldowns[rec.Model] = &modelCooldown{
			Until:      rec.Until,
			Level:      rec.Level,
			Streak:     rec.Streak,
			HardReason: rec.HardReason,
		}
	}
}

// CooldownView is one cooling model's shape in GET /api/cooldown. It mirrors
// the cooldown.json entry shape so an existing consumer keeps working.
type CooldownView struct {
	Until      time.Time `json:"until"`
	Level      int       `json:"level"`
	Streak     int       `json:"streak"`
	HardReason string    `json:"hard_reason,omitempty"`
}

// GetActiveCooldowns returns every cooling model, keyed by "provider/model",
// in the same shape as the cooldown section of ~/.xylem/cooldown.json. It is the
// source for GET /api/cooldown: SurrealDB when reachable (the durable copy),
// otherwise the in-memory map (degraded mode).
func GetActiveCooldowns() map[string]CooldownView {
	out := map[string]CooldownView{}
	if recs, ok := listCooldownsFromSurreal(); ok {
		for _, rec := range recs {
			if rec.Model == "" {
				continue
			}
			out[rec.Model] = CooldownView{
				Until:      rec.Until,
				Level:      rec.Level,
				Streak:     rec.Streak,
				HardReason: rec.HardReason,
			}
		}
		return out
	}
	reg := CurrentRegistry()
	if reg == nil {
		return out
	}
	reg.stateMu.RLock()
	defer reg.stateMu.RUnlock()
	now := time.Now()
	for k, c := range reg.modelCooldowns {
		if c == nil || !now.Before(c.Until) {
			continue
		}
		out[k] = CooldownView{
			Until:      c.Until,
			Level:      c.Level,
			Streak:     c.Streak,
			HardReason: c.HardReason,
		}
	}
	return out
}

// CooldownConfig 是配置文件的冷却配置形状。
type CooldownConfig struct {
	// Steps 是阶梯秒数；nil 用默认 [60,300,600,1800,3600,5400,7200]。
	Steps []int `json:"steps,omitempty"`
	// StreakUp 是连续失败多少次升档；0 用默认 3。
	StreakUp int `json:"streak_up,omitempty"`
	// ErrorRateUp 是错误率多少升档；0 用默认 0.30。
	ErrorRateUp float64 `json:"error_rate_up,omitempty"`
	// StreakDown 是连续恢复多少次降档；0 用默认 3。
	StreakDown int `json:"streak_down,omitempty"`
	// ErrorRateDown 是错误率多少降档；0 用默认 0.10。
	ErrorRateDown float64 `json:"error_rate_down,omitempty"`
	// MinSamples 是错误率阈值的最小样本；0 用默认 10。
	MinSamples int `json:"min_samples,omitempty"`
}

// StepsOrDefault 返回生效的阶梯（零值走默认）。
func (c CooldownConfig) StepsOrDefault() []time.Duration {
	steps := c.Steps
	if len(steps) == 0 {
		steps = []int{60, 300, 600, 1800, 3600, 5400, 7200}
	}
	out := make([]time.Duration, len(steps))
	for i, s := range steps {
		out[i] = time.Duration(s) * time.Second
	}
	return out
}

// (defaults are filled inline by cooldownConfig; no separate OrDefault methods needed)
