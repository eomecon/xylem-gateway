package core

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// fakeConfigStore is a ConfigStore double: it records what was saved and can
// be told to fail, which is how the "database down must not break saves" rule
// is exercised without a live database.
type fakeConfigStore struct {
	raw     []byte
	found   bool
	loadErr error
	saveErr error
	saved   [][]byte
}

func (f *fakeConfigStore) LoadConfig(ctx context.Context) ([]byte, bool, error) {
	return f.raw, f.found, f.loadErr
}

func (f *fakeConfigStore) SaveConfig(ctx context.Context, raw []byte) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	f.saved = append(f.saved, raw)
	f.raw = raw
	f.found = true
	return nil
}

func newRemoteTestRegistry(t *testing.T, body string) *ModelRegistry {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	reg, err := LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func TestAttachRemoteSeedsLocalWhenRemoteEmpty(t *testing.T) {
	reg := newRemoteTestRegistry(t, `{"language":"zh","providers":[]}`)
	cs := &fakeConfigStore{}

	adopted, err := reg.AttachRemoteConfig(context.Background(), cs)
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	if adopted {
		t.Fatal("empty remote should not be adopted")
	}
	if len(cs.saved) != 1 {
		t.Fatalf("local config should be seeded once, saved %d", len(cs.saved))
	}
	var cf configFile
	if err := json.Unmarshal(cs.saved[0], &cf); err != nil {
		t.Fatalf("seeded payload not valid config json: %v", err)
	}
	if cf.Language != "zh" {
		t.Fatalf("seeded config lost language: %+v", cf)
	}
}

func TestAttachRemoteAdoptsExistingRemote(t *testing.T) {
	// 本地文件是旧的，DB 里是新的 → DB 赢，并镜像回文件
	reg := newRemoteTestRegistry(t, `{"language":"zh","providers":[]}`)
	cs := &fakeConfigStore{
		found: true,
		raw:   []byte(`{"language":"en","providers":[]}`),
	}

	adopted, err := reg.AttachRemoteConfig(context.Background(), cs)
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	if !adopted {
		t.Fatal("existing remote config should be adopted")
	}
	if reg.Language != "en" {
		t.Fatalf("registry not refreshed from remote: %q", reg.Language)
	}
	mirrored, err := os.ReadFile(reg.configPath)
	if err != nil {
		t.Fatal(err)
	}
	var cf configFile
	if err := json.Unmarshal(mirrored, &cf); err != nil {
		t.Fatal(err)
	}
	if cf.Language != "en" {
		t.Fatalf("file not mirrored from remote: %+v", cf)
	}
}

func TestAttachRemoteKeepsLocalWhenLoadFails(t *testing.T) {
	reg := newRemoteTestRegistry(t, `{"language":"zh","providers":[]}`)
	cs := &fakeConfigStore{loadErr: errors.New("connection refused")}

	if _, err := reg.AttachRemoteConfig(context.Background(), cs); err == nil {
		t.Fatal("load failure should surface as an error for the caller to warn on")
	}
	if reg.remoteConfig() != nil {
		t.Fatal("failed attach must leave the registry file-only")
	}
	if reg.Language != "zh" {
		t.Fatal("local config must survive a failed attach")
	}
}

func TestAttachRemoteRejectsCorruptRemote(t *testing.T) {
	reg := newRemoteTestRegistry(t, `{"language":"zh","providers":[]}`)
	cs := &fakeConfigStore{found: true, raw: []byte("not json")}

	if _, err := reg.AttachRemoteConfig(context.Background(), cs); err == nil {
		t.Fatal("corrupt remote config should error")
	}
	if reg.remoteConfig() != nil {
		t.Fatal("corrupt remote must leave the registry file-only")
	}
	if reg.Language != "zh" {
		t.Fatal("corrupt remote must not clobber the local config")
	}
}

func TestSaveMirrorsToRemote(t *testing.T) {
	reg := newRemoteTestRegistry(t, `{"providers":[]}`)
	cs := &fakeConfigStore{}
	if _, err := reg.AttachRemoteConfig(context.Background(), cs); err != nil {
		t.Fatal(err)
	}
	cs.saved = nil // drop the seed
	InitRegistry(reg)

	if err := AddProvider(ProviderConfig{Name: "p1", BaseURL: "https://x"}); err != nil {
		t.Fatalf("add provider: %v", err)
	}
	if len(cs.saved) == 0 {
		t.Fatal("save did not reach the remote store")
	}
	var cf configFile
	if err := json.Unmarshal(cs.saved[len(cs.saved)-1], &cf); err != nil {
		t.Fatalf("mirrored payload not valid config json: %v", err)
	}
	if len(cf.Providers) != 1 || cf.Providers[0].Name != "p1" {
		t.Fatalf("mirrored payload missing the new provider: %+v", cf.Providers)
	}
}

func TestSaveSurvivesRemoteFailure(t *testing.T) {
	// DB 写失败：文件已落盘，操作必须成功（不能因为 DB 挂了就丢一次保存）
	reg := newRemoteTestRegistry(t, `{"providers":[]}`)
	cs := &fakeConfigStore{}
	if _, err := reg.AttachRemoteConfig(context.Background(), cs); err != nil {
		t.Fatal(err)
	}
	cs.saveErr = errors.New("database down")
	InitRegistry(reg)

	if err := AddProvider(ProviderConfig{Name: "p2", BaseURL: "https://y"}); err != nil {
		t.Fatalf("save must succeed when only the remote write fails: %v", err)
	}
	if _, ok := reg.Providers["p2"]; !ok {
		t.Fatal("provider not saved to the file")
	}
}
