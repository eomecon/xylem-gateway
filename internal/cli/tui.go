package cli

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/eomecon/xylem-gateway/internal/i18n"
)

var (
	stTitle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#a78bfa"))
	stDim   = lipgloss.NewStyle().Foreground(lipgloss.Color("#6b7280"))
	stText  = lipgloss.NewStyle().Foreground(lipgloss.Color("#e5e7eb"))
	stSel   = lipgloss.NewStyle().Foreground(lipgloss.Color("#a78bfa")).Bold(true)
	stOK    = lipgloss.NewStyle().Foreground(lipgloss.Color("#4ade80"))
	stBad   = lipgloss.NewStyle().Foreground(lipgloss.Color("#f87171"))
	stWarn  = lipgloss.NewStyle().Foreground(lipgloss.Color("#fbbf24"))
	stBox   = lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("#2a2a33")).
		Padding(0, 2)
)

type stage int

const (
	stLoading stage = iota
	stNeedKey
	stGateway
	stAgent
	stModel
	stConfirm
	stApplying
	stInstalling
	stDone
	stFailed
)

type loadedMsg struct {
	models   []ModelInfo
	statuses []AgentStatus
	err      error
}

type installDoneMsg struct {
	index int
	err   error
}

// installHintMsg carries a "no CLI installer here" message (opencode on Windows).
type installHintMsg struct {
	hint string
}

type appliedMsg struct {
	res *ApplyResult
	err error
}

type tui struct {
	gw      *Gateway
	key     string
	keyFrom string
	keyBuf  string
	gwBuf   string

	agents   []Agent
	statuses []AgentStatus
	models   []ModelInfo

	installName string
	installErr  error
	installHint string

	aIdx int
	mIdx int

	st  stage
	err error
	res *ApplyResult

	width, height int
}

func newTUI(gw *Gateway, key, keyFrom string) *tui {
	return &tui{gw: gw, key: key, keyFrom: keyFrom, agents: Agents(), st: stLoading}
}

func loadCmd(gw *Gateway) tea.Cmd {
	return func() tea.Msg {
		if err := gw.Health(); err != nil {
			return loadedMsg{err: err}
		}
		models, err := gw.Models()
		return loadedMsg{models: models, statuses: agentStatuses(), err: err}
	}
}

// agentStatuses probes every agent once per load; upstream lookups run in
// parallel so a slow registry does not stall the list.
func agentStatuses() []AgentStatus {
	agents := Agents()
	out := make([]AgentStatus, len(agents))
	var wg sync.WaitGroup
	for i, a := range agents {
		wg.Add(1)
		go func(i int, a Agent) {
			defer wg.Done()
			out[i] = a.Status()
		}(i, a)
	}
	wg.Wait()
	return out
}

func installCmd(index int, a Agent) tea.Cmd {
	cmd, hint := a.InstallCommand()
	if cmd == nil {
		return func() tea.Msg { return installHintMsg{hint: hint} }
	}
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		return installDoneMsg{index: index, err: err}
	})
}

func applyCmd(a Agent, opts ApplyOptions) tea.Cmd {
	return func() tea.Msg {
		res, err := a.Apply(opts)
		return appliedMsg{res: res, err: err}
	}
}

func (m *tui) Init() tea.Cmd { return loadCmd(m.gw) }

func (m *tui) statusAt(i int) AgentStatus {
	if i < len(m.statuses) {
		return m.statuses[i]
	}
	return AgentStatus{}
}

func (m *tui) alias() string {
	if m.mIdx == 0 {
		return AutoAlias
	}
	if m.mIdx-1 < len(m.models) {
		return m.models[m.mIdx-1].Name
	}
	return AutoAlias
}

