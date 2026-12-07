package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/eomecon/xylem-gateway/internal/core"
	"github.com/eomecon/xylem-gateway/internal/i18n"
	"github.com/eomecon/xylem-gateway/internal/modelspec"
)

// Version is injected at build time via -ldflags "-X ...internal/cli.version=..."
var version = "0.1.0"

// Version returns the injected version.
func Version() string { return version }

// langSource records where the current language came from, for `xylem lang` to display.
var langSource = ""

// InitLanguage resolves the language by priority: --lang > XYLEM_LANG > config.language > system locale.
// Returns the language code finally used.
func InitLanguage(flagLang string) string {
	if i18n.SetLang(flagLang) {
		langSource = i18n.T("lang.source_flag")
		return i18n.Lang()
	}
	if i18n.SetLang(os.Getenv("XYLEM_LANG")) {
		langSource = i18n.T("lang.source_env")
		return i18n.Lang()
	}
	if cfgLang := configLanguage(); cfgLang != "" && i18n.SetLang(cfgLang) {
		langSource = i18n.T("lang.source_config")
		return i18n.Lang()
	}
	detected := i18n.Detect()
	i18n.SetLang(detected)
	if os.Getenv("LC_ALL") != "" || os.Getenv("LC_MESSAGES") != "" || os.Getenv("LANG") != "" {
		langSource = i18n.T("lang.source_system")
	} else {
		langSource = i18n.T("lang.source_default")
	}
	return i18n.Lang()
}

// configLanguage reads the language field from the config file (missing or invalid yields "").
func configLanguage() string {
	for _, p := range configCandidates() {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cfg struct {
			Language string `json:"language"`
		}
		if json.Unmarshal(b, &cfg) == nil {
			return i18n.Normalize(cfg.Language)
		}
	}
	return ""
}

// RunLang implements `xylem lang [zh|en]`: with no args it prints the current language and source; with an arg it writes the config.
func RunLang(args []string) int {
	if len(args) == 0 {
		fmt.Println(i18n.Tf("lang.current", i18n.Lang(), langSource))
		return 0
	}
	lang := i18n.Normalize(args[0])
	if lang == "" {
		fmt.Fprintln(os.Stderr, i18n.T("lang.usage"))
		return 2
	}
	path := core.DefaultRegistryPath()
	if err := saveConfigLanguage(path, lang); err != nil {
		fmt.Fprintln(os.Stderr, i18n.Tf("lang.failed", err))
		return 1
	}
	i18n.SetLang(lang)
	fmt.Println(i18n.Tf("lang.saved", path, lang))
	return 0
}

// saveConfigLanguage changes only the language field in config and preserves the rest.
func saveConfigLanguage(path, lang string) error {
	cfg := map[string]any{}
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, &cfg); err != nil {
			return err
		}
	}
	cfg["language"] = lang
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func RunSetup(args []string) int {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	agent := fs.String("agent", "", "claude | codex | opencode | omp")
	modelName := fs.String("model", "auto", i18n.T("setup.flag_model"))
	gatewayURL := fs.String("gateway", DefaultGatewayURL(), i18n.T("setup.flag_gateway"))
	key := fs.String("key", "", i18n.T("setup.flag_key"))
	dry := fs.Bool("dry-run", false, i18n.T("setup.flag_dry"))
	yes := fs.Bool("yes", false, i18n.T("setup.flag_yes"))
	_ = fs.Parse(args)

	if strings.TrimSpace(*agent) == "" {
		if err := RunTUI(); err != nil {
			fmt.Fprintln(os.Stderr, i18n.Tf("setup.err", err))
			return 1
		}
		return 0
	}

	resolvedKey := *key
	keyFrom := "--key"
	if resolvedKey == "" {
		resolvedKey, keyFrom = ResolveAPIKey()
	}

	gw := NewGateway(*gatewayURL, resolvedKey)
	models, err := gw.Models()
	if err != nil {
		fmt.Fprintf(os.Stderr, i18n.T("setup.models_failed")+"\n", err)
		fmt.Fprintln(os.Stderr, i18n.T("setup.models_hint"))
		return 1
	}
	if _, err := modelspec.EnsureLocal(); err != nil {
		fmt.Fprintf(os.Stderr, i18n.Tf("setup.table_warn")+"\n", err)
	}
	winCtx, winOut, winSrc := WindowFor(*modelName, models)
	if winSrc == "auto-min" {
		fmt.Printf(i18n.Tf("setup.window_auto")+"\n", winCtx)
	} else if winSrc == "auto" {
		fmt.Fprintln(os.Stderr, i18n.T("setup.window_unknown"))
	}
	if *modelName != "auto" {
		found := false
		for _, m := range models {
			if m.Name == *modelName || m.Ref() == *modelName {
				found = true
				break
			}
		}
		if !found {
			fmt.Fprintf(os.Stderr, i18n.T("setup.model_warn")+"\n", *modelName)
		}
		switch winSrc {
		case "catalog":
			fmt.Printf(i18n.Tf("setup.window_catalog"), winCtx, winOut)
		case "table":
			fmt.Printf(i18n.Tf("setup.window_table"), winCtx, winOut)
		default:
			fmt.Fprintln(os.Stderr, i18n.T("setup.window_unknown"))
		}
	}

	opts := ApplyOptions{GatewayURL: *gatewayURL, APIKey: resolvedKey, Model: *modelName, MaxContext: winCtx, MaxOutput: winOut, DryRun: true}
	exit := 0
	for _, id := range strings.Split(*agent, ",") {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		a, ok := FindAgent(id)
		if !ok {
			fmt.Fprintf(os.Stderr, i18n.T("setup.unknown_agent")+"\n", id)
			exit = 2
			continue
		}
		res, err := a.Apply(opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, i18n.T("setup.apply_failed")+"\n", a.Name, err)
			exit = 1
			continue
		}
		fmt.Printf(i18n.T("setup.header"), a.Name, res.Path)
		for _, c := range res.Changes {
			fmt.Println("    " + c)
		}
		if *dry {
			fmt.Println(i18n.T("setup.preview_start"))
			fmt.Print(res.Content)
			fmt.Println(i18n.T("setup.preview_end"))
			continue
		}
		if !*yes {
			fmt.Printf(i18n.T("setup.confirm_write"), res.Path)
			var ans string
			fmt.Scanln(&ans)
			if strings.ToLower(strings.TrimSpace(ans)) != "y" {
				fmt.Println(i18n.T("setup.skipped"))
				continue
			}
		}
		opts2 := opts
		opts2.DryRun = false
		res2, err := a.Apply(opts2)
		if err != nil {
			fmt.Fprintf(os.Stderr, i18n.T("setup.write_failed")+"\n", err)
			exit = 1
			continue
		}
		for _, c := range res2.Changes {
			if !containsStr(res.Changes, c) {
				fmt.Println("    " + c)
			}
		}
		keyHint := keyFrom
		if keyHint == "" {
			keyHint = i18n.T("setup.key_no_auth")
		}
		fmt.Printf(i18n.T("setup.written"), keyHint, res.Verify)
	}
	return exit
}

