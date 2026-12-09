package core

import (
	"os"
	"path/filepath"
	"testing"
)

// storage 段要能加载、读回，并在保存时原样写回 —— provider 的编辑保存整份
// configFile，丢段就意味着 provider 一变，SurrealDB 配置被静默抹掉。
func TestStorageSectionLoadsAndRoundTrips(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	raw := `{
  "providers": [],
  "routing": {},
  "storage": {
    "surrealdb": {
      "enable": true,
      "endpoint": "ws://127.0.0.1:20202",
      "namespace": "xylem",
      "database": "gateway",
      "retention_days": 7,
      "batch_size": 50
    }
  }
}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	reg, err := LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}

	s := reg.StorageConfig()
	if !s.SurrealDB.Enable {
		t.Fatal("storage.surrealdb.enable not loaded")
	}
	if s.SurrealDB.Endpoint != "ws://127.0.0.1:20202" ||
		s.SurrealDB.Namespace != "xylem" ||
		s.SurrealDB.Database != "gateway" ||
		s.SurrealDB.RetentionDays != 7 ||
		s.SurrealDB.BatchSize != 50 {
		t.Fatalf("storage section not loaded correctly: %+v", s.SurrealDB)
	}

	// 保存路径：configToFile 必须带回 storage 段
	cf := configToFile(reg)
	if !cf.Storage.SurrealDB.Enable || cf.Storage.SurrealDB.Endpoint == "" ||
		cf.Storage.SurrealDB.RetentionDays != 7 {
		t.Fatalf("storage section dropped on save: %+v", cf.Storage.SurrealDB)
	}

	// 写回再读：完整往返
	if err := reg.fileSave(cf); err != nil {
		t.Fatal(err)
	}
	reg2, err := LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	s2 := reg2.StorageConfig()
	if !s2.SurrealDB.Enable || s2.SurrealDB.RetentionDays != 7 || s2.SurrealDB.BatchSize != 50 {
		t.Fatalf("storage section lost after save: %+v", s2.SurrealDB)
	}
}

// 没有 storage 段的旧配置文件必须照样工作，且 Enable 为 false。
func TestStorageSectionAbsentDefaultsOff(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"providers":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	reg, err := LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	s := reg.StorageConfig()
	if s.SurrealDB.Enable {
		t.Fatal("missing storage section must default to enable=false")
	}
}
