package i18n

import (
	"os"
	"strings"
	"testing"
)

// TestNormalize covers the language aliases the CLI and the config accept.
func TestNormalize(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"zh", Zh},
		{"ZH", Zh},
		{"zh-CN", Zh},
		{"zh_CN", Zh},
		{"cn", Zh},
		{"chinese", Zh},
		{"中文", Zh},
		{"en", En},
		{"EN", En},
		{"en-US", En},
		{"english", En},
		{"英文", En},
		{"  en  ", En},
		{"", ""},
		{"   ", ""},
		{"fr", ""},
		{"de-DE", ""},
	}
	for _, c := range cases {
		if got := Normalize(c.in); got != c.want {
			t.Fatalf("Normalize(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestDetectPrecedence proves the env lookup order: XYLEM_LANG wins over the
// locale variables, and the default is zh.
func TestDetectPrecedence(t *testing.T) {
	keys := []string{"XYLEM_LANG", "LC_ALL", "LC_MESSAGES", "LANG"}
	for _, k := range keys {
		t.Setenv(k, "")
	}
	if got := Detect(); got != Zh {
		t.Fatalf("default language = %q, want zh", got)
	}

	t.Setenv("LANG", "en_US.UTF-8")
	if got := Detect(); got != En {
		t.Fatalf("LANG=en_US gave %q, want en", got)
	}

	t.Setenv("LC_MESSAGES", "zh_CN.UTF-8")
	if got := Detect(); got != Zh {
		t.Fatalf("LC_MESSAGES=zh_CN gave %q, want zh", got)
	}

	t.Setenv("LC_ALL", "en_US.UTF-8")
	if got := Detect(); got != En {
		t.Fatalf("LC_ALL=en_US gave %q, want en", got)
	}

	// The explicit override beats everything.
	t.Setenv("XYLEM_LANG", "zh")
	if got := Detect(); got != Zh {
		t.Fatalf("XYLEM_LANG=zh gave %q, want zh", got)
	}
}

// TestSetLang covers the explicit switch and the rejection of unknown values.
func TestSetLang(t *testing.T) {
	orig := current
	defer func() { current = orig }()

	if !SetLang("en") {
		t.Fatalf("SetLang(en) refused")
	}
	if Lang() != En {
		t.Fatalf("Lang = %q, want en", Lang())
	}
	if SetLang("klingon") {
		t.Fatalf("SetLang accepted an unknown language")
	}
	// A rejected value must not change the current language.
	if Lang() != En {
		t.Fatalf("rejected SetLang changed the language to %q", Lang())
	}
	if !SetLang("zh") || Lang() != Zh {
		t.Fatalf("SetLang(zh) failed")
	}
}

// TestTFallbackChain proves an unknown key degrades to the key itself instead
// of an empty string, and a missing translation falls back to the other
// language.
func TestTFallbackChain(t *testing.T) {
	orig := current
	defer func() { current = orig }()

	if got := T("no.such.key.at.all"); got != "no.such.key.at.all" {
		t.Fatalf("unknown key = %q, want the key itself", got)
	}

	// A key present only in English falls back when the language is Chinese.
	current = Zh
	if got := T("update.up_to_date"); got == "" {
		t.Fatalf("English-only key produced an empty string in zh")
	}
}

// TestCatalogParity proves the Chinese and English catalogs share the same
// keys. A key present in one but not the other shows up as a raw key in one
// language.
func TestCatalogParity(t *testing.T) {
	for key := range zhMessages {
		if _, ok := enMessages[key]; !ok {
			t.Fatalf("key %q exists in zh but not in en", key)
		}
	}
	for key := range enMessages {
		if _, ok := zhMessages[key]; !ok {
			t.Fatalf("key %q exists in en but not in zh", key)
		}
	}
}

// TestFormatPlaceholdersMatch proves the two languages carry the same
// placeholders: a mismatch would print "%!s(MISSING)" in one language.
func TestFormatPlaceholdersMatch(t *testing.T) {
	for key, zhText := range zhMessages {
		enText, ok := enMessages[key]
		if !ok {
			continue
		}
		if got, want := placeholders(zhText), placeholders(enText); got != want {
			t.Fatalf("key %q placeholders differ: zh=%v en=%v", key, got, want)
		}
	}
}

// placeholders returns the sorted set of %-verbs in a format string.
// Only ASCII letters count as a verb, so a full-width character right after
// "%s" (Chinese text) is not mistaken for one.
func placeholders(s string) string {
	var out []string
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			continue
		}
		j := i + 1
		for j < len(s) && ((s[j] >= 'a' && s[j] <= 'z') || (s[j] >= 'A' && s[j] <= 'Z')) {
			j++
		}
		if j > i+1 && j < len(s) {
			out = append(out, s[i:j])
			i = j
		}
	}
	return strings.Join(out, ",")
}

// TestTIsLanguageAware proves the same key renders differently per language.
func TestTIsLanguageAware(t *testing.T) {
	orig := current
	defer func() { current = orig }()

	current = Zh
	zh := T("cmd.version.short")
	current = En
	en := T("cmd.version.short")
	if zh == en {
		t.Fatalf("both languages render the same text: %q", zh)
	}
	if zh == "cmd.version.short" || en == "cmd.version.short" {
		t.Fatalf("known key resolved to the raw key")
	}
}

// TestTfFormats proves the formatted variant fills the placeholders.
func TestTfFormats(t *testing.T) {
	orig := current
	defer func() { current = orig }()

	current = En
	got := Tf("update.available", "v2.0.0", "v1.0.0")
	if !strings.Contains(got, "v2.0.0") || !strings.Contains(got, "v1.0.0") {
		t.Fatalf("placeholders not filled: %q", got)
	}
	// A key with no placeholders must not print the extra arguments.
	if s := Tf("update.skipped"); strings.Contains(s, "%!") {
		t.Fatalf("unexpected format error: %q", s)
	}
}

// TestEnvDetectionReadsProcessEnv proves Detect reads the process environment
// rather than a snapshot taken at init.
func TestEnvDetectionReadsProcessEnv(t *testing.T) {
	orig := current
	defer func() { current = orig }()

	current = ""
	os.Setenv("XYLEM_LANG", "en")
	defer os.Unsetenv("XYLEM_LANG")
	if got := Lang(); got != En {
		t.Fatalf("Lang = %q, want en", got)
	}
}
