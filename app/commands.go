package main

import (
	"fmt"
	"os"
	"time"

	"github.com/eomecon/xylem-gateway/internal/cli"
	"github.com/eomecon/xylem-gateway/internal/core"
	"github.com/eomecon/xylem-gateway/internal/i18n"
	"github.com/eomecon/xylem-gateway/internal/modelspec"

	"github.com/spf13/cobra"
)

// newRootCmd assembles the xylem subcommand tree.
// One binary plays both roles: gateway and agent setup CLI:
//
//	xylem            print help
//	xylem serve      start the gateway
//	xylem tui        open the TUI (choose agent and model)
//	xylem status     show gateway and agent status
//	xylem setup      write agent config non-interactively
//	xylem lang       view / set language
func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:          "xylem",
		Short:        i18n.T("cmd.short"),
		Long:         i18n.T("cmd.long"),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}
	root.PersistentPreRun = func(cmd *cobra.Command, args []string) {
		lang, _ := cmd.Flags().GetString("lang")
		cli.InitLanguage(lang)
		// Language may already have been used for Short/Long before parsing; reset it to the final language here
		root.Short = i18n.T("cmd.short")
		root.Long = i18n.T("cmd.long")
		refreshCommands(root)
	}
	root.PersistentFlags().String("lang", "", i18n.T("cmd.flag_lang"))

	var addr string
	serve := &cobra.Command{
		Use:   "serve",
		Short: i18n.T("cmd.serve.short"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if core.MigrateLegacyConfig() != "" {
				fmt.Println(i18n.Tf("log.migrated", core.DefaultRegistryPath()))
			}
			// The console adds models by name only, so the table has to exist
			// before the first POST; a failure is a warning, never a hard stop.
			if modelspec.NeedsSync() {
				if _, err := modelspec.EnsureLocal(); err != nil {
					fmt.Fprintln(os.Stderr, i18n.Tf("setup.table_warn", err))
				}
			}
			return serveApp(addr)
		},
	}
	serve.Flags().StringVar(&addr, "addr", ":10178", i18n.T("cmd.serve.addr"))
	root.AddCommand(serve)

	tuiCmd := &cobra.Command{
		Use:   "tui",
		Short: i18n.T("cmd.tui.short"),
		RunE: func(cmd *cobra.Command, args []string) error {
			gw, _ := cmd.Flags().GetString("gateway")
			return cli.RunTUI(gw)
		},
	}
	tuiCmd.Flags().String("gateway", cli.DefaultGatewayURL(), i18n.T("setup.flag_gateway"))
	root.AddCommand(tuiCmd)

	loginCmd := &cobra.Command{
		Use:                "login",
		Short:              "设备码登录网关，token 存入 ~/.xylem/credentials.json",
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if code := cli.RunLogin(args); code != 0 {
				os.Exit(code)
			}
			return nil
		},
	}
	root.AddCommand(loginCmd)

	// `agent` (singular) is the superagent itself: it holds a gateway token and
	// nothing else. `agents` (plural, above) manages third-party coding agents
	// and is a different thing.
	agentCmd := &cobra.Command{
		Use:   "agent",
		Short: i18n.T("cmd.agent.short"),
	}
	{
		var model string
		var force, noBrowser bool
		var timeout time.Duration
		agentInit := &cobra.Command{
			Use:   "init",
			Short: i18n.T("cmd.agent.init.short"),
			Long:  i18n.T("cmd.agent.init.long"),
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				gw, _ := cmd.Flags().GetString("gateway")
				if code := cli.RunAgentInit(cli.AgentInitOptions{
					Gateway:   gw,
					Model:     model,
					Force:     force,
					Timeout:   timeout,
					NoBrowser: noBrowser,
				}); code != 0 {
					os.Exit(code)
				}
				return nil
			},
		}
		agentInit.Flags().String("gateway", cli.DefaultGatewayURL(), i18n.T("agent.init.flag_gateway"))
		agentInit.Flags().StringVar(&model, "model", "", i18n.T("agent.init.flag_model"))
		agentInit.Flags().BoolVar(&force, "force", false, i18n.T("agent.init.flag_force"))
		agentInit.Flags().DurationVar(&timeout, "timeout", cli.DefaultAgentInitTimeout, i18n.T("agent.init.flag_timeout"))
		agentInit.Flags().BoolVar(&noBrowser, "no-browser", false, i18n.T("agent.init.flag_no_browser"))
		agentCmd.AddCommand(agentInit)
	}
	root.AddCommand(agentCmd)

	setup := &cobra.Command{
		Use:                "setup",
		Short:              i18n.T("cmd.setup.short"),
		DisableFlagParsing: true, // args are parsed centrally by cli.RunSetup
		RunE: func(cmd *cobra.Command, args []string) error {
			if code := cli.RunSetup(args); code != 0 {
				os.Exit(code)
			}
			return nil
		},
	}
	root.AddCommand(setup)

	root.AddCommand(&cobra.Command{
		Use:   "status",
		Short: i18n.T("cmd.status.short"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if code := cli.RunStatus(); code != 0 {
				os.Exit(code)
			}
			return nil
		},
	})

	{
		var installID string
		var dryRun bool
		agentsCmd := &cobra.Command{
			Use:     "agents",
			Aliases: []string{"list"},
			Short:   i18n.T("cmd.agents.short"),
			RunE: func(cmd *cobra.Command, args []string) error {
				if installID != "" {
					os.Exit(cli.RunAgentInstall(installID, dryRun))
				}
				if code := cli.RunAgents(); code != 0 {
					os.Exit(code)
				}
				return nil
			},
		}
		agentsCmd.Flags().StringVar(&installID, "install", "", "agent id to install or update")
		agentsCmd.Flags().BoolVar(&dryRun, "dry-run", false, "print the install command without running it")
		root.AddCommand(agentsCmd)

		var syncFrom string
		modelsCmd := &cobra.Command{
			Use:   "models [list|sync]",
			Short: i18n.T("cmd.models.short"),
			RunE: func(cmd *cobra.Command, args []string) error {
				if syncFrom != "" {
					args = append([]string{"sync", "--from", syncFrom}, args...)
				}
				os.Exit(cli.RunModels(args))
				return nil
			},
		}
		modelsCmd.Flags().StringVar(&syncFrom, "from", "", "URL or path to sync the model table from")
		root.AddCommand(modelsCmd)
	}

	root.AddCommand(&cobra.Command{
		Use:   "lang [zh|en]",
		Short: i18n.T("cmd.lang.short"),
		Long:  i18n.T("cmd.lang.use"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if code := cli.RunLang(args); code != 0 {
				os.Exit(code)
			}
			return nil
		},
	})

	root.AddCommand(&cobra.Command{
		Use:                "version",
		Short:              i18n.T("cmd.version.short"),
		DisableFlagParsing: true, // --check / --no-check are parsed by RunVersion
		Run: func(cmd *cobra.Command, args []string) {
			cli.RunVersion(args)
		},
	})

	root.AddCommand(&cobra.Command{
		Use:   "upgrade",
		Short: i18n.T("cmd.upgrade.short"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if code := cli.RunUpgrade(); code != 0 {
				os.Exit(code)
			}
			return nil
		},
	})

	root.AddCommand(&cobra.Command{
		Use:   "toolkit [list|sync|import|show|convert]",
		Short: "Manage AI agent toolkit skills",
		// toolkit parses its own arguments: `convert <dir> --write --prune` would
		// otherwise be rejected as an unknown flag by cobra before it ever
		// reaches RunToolkit.
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if code := cli.RunToolkit(args); code != 0 {
				os.Exit(code)
			}
			return nil
		},
	})

	return root
}

