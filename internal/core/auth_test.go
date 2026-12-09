package core

import (
	"errors"
	"testing"
	"time"
)

func newTestAuth() (*AuthManager, *time.Time) {
	now := time.Now()
	clock := now
	a := NewAuthManager()
	a.now = func() time.Time { return clock }
	return a, &clock
}

func TestDeviceFlowHappyPath(t *testing.T) {
	a, _ := newTestAuth()

	code, userCode, expiresIn, interval, err := a.StartDevice("laptop")
	if err != nil {
		t.Fatal(err)
	}
	if code == "" || userCode == "" {
		t.Fatal("device code and user code must both be minted")
	}
	if expiresIn <= 0 || interval <= 0 {
		t.Fatalf("bad response: expiresIn=%d interval=%d", expiresIn, interval)
	}

	// 未授权：pending
	if tok, state, err := a.Poll(code); err != nil || state != "pending" || tok != "" {
		t.Fatalf("want pending, got token=%q state=%q err=%v", tok, state, err)
	}

	if err := a.Approve(userCode); err != nil {
		t.Fatal(err)
	}

	token, state, err := a.Poll(code)
	if err != nil || state != "approved" || token == "" {
		t.Fatalf("want approved token, got token=%q state=%q err=%v", token, state, err)
	}
	if !a.Validate(token) {
		t.Fatal("issued token must validate")
	}

	// 一次性交付：同样的 device_code 不能再换一次 token
	if _, _, err := a.Poll(code); !errors.Is(err, ErrDeviceNotFound) {
		t.Fatalf("replayed poll must fail with not-found, got %v", err)
	}
}

func TestDeviceCodeExpires(t *testing.T) {
	a, clock := newTestAuth()
	_, userCode, _, _, err := a.StartDevice("laptop")
	if err != nil {
		t.Fatal(err)
	}
	*clock = clock.Add(deviceCodeTTL + time.Minute)
	if err := a.Approve(userCode); !errors.Is(err, ErrDeviceExpired) {
		t.Fatalf("approving an expired code must fail, got %v", err)
	}
}

func TestApproveUnknownUserCode(t *testing.T) {
	a, _ := newTestAuth()
	if err := a.Approve("ZZZZ-ZZZZ"); !errors.Is(err, ErrUnknownUserCode) {
		t.Fatalf("want unknown user code, got %v", err)
	}
}

func TestTokenRevoke(t *testing.T) {
	a, _ := newTestAuth()
	code, userCode, _, _, err := a.StartDevice("laptop")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Approve(userCode); err != nil {
		t.Fatal(err)
	}
	token, _, err := a.Poll(code)
	if err != nil {
		t.Fatal(err)
	}
	list := a.List()
	if len(list) != 1 {
		t.Fatalf("want 1 issued token, got %d", len(list))
	}
	if !a.Revoke(list[0].ID) {
		t.Fatal("revoke should find the token")
	}
	if a.Validate(token) {
		t.Fatal("revoked token must stop validating")
	}
	// 幂等：再撤一次返回 false 而不是 panic
	if a.Revoke(list[0].ID) {
		t.Fatal("second revoke should report not found")
	}
}

func TestTokenExpires(t *testing.T) {
	a, clock := newTestAuth()
	code, userCode, _, _, _ := a.StartDevice("laptop")
	if err := a.Approve(userCode); err != nil {
		t.Fatal(err)
	}
	token, _, err := a.Poll(code)
	if err != nil {
		t.Fatal(err)
	}
	*clock = clock.Add(tokenTTL + time.Hour)
	if a.Validate(token) {
		t.Fatal("expired token must be rejected")
	}
	if len(a.List()) != 0 {
		t.Fatal("expired tokens must not be listed")
	}
}

func TestAttachPersistenceLoadsAndSaves(t *testing.T) {
	a, _ := newTestAuth()
	var saved []AuthToken

	// 预置一条历史 token（hash 可直接用 hashToken 计算）
	existing := AuthToken{
		ID:        "old",
		Hash:      hashToken("old-raw"),
		Label:     "desktop",
		CreatedAt: time.Now(),
		ExpiresAt: time.Now().Add(time.Hour),
	}
	err := a.AttachPersistence(
		func() ([]AuthToken, error) { return []AuthToken{existing}, nil },
		func(t AuthToken) error { saved = append(saved, t); return nil },
		func(string) error { return nil },
	)
	if err != nil {
		t.Fatal(err)
	}
	if !a.Validate("old-raw") {
		t.Fatal("token from the store must validate after attach")
	}

	code, userCode, _, _, _ := a.StartDevice("new")
	if err := a.Approve(userCode); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Poll(code); err != nil {
		t.Fatal(err)
	}
	if len(saved) != 1 {
		t.Fatalf("approved token must be persisted once, saved %d", len(saved))
	}
}

func TestUserCodeShape(t *testing.T) {
	a, _ := newTestAuth()
	_, userCode, _, _, err := a.StartDevice("x")
	if err != nil {
		t.Fatal(err)
	}
	if len(userCode) != 9 || userCode[4] != '-' {
		t.Fatalf("user code shape must be XXXX-XXXX, got %q", userCode)
	}
	for _, r := range userCode {
		if r == '-' {
			continue
		}
		if !containsRune(userCodeAlphabet, r) {
			t.Fatalf("user code has an alphabet violation: %q", userCode)
		}
	}
}

func containsRune(set string, r rune) bool {
	for _, c := range set {
		if c == r {
			return true
		}
	}
	return false
}