func RunStatus() int {
	key, keyFrom := ResolveAPIKey()
	gw := NewGateway(DefaultGatewayURL(), key)
	fmt.Printf(i18n.T("status.gateway")+"\n", gw.BaseURL)
	if err := gw.Health(); err != nil {
		fmt.Printf(i18n.T("status.unavailable")+"\n", err)
		return 1
	}
	if keyFrom != "" {
		fmt.Printf(i18n.T("status.key_from")+"\n", keyFrom)
	} else {
		fmt.Println(i18n.T("status.key_none"))
	}
	models, err := gw.Models()
	if err != nil {
		fmt.Printf(i18n.T("status.models_failed")+"\n", err)
	} else {
		fmt.Printf(i18n.T("status.models_count")+"\n", len(models))
		for _, m := range models {
			fmt.Printf(i18n.T("status.model_row")+"\n", m.Ref(), m.Quality, m.Cost, m.MaxContext)
		}
	}
	fmt.Println()
	for _, a := range Agents() {
		ver, installed := a.Detect()
		status := i18n.T("common.not_installed")
		if installed {
			status = ver
			if status == "" {
				status = i18n.T("common.installed")
			}
		}
		curModel, curBase := a.Current()
		fmt.Printf("%-12s %s\n", a.Name, status)
		fmt.Printf(i18n.T("status.config")+"\n", a.ConfigAt())
		if curModel != "" || curBase != "" {
			fmt.Printf(i18n.T("status.model")+"\n"+i18n.T("status.base")+"\n", curModel, curBase)
		}
		if a.ID == "codex" {
			if warn := staleAppServerWarning(); warn != "" {
				fmt.Println("  " + warn)
			}
		}
	}
	return 0
}

// staleAppServerWarning checks whether the codex app-server predates the config file change:
// the old process caches the old provider list and the TUI reports "model provider is no longer configured".
func staleAppServerWarning() string {
	cfg, err := os.Stat(codexConfigPath())
	if err != nil {
		return ""
	}
	pidFile := filepath.Join(homeDir(), ".codex", "app-server-daemon", "daemon.pid")
	st, err := os.Stat(pidFile)
	if err != nil {
		return ""
	}
	if cfg.ModTime().After(st.ModTime()) {
		return i18n.T("codex.stale_appserver")
	}
	return ""
}

func RunAgents() int {
	needsInstall := false
	for _, a := range Agents() {
		st := a.Status()
		mark := i18n.T("agents.mark_missing")
		switch {
		case st.Outdated:
			mark = i18n.Tf("agents.mark_outdated", st.Latest)
			needsInstall = true
		case st.Installed:
			mark = i18n.Tf("agents.mark_installed", st.Version)
			if st.Version == "" {
				mark = i18n.T("agents.mark_installed_bare")
			}
		default:
			needsInstall = true
		}
		fmt.Printf(i18n.T("agents.row")+"\n", a.ID, a.Name, mark, a.Desc)
		fmt.Printf(i18n.T("agents.config")+"\n", a.ConfigAt())
	}
	if needsInstall {
		fmt.Println("\n" + i18n.T("agents.install_hint"))
	}
	return 0
}

func containsStr(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}
