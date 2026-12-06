package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// cliVersion 由构建时 -ldflags "-X main.cliVersion=..." 注入
var cliVersion = "0.1.0"

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		if err := runTUI(); err != nil {
			fmt.Fprintln(os.Stderr, "错误: "+err.Error())
			os.Exit(1)
		}
		return
	}
	switch args[0] {
	case "setup":
		os.Exit(runSetup(args[1:]))
	case "status":
		os.Exit(runStatus())
	case "agents", "list":
		os.Exit(runAgents())
	case "help", "-h", "--help":
		usage()
	case "version", "-v", "--version":
		fmt.Println("xylem " + cliVersion)
	default:
		fmt.Fprintf(os.Stderr, "未知命令: %s\n\n", args[0])
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Print(`xylem — Xylem Gateway 命令行

用法:
  xylem                              打开 TUI（选择 agent 与模型，写入配置）
  xylem agents                       列出支持的 agent 与检测状态
  xylem status                       查看网关状态、可用模型、各 agent 当前配置
  xylem setup --agent codex --model auto [--yes] [--dry-run]
  xylem version

参数:
  --agent     claude | codex（多个用逗号分隔）
  --model     auto 或具体模型名（如 coding-ali/qwen3.7-plus）
  --gateway   网关地址（默认 http://127.0.0.1:10178）
  --key       平台 key（默认读 XYLEM_API_KEY 或网关 config.json）
  --dry-run   只预览将写入的内容，不落盘
  --yes       跳过确认
`)
}

func runSetup(args []string) int {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	agent := fs.String("agent", "", "claude | codex")
	modelName := fs.String("model", "auto", "auto 或具体模型名")
	gatewayURL := fs.String("gateway", DefaultGatewayURL(), "网关地址")
	key := fs.String("key", "", "平台 key")
	dry := fs.Bool("dry-run", false, "只预览")
	yes := fs.Bool("yes", false, "跳过确认")
	_ = fs.Parse(args)

	if strings.TrimSpace(*agent) == "" {
		if err := runTUI(); err != nil {
			fmt.Fprintln(os.Stderr, "错误: "+err.Error())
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
		fmt.Fprintf(os.Stderr, "读取网关模型失败: %v\n", err)
		fmt.Fprintln(os.Stderr, "提示: 网关是否已启动？key 是否正确（--key 或 XYLEM_API_KEY）？")
		return 1
	}
	maxCtx := gw.MaxContext(models)
	if *modelName != "auto" {
		found := false
		for _, m := range models {
			if m.Name == *modelName || m.Ref() == *modelName {
				found = true
				break
			}
		}
		if !found {
			fmt.Fprintf(os.Stderr, "警告: 模型 %q 不在网关可用模型里（仍会写入，网关会按智能选型处理）\n", *modelName)
		}
	}

	opts := ApplyOptions{GatewayURL: *gatewayURL, APIKey: resolvedKey, Model: *modelName, MaxContext: maxCtx, DryRun: true}
	exit := 0
	for _, id := range strings.Split(*agent, ",") {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		a, ok := FindAgent(id)
		if !ok {
			fmt.Fprintf(os.Stderr, "未知 agent: %s（支持 claude / codex）\n", id)
			exit = 2
			continue
		}
		res, err := a.Apply(opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[%s] 生成配置失败: %v\n", a.Name, err)
			exit = 1
			continue
		}
		fmt.Printf("==> %s\n    配置文件: %s\n", a.Name, res.Path)
		for _, c := range res.Changes {
			fmt.Println("    " + c)
		}
		if *dry {
			fmt.Println("--- 预览开始 ---")
			fmt.Print(res.Content)
			fmt.Println("--- 预览结束 ---")
			continue
		}
		if !*yes {
			fmt.Printf("    写入 %s？[y/N]: ", res.Path)
			var ans string
			fmt.Scanln(&ans)
			if strings.ToLower(strings.TrimSpace(ans)) != "y" {
				fmt.Println("    已跳过")
				continue
			}
		}
		opts2 := opts
		opts2.DryRun = false
		res2, err := a.Apply(opts2)
		if err != nil {
			fmt.Fprintf(os.Stderr, "    写入失败: %v\n", err)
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
			keyHint = "未配置（网关未开启鉴权）"
		}
		fmt.Printf("    已写入。凭据来源: %s\n    验证: %s\n", keyHint, res.Verify)
	}
	return exit
}

func runStatus() int {
	key, keyFrom := ResolveAPIKey()
	gw := NewGateway(DefaultGatewayURL(), key)
	fmt.Printf("网关: %s\n", gw.BaseURL)
	if err := gw.Health(); err != nil {
		fmt.Printf("  状态: 不可用（%v）\n", err)
		return 1
	}
	if keyFrom != "" {
		fmt.Printf("  平台 key: 来自 %s\n", keyFrom)
	} else {
		fmt.Printf("  平台 key: 未配置\n")
	}
	models, err := gw.Models()
	if err != nil {
		fmt.Printf("  模型: 读取失败（%v）\n", err)
	} else {
		fmt.Printf("  可用模型: %d\n", len(models))
		for _, m := range models {
			fmt.Printf("    · %-34s quality %.2f cost %.4f ctx %d\n", m.Ref(), m.Quality, m.Cost, m.MaxContext)
		}
	}
	fmt.Println()
	for _, a := range Agents() {
		ver, installed := a.Detect()
		status := "未安装"
		if installed {
			status = ver
			if status == "" {
				status = "已安装"
			}
		}
		curModel, curBase := a.Current()
		fmt.Printf("%-12s %s\n", a.Name, status)
		fmt.Printf("  config: %s\n", a.ConfigAt())
		if curModel != "" || curBase != "" {
			fmt.Printf("  model : %s\n  base  : %s\n", curModel, curBase)
		}
		if a.ID == "codex" {
			if warn := staleAppServerWarning(); warn != "" {
				fmt.Println("  " + warn)
			}
		}
	}
	return 0
}

// staleAppServerWarning 检测 codex 常驻 app-server 是否早于配置文件修改：
// 旧进程会缓存旧 provider 列表，TUI 报 "model provider is no longer configured"。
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
		return "⚠ app-server 可能持有旧配置（早于 config.toml 修改）；如 TUI 报 provider 未配置，执行: pkill -f 'codex app-server'"
	}
	return ""
}

func runAgents() int {
	for _, a := range Agents() {
		ver, installed := a.Detect()
		mark := "✗ 未安装"
		if installed {
			mark = "✓ " + ver
			if strings.TrimSpace(ver) == "" {
				mark = "✓ 已安装"
			}
		}
		fmt.Printf("%-6s %-12s %-22s %s\n", a.ID, a.Name, mark, a.Desc)
		fmt.Printf("       config: %s\n", a.ConfigAt())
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
