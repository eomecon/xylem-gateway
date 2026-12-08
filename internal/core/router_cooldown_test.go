package core

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCooldownEscalatesOnStreak(t *testing.T) {
	t.Setenv("XYLEM_COOLDOWN", filepath.Join(t.TempDir(), "cooldown.json"))
	reg := &ModelRegistry{
		modelCooldowns: make(map[string]*modelCooldown),
	}

	// 连续 3 次失败应该升档
	for i := 0; i < 3; i++ {
		reg.updateCooldown("test", "model", errors.New("network error"))
	}

	cd := reg.modelCooldowns["test/model"]
	if cd == nil {
		t.Fatal("cooldown should exist")
	}
	if cd.Level != 1 {
		t.Errorf("expected level 1, got %d", cd.Level)
	}
	if cd.Until.Before(time.Now().Add(50 * time.Second)) {
		t.Errorf("expected until > now+50s, got %v", cd.Until)
	}
}

func TestCooldownEscalatesFurther(t *testing.T) {
	t.Setenv("XYLEM_COOLDOWN", filepath.Join(t.TempDir(), "cooldown.json"))
	reg := &ModelRegistry{
		modelCooldowns: make(map[string]*modelCooldown),
	}

	// 连续 6 次失败应该升到第 2 档
	for i := 0; i < 6; i++ {
		reg.updateCooldown("test", "model", errors.New("network error"))
	}

	cd := reg.modelCooldowns["test/model"]
	if cd == nil {
		t.Fatal("cooldown should exist")
	}
	if cd.Level != 2 {
		t.Errorf("expected level 2, got %d", cd.Level)
	}
	if cd.Until.Before(time.Now().Add(250 * time.Second)) {
		t.Errorf("expected until > now+250s, got %v", cd.Until)
	}
}

func TestCooldownDeescalatesOnRecovery(t *testing.T) {
	t.Setenv("XYLEM_COOLDOWN", filepath.Join(t.TempDir(), "cooldown.json"))
	reg := &ModelRegistry{
		modelCooldowns: make(map[string]*modelCooldown),
	}

	// 先升到第 2 档
	for i := 0; i < 6; i++ {
		reg.updateCooldown("test", "model", errors.New("network error"))
	}

	cd := reg.modelCooldowns["test/model"]
	if cd.Level != 2 {
		t.Fatalf("expected level 2, got %d", cd.Level)
	}

	// 连续 3 次成功应该降一档
	for i := 0; i < 3; i++ {
		reg.updateCooldown("test", "model", nil)
	}

	cd = reg.modelCooldowns["test/model"]
	if cd.Level != 1 {
		t.Errorf("expected level 1 after recovery, got %d", cd.Level)
	}
}

func TestCooldownDeescalatesStepByStep(t *testing.T) {
	t.Setenv("XYLEM_COOLDOWN", filepath.Join(t.TempDir(), "cooldown.json"))
	reg := &ModelRegistry{
		modelCooldowns: make(map[string]*modelCooldown),
	}

	// 升到第 3 档
	for i := 0; i < 9; i++ {
		reg.updateCooldown("test", "model", errors.New("network error"))
	}

	cd := reg.modelCooldowns["test/model"]
	if cd.Level != 3 {
		t.Fatalf("expected level 3, got %d", cd.Level)
	}

	// 恢复 3 次应该降到第 2 档
	for i := 0; i < 3; i++ {
		reg.updateCooldown("test", "model", nil)
	}

	cd = reg.modelCooldowns["test/model"]
	if cd.Level != 2 {
		t.Errorf("expected level 2, got %d", cd.Level)
	}

	// 再恢复 3 次应该降到第 1 档
	for i := 0; i < 3; i++ {
		reg.updateCooldown("test", "model", nil)
	}

	cd = reg.modelCooldowns["test/model"]
	if cd.Level != 1 {
		t.Errorf("expected level 1, got %d", cd.Level)
	}
}

