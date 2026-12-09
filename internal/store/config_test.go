package store

import (
	"testing"
)

func TestNormalizeFillsDefaults(t *testing.T) {
	c := Config{}.Normalize()
	d := DefaultConfig()
	if c.Endpoint != d.Endpoint || c.Namespace != d.Namespace || c.Database != d.Database {
		t.Fatalf("endpoint/ns/db not defaulted: %+v", c)
	}
	if c.BatchSize != d.BatchSize || c.FlushIntervalMs != d.FlushIntervalMs ||
		c.RetentionDays != d.RetentionDays || c.SweepIntervalMs != d.SweepIntervalMs {
		t.Fatalf("numeric fields not defaulted: %+v", c)
	}
}

func TestNormalizeKeepsExplicitValues(t *testing.T) {
	c := Config{
		Enable:          true,
		Endpoint:        "ws://db.internal:9000",
		Namespace:       "custom",
		Database:        "custom",
		BatchSize:       50,
		FlushIntervalMs: 500,
		RetentionDays:   7,
		SweepIntervalMs: 60000,
	}.Normalize()
	if c.Endpoint != "ws://db.internal:9000" || c.Namespace != "custom" || c.Database != "custom" {
		t.Fatalf("explicit values overwritten: %+v", c)
	}
	if c.BatchSize != 50 || c.FlushIntervalMs != 500 || c.RetentionDays != 7 || c.SweepIntervalMs != 60000 {
		t.Fatalf("explicit numeric values overwritten: %+v", c)
	}
}

func TestApplyEnvOverridesEndpoint(t *testing.T) {
	t.Setenv("XYLEM_SURREAL_ENDPOINT", "ws://surrealdb:20202")
	c := Config{Endpoint: "ws://127.0.0.1:20202"}.ApplyEnv()
	if c.Endpoint != "ws://surrealdb:20202" {
		t.Fatalf("env override not applied: %s", c.Endpoint)
	}
}

func TestCredentialsComeOnlyFromEnv(t *testing.T) {
	// 配置文件里永远没有 username/password 字段——敏感值只从环境变量读。
	for _, k := range []string{"XYLEM_SURREAL_USER", "XYLEM_SURREAL_PASS"} {
		t.Setenv(k, "")
	}
	creds := resolveCredentials()
	if !creds.anonymous {
		t.Fatal("empty env should resolve to anonymous")
	}
	t.Setenv("XYLEM_SURREAL_USER", "root")
	t.Setenv("XYLEM_SURREAL_PASS", "secret")
	creds = resolveCredentials()
	if creds.anonymous || creds.user != "root" || creds.pass != "secret" {
		t.Fatalf("env credentials not picked up: %+v", creds)
	}
}

func TestIsLoopback(t *testing.T) {
	cases := map[string]bool{
		"ws://127.0.0.1:20202":        true,
		"ws://localhost:20202":        true,
		"wss://localhost/":            true,
		"ws://surrealdb:20202":        true, // compose 服务名
		"ws://db.internal:9000":       false,
		"ws://10.0.0.2:20202":         false,
		"ws://example.com:20202/path": false,
	}
	for endpoint, want := range cases {
		if got := isLoopback(endpoint); got != want {
			t.Errorf("isLoopback(%q) = %v, want %v", endpoint, got, want)
		}
	}
}

func TestParseLogTime(t *testing.T) {
	tm, err := parseLogTime("2026-12-09 10:30:45")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if tm.Year() != 2026 || tm.Month() != 12 || tm.Day() != 9 ||
		tm.Hour() != 10 || tm.Minute() != 30 || tm.Second() != 45 {
		t.Fatalf("wrong time: %v", tm)
	}
	if _, err := parseLogTime("not a time"); err == nil {
		t.Fatal("bad row should error, got nil")
	}
}