func (m *tui) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case loadedMsg:
		if msg.err != nil {
			m.err = msg.err
			// 连接失败（网关不在 127）→ 让用户填地址；其他错误（认证/HTTP）→ 走原有路径
			var ce *ConnectError
			if errors.As(msg.err, &ce) && m.key == "" {
				m.st = stGateway
				return m, nil
			}
			if m.key == "" {
				m.st = stNeedKey
			} else {
				m.st = stFailed
			}
			return m, nil
		}
		m.models = msg.models
		m.statuses = msg.statuses
		m.st = stAgent
		m.err = nil
		return m, nil

	case installHintMsg:
		m.installErr = nil
		m.installHint = msg.hint
		m.st = stAgent
		return m, nil

	case installDoneMsg:
		if msg.err != nil {
			m.installErr = msg.err
			m.st = stAgent
			return m, nil
		}
		m.installErr = nil
		m.installHint = ""
		m.st = stLoading
		return m, loadCmd(m.gw)

	case appliedMsg:
		if msg.err != nil {
			m.err = msg.err
			m.st = stFailed
			return m, nil
		}
		m.res = msg.res
		m.st = stDone
		return m, nil

	case tea.KeyPressMsg:
		switch msg.String() {
		case "ctrl+c", "q":
			if m.st != stNeedKey && m.st != stGateway {
				return m, tea.Quit
			}
		case "esc":
			switch m.st {
			case stGateway:
				m.st = stFailed
				return m, nil
			case stModel:
				m.st = stAgent
			case stConfirm:
				m.st = stModel
			case stDone, stFailed:
				return m, tea.Quit
			}
			return m, nil
		}

		switch m.st {
		case stNeedKey:
			switch msg.String() {
			case "enter":
				m.key = strings.TrimSpace(m.keyBuf)
				m.gw.APIKey = m.key
				m.keyFrom = i18n.T("common.manual")
				m.st = stLoading
				return m, loadCmd(m.gw)
			case "backspace":
				if len(m.keyBuf) > 0 {
					m.keyBuf = m.keyBuf[:len(m.keyBuf)-1]
				}
			default:
				if msg.Text != "" {
					m.keyBuf += msg.Text
				}
			}
			return m, nil

		case stGateway:
			switch msg.String() {
			case "enter":
				url := NormalizeGatewayURL(m.gwBuf)
				m.gw.BaseURL = url
				m.err = nil
				m.st = stLoading
				return m, loadCmd(m.gw)
			case "backspace":
				if len(m.gwBuf) > 0 {
					m.gwBuf = m.gwBuf[:len(m.gwBuf)-1]
				}
			default:
				if msg.Text != "" {
					m.gwBuf += msg.Text
				}
			}
			return m, nil

		case stAgent:
			switch msg.String() {
			case "up", "k":
				if m.aIdx > 0 {
					m.aIdx--
				}
			case "down", "j":
				if m.aIdx < len(m.agents)-1 {
					m.aIdx++
				}
			case "enter", "right", "l":
				if m.aIdx < len(m.statuses) {
					st := m.statuses[m.aIdx]
					if !st.Installed || st.Outdated {
						m.installName = m.agents[m.aIdx].Name
						m.installErr = nil
						m.installHint = ""
						m.st = stInstalling
						return m, installCmd(m.aIdx, m.agents[m.aIdx])
					}
				}
				m.st = stModel
			}
			return m, nil

		case stInstalling:
			return m, nil

		case stModel:
			switch msg.String() {
			case "up", "k":
				if m.mIdx > 0 {
					m.mIdx--
				}
			case "down", "j":
				if m.mIdx < len(m.models) {
					m.mIdx++
				}
			case "enter", "right", "l":
				m.st = stConfirm
			}
			return m, nil

		case stConfirm:
			if msg.String() == "enter" {
				m.st = stApplying
				opts := ApplyOptions{
					GatewayURL: m.gw.BaseURL,
					APIKey:     m.key,
					Model:      m.alias(),
					MaxContext: 0,
				}
				if m.mIdx == 0 {
					opts.Model = "auto"
				}
				// Recomputed here: the user can change the model after the list loads.
				opts.MaxContext, opts.MaxOutput, _ = WindowFor(opts.Model, m.models)
				return m, applyCmd(m.agents[m.aIdx], opts)
			}
			return m, nil

		case stDone, stFailed:
			if msg.String() == "enter" {
				return m, tea.Quit
			}
			return m, nil
		}
	}
	return m, nil
}