func TestCooldownNotPermanent(t *testing.T) {
	t.Setenv("XYLEM_COOLDOWN", filepath.Join(t.TempDir(), "cooldown.json"))
	reg := &ModelRegistry{
		modelCooldowns: make(map[string]*modelCooldown),
	}

	// 升到最高档（第 7 档）
	for i := 0; i < 21; i++ {
		reg.updateCooldown("test", "model", errors.New("network error"))
	}

	cd := reg.modelCooldowns["test/model"]
	if cd.Level != 7 {
		t.Fatalf("expected level 7, got %d", cd.Level)
	}

	// 恢复应该能降回 0（此时条目被清理）
	for i := 0; i < 21; i++ {
		reg.updateCooldown("test", "model", nil)
	}

	cd = reg.modelCooldowns["test/model"]
	if cd != nil {
		t.Errorf("expected cooldown entry removed after full recovery, got level %d", cd.Level)
	}
}

func TestRetryAfterOverridesSteps(t *testing.T) {
	t.Setenv("XYLEM_COOLDOWN", filepath.Join(t.TempDir(), "cooldown.json"))
	reg := &ModelRegistry{
		modelCooldowns: make(map[string]*modelCooldown),
	}

	// 模拟 429 + Retry-After: 90
	// 注意：UpstreamError 没有 RetryAfter 字段，实际实现需要从 HTTP 头提取
	// 这里先测试硬错误直接升档的行为
	err := &UpstreamError{
		StatusCode: 429,
		Message:    "rate limited",
	}

	reg.updateCooldown("test", "model", err)

	cd := reg.modelCooldowns["test/model"]
	if cd == nil {
		t.Fatal("cooldown should exist")
	}

	// 429 应该直接升档
	if cd.Level != 1 {
		t.Errorf("expected level 1 after 429, got %d", cd.Level)
	}

	// 硬错误原因应该被记录
	if cd.HardReason != "rate limited" {
		t.Errorf("expected hard_reason 'rate limited', got %q", cd.HardReason)
	}
}

func TestAuthErrorEscalatesImmediately(t *testing.T) {
	t.Setenv("XYLEM_COOLDOWN", filepath.Join(t.TempDir(), "cooldown.json"))
	reg := &ModelRegistry{
		modelCooldowns: make(map[string]*modelCooldown),
	}

	// 401 一次应该立刻升档
	err := &UpstreamError{
		StatusCode: 401,
		Message:    "unauthorized",
	}

	reg.updateCooldown("test", "model", err)

	cd := reg.modelCooldowns["test/model"]
	if cd == nil {
		t.Fatal("cooldown should exist")
	}
	if cd.Level != 1 {
		t.Errorf("expected level 1 after auth error, got %d", cd.Level)
	}
}

func TestSuccessResetsStreak(t *testing.T) {
	t.Setenv("XYLEM_COOLDOWN", filepath.Join(t.TempDir(), "cooldown.json"))
	reg := &ModelRegistry{
		modelCooldowns: make(map[string]*modelCooldown),
	}

	// 连续 2 次失败
	reg.updateCooldown("test", "model", errors.New("error 1"))
	reg.updateCooldown("test", "model", errors.New("error 2"))

	cd := reg.modelCooldowns["test/model"]
	if cd.Streak != 2 {
		t.Fatalf("expected streak 2, got %d", cd.Streak)
	}

	// 1 次成功应该把失败 streak 清零（然后变负，往降档方向走）
	reg.updateCooldown("test", "model", nil)

	cd = reg.modelCooldowns["test/model"]
	if cd.Streak >= 0 {
		t.Errorf("expected streak < 0 after success (towards de-escalation), got %d", cd.Streak)
	}

	// 再失败 2 次不应该升档（因为失败 streak 被清零了）
	reg.updateCooldown("test", "model", errors.New("error 3"))
	reg.updateCooldown("test", "model", errors.New("error 4"))

	cd = reg.modelCooldowns["test/model"]
	if cd.Level != 0 {
		t.Errorf("expected level 0 (streak reset), got %d", cd.Level)
	}
}