func main() {
	// Args may include --lang; parse it early so help / error messages also use the selected language
	preparseLang(os.Args)
	if err := newRootCmd().Execute(); err != nil {
		os.Exit(1)
	}
}

// preparseLang scans --lang before cobra parses, so Short/Long and flag help use the right language.
func preparseLang(argv []string) {
	for i := 0; i < len(argv); i++ {
		if argv[i] == "--lang" && i+1 < len(argv) {
			if cli.InitLanguage(argv[i+1]) != "" {
				return
			}
		}
		if len(argv[i]) > 7 && argv[i][:7] == "--lang=" {
			if cli.InitLanguage(argv[i][7:]) != "" {
				return
			}
		}
	}
}

// refreshCommands refreshes subcommand descriptions for the current language.
func refreshCommands(root *cobra.Command) {
	keys := map[string]string{
		"serve":   "cmd.serve.short",
		"tui":     "cmd.tui.short",
		"setup":   "cmd.setup.short",
		"status":  "cmd.status.short",
		"agents":  "cmd.agents.short",
		"agent":   "cmd.agent.short",
		"models":  "cmd.models.short",
		"lang":    "cmd.lang.short",
		"version": "cmd.version.short",
		"upgrade": "cmd.upgrade.short",
		"toolkit": "Manage AI agent toolkit skills",
	}
	for _, c := range root.Commands() {
		if k, ok := keys[c.Name()]; ok {
			c.Short = i18n.T(k)
		}
	}
	root.PersistentFlags().Lookup("lang").Usage = i18n.T("cmd.flag_lang")
	for _, c := range root.Commands() {
		if c.Name() == "serve" {
			if f := c.Flags().Lookup("addr"); f != nil {
				f.Usage = i18n.T("cmd.serve.addr")
			}
		}
	}
}