func (m *tui) header() string {
	line := stTitle.Render("XYLEM") + stDim.Render("  ·  gateway onboarding")
	status := stDim.Render(m.gw.BaseURL + "  ")
	if m.st == stLoading {
		status += stWarn.Render(i18n.T("tui.connecting"))
	} else if (m.st == stFailed || m.st == stGateway) && m.err != nil {
		status += stBad.Render(i18n.T("tui.unavailable"))
	} else {
		status += stOK.Render(i18n.T("tui.online"))
	}
	keyInfo := stDim.Render(i18n.T("tui.key"))
	if m.key == "" {
		keyInfo += stWarn.Render(i18n.T("common.not_set"))
	} else {
		keyInfo += stOK.Render(i18n.T("common.configured")) + stDim.Render(" ("+m.keyFrom+")")
	}
	return line + "\n" + status + "\n" + keyInfo
}

func (m *tui) View() tea.View {
	var b strings.Builder
	b.WriteString(m.header())
	b.WriteString("\n\n")

	switch m.st {
	case stLoading:
		b.WriteString(stDim.Render(i18n.T("tui.loading")))

	case stNeedKey:
		b.WriteString(stWarn.Render(i18n.T("tui.need_key")) + "\n\n")
		if m.err != nil {
			b.WriteString(stBad.Render(m.err.Error()) + "\n\n")
		}
		shown := strings.Repeat("•", len(m.keyBuf))
		b.WriteString(stText.Render("key: ") + shown + stSel.Render("▌") + "\n\n")
		b.WriteString(stDim.Render(i18n.T("tui.key_hint")))

	case stGateway:
		b.WriteString(stWarn.Render(i18n.T("tui.gateway_prompt")) + "\n\n")
		if m.err != nil {
			b.WriteString(stBad.Render(m.err.Error()) + "\n\n")
		}
		b.WriteString(stText.Render("gateway: ") + m.gwBuf + stSel.Render("▌") + "\n\n")
		b.WriteString(stDim.Render(i18n.T("tui.gateway_hint")))

	case stAgent:
		b.WriteString(stSel.Render(i18n.T("tui.step_agent")) + "\n\n")
		for i, a := range m.agents {
			st := m.statusAt(i)
			state := stBad.Render(i18n.T("agents.mark_missing")) + "  " + stSel.Render(i18n.T("tui.press_install"))
			if st.Outdated {
				state = stWarn.Render(i18n.Tf("tui.update_available", st.Latest)) + "  " + stSel.Render(i18n.T("tui.update_hint"))
			} else if st.Installed {
				state = stOK.Render("✓ " + st.Version)
				if st.Version == "" {
					state = stOK.Render(i18n.T("agents.mark_installed_bare"))
				}
			}
			curModel, _ := a.Current()
			cur := ""
			if curModel != "" {
				cur = stDim.Render(i18n.T("tui.current") + curModel)
			}
			row := fmt.Sprintf("%-14s %-22s %s%s", a.Name, a.Desc, state, cur)
			if i == m.aIdx {
				b.WriteString(stSel.Render("› ") + stText.Render(row) + "\n")
			} else {
				b.WriteString("  " + stDim.Render(row) + "\n")
			}
		}
		if m.installErr != nil {
			b.WriteString("\n" + stBad.Render(i18n.Tf("tui.install_failed", m.installErr)))
		} else if m.installHint != "" {
			b.WriteString("\n" + stWarn.Render(m.installHint))
		}
		b.WriteString("\n" + stDim.Render(i18n.T("tui.nav_agent")))

	case stModel:
		b.WriteString(stSel.Render(i18n.T("tui.step_model")) + stDim.Render("   →  "+m.agents[m.aIdx].Name) + "\n\n")
		rows := []string{}
		autoLabel := i18n.T("tui.auto_label")
		rows = append(rows, autoLabel)
		for _, mo := range m.models {
			label := fmt.Sprintf("%-34s q%.2f c%.4f %dms", mo.Ref(), mo.Quality, mo.Cost, mo.LatencyMs)
			rows = append(rows, label)
		}
		start := 0
		if m.mIdx > 11 {
			start = m.mIdx - 11
		}
		for i := start; i < len(rows) && i < start+12; i++ {
			if i == m.mIdx {
				b.WriteString(stSel.Render("› "+rows[i]) + "\n")
			} else {
				b.WriteString("  " + stText.Render(rows[i]) + "\n")
			}
		}
		b.WriteString("\n" + stDim.Render(i18n.T("tui.nav_model")))

	case stConfirm:
		a := m.agents[m.aIdx]
		b.WriteString(stSel.Render(i18n.T("tui.step_confirm")) + "\n\n")
		modelLabel := m.alias()
		if m.mIdx == 0 {
			modelLabel = i18n.T("tui.confirm_auto")
		}
		b.WriteString(stText.Render("Agent : ") + a.Name + "\n")
		b.WriteString(stText.Render(i18n.T("tui.field_model")) + modelLabel + "\n")
		b.WriteString(stText.Render(i18n.T("tui.field_gateway")) + m.gw.BaseURL + "\n")
		b.WriteString(stText.Render(i18n.T("tui.field_file")) + a.ConfigAt() + "\n")
		if m.mIdx > 0 {
			winCtx, winOut, _ := WindowFor(m.alias(), m.models)
			if winCtx > 0 {
				b.WriteString(stText.Render(i18n.T("tui.field_context")) + i18n.Tf("tui.confirm_ctx", winCtx, winOut) + "\n")
			}
		}
		b.WriteString("\n" + stWarn.Render(i18n.T("tui.confirm_warn")) + "\n\n")
		b.WriteString(stDim.Render(i18n.T("tui.confirm_hint")))

	case stApplying:
		b.WriteString(stDim.Render(i18n.T("tui.writing")))

	case stInstalling:
		b.WriteString(stSel.Render(i18n.Tf("tui.installing", m.installName)) + "\n\n")
		b.WriteString(stDim.Render(i18n.T("tui.installing_hint")))

	case stDone:
		b.WriteString(stOK.Render(i18n.T("tui.done")) + "\n\n")
		if m.res != nil {
			b.WriteString(stText.Render(i18n.T("tui.file")) + m.res.Path + "\n\n")
			for _, c := range m.res.Changes {
				b.WriteString(stDim.Render("  · ") + stText.Render(c) + "\n")
			}
			b.WriteString("\n" + stText.Render(i18n.T("tui.verify")) + stSel.Render(m.res.Verify) + "\n")
		}
		b.WriteString("\n" + stDim.Render(i18n.T("tui.enter_exit")))

	case stFailed:
		b.WriteString(stBad.Render(i18n.T("tui.failed")) + "\n\n")
		if m.err != nil {
			b.WriteString(stText.Render(m.err.Error()) + "\n")
		}
		b.WriteString("\n" + stDim.Render(i18n.T("tui.failed_hint")))
	}

	view := tea.NewView(stBox.Render(b.String()) + "\n")
	view.AltScreen = true
	return view
}

func RunTUI(gatewayURL string) error {
	key, keyFrom := ResolveToken()
	// 没有 token 时自动走设备登录：用户不必知道密钥存在，浏览器点一下即可。
	// 网关不可达时 login 失败，回退到 TUI 内原有的填地址/手输流程。
	if key == "" {
		if RunLogin([]string{"--gateway", gatewayURL}) == 0 {
			key, keyFrom = ResolveToken()
		}
	}
	gw := NewGateway(NormalizeGatewayURL(gatewayURL), key)
	p := tea.NewProgram(newTUI(gw, key, keyFrom))
	_, err := p.Run()
	return err
}