func TestCooldownPersistence(t *testing.T) {
	tmpDir := t.TempDir()
	cooldownFile := filepath.Join(tmpDir, "cooldown.json")
	t.Setenv("XYLEM_COOLDOWN", cooldownFile)

	reg := &ModelRegistry{
		modelCooldowns: make(map[string]*modelCooldown),
	}

	// 升到第 2 档
	for i := 0; i < 6; i++ {
		reg.updateCooldown("test", "model", errors.New("network error"))
	}

	// 保存
	if err := reg.saveCooldowns(); err != nil {
		t.Fatalf("saveCooldowns failed: %v", err)
	}

	// 验证文件存在
	if _, err := os.Stat(cooldownFile); os.IsNotExist(err) {
		t.Fatal("cooldown.json should exist")
	}

	// 重新加载
	reg2 := &ModelRegistry{
		modelCooldowns: make(map[string]*modelCooldown),
	}
	reg2.loadCooldowns()

	cd := reg2.modelCooldowns["test/model"]
	if cd == nil {
		t.Fatal("cooldown should be loaded")
	}
	if cd.Level != 2 {
		t.Errorf("expected level 2 after reload, got %d", cd.Level)
	}
	if cd.Streak != 0 {
		t.Errorf("expected streak 0 after reload, got %d", cd.Streak)
	}
}

func TestLoadCooldownsSkipsExpired(t *testing.T) {
	tmpDir := t.TempDir()
	cooldownFile := filepath.Join(tmpDir, "cooldown.json")
	t.Setenv("XYLEM_COOLDOWN", cooldownFile)

	// 手动写一个过期的冷却
	data := `{
		"version": 1,
		"cooldown": {
			"test/expired": {
				"until": "2020-01-01T00:00:00Z",
				"level": 3,
				"streak": 0,
				"hard_reason": "network error"
			},
			"test/valid": {
				"until": "2099-01-01T00:00:00Z",
				"level": 2,
				"streak": 0,
				"hard_reason": "network error"
			}
		}
	}`
	if err := os.WriteFile(cooldownFile, []byte(data), 0644); err != nil {
		t.Fatalf("write cooldown file failed: %v", err)
	}

	reg := &ModelRegistry{
		modelCooldowns: make(map[string]*modelCooldown),
	}
	reg.loadCooldowns()

	// 过期的应该被过滤
	if _, ok := reg.modelCooldowns["test/expired"]; ok {
		t.Error("expired cooldown should be filtered out")
	}

	// 有效的应该保留
	cd := reg.modelCooldowns["test/valid"]
	if cd == nil {
		t.Fatal("valid cooldown should be loaded")
	}
	if cd.Level != 2 {
		t.Errorf("expected level 2, got %d", cd.Level)
	}
}

func TestIsCoolingDown(t *testing.T) {
	reg := &ModelRegistry{
		modelCooldowns: make(map[string]*modelCooldown),
	}

	// 没有冷却
	if reg.isCoolingDown("test", "model") {
		t.Error("should not be cooling down initially")
	}

	// 设置一个未来的冷却
	reg.modelCooldowns["test/model"] = &modelCooldown{
		Until:  time.Now().Add(1 * time.Minute),
		Level:  1,
		Streak: 0,
	}

	if !reg.isCoolingDown("test", "model") {
		t.Error("should be cooling down")
	}

	// 设置一个过去的冷却
	reg.modelCooldowns["test/model"] = &modelCooldown{
		Until:  time.Now().Add(-1 * time.Minute),
		Level:  1,
		Streak: 0,
	}

	if reg.isCoolingDown("test", "model") {
		t.Error("should not be cooling down (expired)")
	}
}

func TestPreferHealthyWithCooldown(t *testing.T) {
	reg := &ModelRegistry{
		healthStats:    make(map[string]*HealthStats),
		modelCooldowns: make(map[string]*modelCooldown),
	}

	// 设置健康状态
	reg.healthStats["p1/m1"] = &HealthStats{RequestCount: 10, ErrorRate: 0.05}
	reg.healthStats["p1/m2"] = &HealthStats{RequestCount: 10, ErrorRate: 0.05}
	reg.healthStats["p1/m3"] = &HealthStats{RequestCount: 10, ErrorRate: 0.05}

	// m2 在冷却中
	reg.modelCooldowns["p1/m2"] = &modelCooldown{
		Until: time.Now().Add(1 * time.Minute),
		Level: 1,
	}

	cands := []RouteDecision{
		{Provider: "p1", Model: "m1"},
		{Provider: "p1", Model: "m2"},
		{Provider: "p1", Model: "m3"},
	}

	result := reg.preferHealthy(cands)

	// m2 应该排在最后（冷却中）
	if result[0].Model != "m1" || result[1].Model != "m3" || result[2].Model != "m2" {
		t.Errorf("expected order [m1, m3, m2], got [%s, %s, %s]",
			result[0].Model, result[1].Model, result[2].Model)
	}
}
