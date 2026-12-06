package main

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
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
	stAgent
	stModel
	stConfirm
	stApplying
	stDone
	stFailed
)

type loadedMsg struct {
	models []ModelInfo
	err    error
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

	agents []Agent
	models []ModelInfo
	maxCtx int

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
		return loadedMsg{models: models, err: err}
	}
}

func applyCmd(a Agent, opts ApplyOptions) tea.Cmd {
	return func() tea.Msg {
		res, err := a.Apply(opts)
		return appliedMsg{res: res, err: err}
	}
}

func (m *tui) Init() tea.Cmd { return loadCmd(m.gw) }

func (m *tui) alias() string {
	if m.mIdx == 0 {
		return "xylem-v1"
	}
	if m.mIdx-1 < len(m.models) {
		return m.models[m.mIdx-1].Name
	}
	return "xylem-v1"
}

func (m *tui) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case loadedMsg:
		if msg.err != nil {
			m.err = msg.err
			if m.key == "" {
				m.st = stNeedKey
			} else {
				m.st = stFailed
			}
			return m, nil
		}
		m.models = msg.models
		m.maxCtx = m.gw.MaxContext(msg.models)
		m.st = stAgent
		m.err = nil
		return m, nil

	case appliedMsg:
		if msg.err != nil {
			m.err = msg.err
			m.st = stFailed
			return m, nil
		}
		m.res = msg.res
		m.st = stDone
		return m, nil

	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q":
			if m.st != stNeedKey {
				return m, tea.Quit
			}
		case "esc":
			switch m.st {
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
				m.keyFrom = "手动输入"
				m.st = stLoading
				return m, loadCmd(m.gw)
			case "backspace":
				if len(m.keyBuf) > 0 {
					m.keyBuf = m.keyBuf[:len(m.keyBuf)-1]
				}
			default:
				if len(msg.Runes) > 0 {
					m.keyBuf += string(msg.Runes)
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
				m.st = stModel
			}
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
					MaxContext: m.maxCtx,
				}
				if m.mIdx == 0 {
					opts.Model = "auto"
				}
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
		status += stWarn.Render("连接中…")
	} else if m.st == stFailed && m.err != nil {
		status += stBad.Render("不可用")
	} else {
		status += stOK.Render("● 在线")
	}
	keyInfo := stDim.Render("平台 key: ")
	if m.key == "" {
		keyInfo += stWarn.Render("未配置")
	} else {
		keyInfo += stOK.Render("已配置") + stDim.Render(" ("+m.keyFrom+")")
	}
	return line + "\n" + status + "\n" + keyInfo
}

func (m *tui) View() string {
	var b strings.Builder
	b.WriteString(m.header())
	b.WriteString("\n\n")

	switch m.st {
	case stLoading:
		b.WriteString(stDim.Render("正在读取网关状态与模型…"))

	case stNeedKey:
		b.WriteString(stWarn.Render("网关需要平台 key") + "\n\n")
		if m.err != nil {
			b.WriteString(stBad.Render(m.err.Error()) + "\n\n")
		}
		shown := strings.Repeat("•", len(m.keyBuf))
		b.WriteString(stText.Render("key: ") + shown + stSel.Render("▌") + "\n\n")
		b.WriteString(stDim.Render("输入后回车确认 · Ctrl+C 退出"))

	case stAgent:
		b.WriteString(stSel.Render("① 选择 Agent") + "\n\n")
		for i, a := range m.agents {
			ver, installed := a.Detect()
			state := stOK.Render("✓ " + strings.TrimSpace(ver))
			if !installed {
				state = stBad.Render("✗ 未安装")
			}
			curModel, _ := a.Current()
			cur := ""
			if curModel != "" {
				cur = stDim.Render("  当前: " + curModel)
			}
			row := fmt.Sprintf("%-14s %-22s %s%s", a.Name, a.Desc, state, cur)
			if i == m.aIdx {
				b.WriteString(stSel.Render("› ") + stText.Render(row) + "\n")
			} else {
				b.WriteString("  " + stDim.Render(row) + "\n")
			}
		}
		b.WriteString("\n" + stDim.Render("↑/↓ 选择 · Enter 下一步 · q 退出"))

	case stModel:
		b.WriteString(stSel.Render("② 选择模型") + stDim.Render("   →  "+m.agents[m.aIdx].Name) + "\n\n")
		rows := []string{}
		autoLabel := "auto · 智能选型（质量/成本/延迟）"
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
		b.WriteString("\n" + stDim.Render("↑/↓ 选择 · Enter 下一步 · Esc 返回"))

	case stConfirm:
		a := m.agents[m.aIdx]
		b.WriteString(stSel.Render("③ 确认写入") + "\n\n")
		modelLabel := m.alias()
		if m.mIdx == 0 {
			modelLabel = "auto（网关智能选型，别名 xylem-v1）"
		}
		b.WriteString(stText.Render("Agent : ") + a.Name + "\n")
		b.WriteString(stText.Render("模型  : ") + modelLabel + "\n")
		b.WriteString(stText.Render("网关  : ") + m.gw.BaseURL + "\n")
		b.WriteString(stText.Render("文件  : ") + a.ConfigAt() + "\n")
		if m.maxCtx > 0 {
			b.WriteString(stText.Render("上下文: ") + fmt.Sprintf("%d tokens（用于告知 agent 真实窗口）", m.maxCtx) + "\n")
		}
		b.WriteString("\n" + stWarn.Render("将修改上述文件（自动备份 .bak-时间戳）") + "\n\n")
		b.WriteString(stDim.Render("Enter 写入 · Esc 返回"))

	case stApplying:
		b.WriteString(stDim.Render("正在写入配置…"))

	case stDone:
		b.WriteString(stOK.Render("✓ 已写入") + "\n\n")
		if m.res != nil {
			b.WriteString(stText.Render("文件: ") + m.res.Path + "\n\n")
			for _, c := range m.res.Changes {
				b.WriteString(stDim.Render("  · ") + stText.Render(c) + "\n")
			}
			b.WriteString("\n" + stText.Render("验证: ") + stSel.Render(m.res.Verify) + "\n")
		}
		b.WriteString("\n" + stDim.Render("Enter 退出"))

	case stFailed:
		b.WriteString(stBad.Render("✗ 操作失败") + "\n\n")
		if m.err != nil {
			b.WriteString(stText.Render(m.err.Error()) + "\n")
		}
		b.WriteString("\n" + stDim.Render("Enter 退出 · 也可用 xylem status 排查"))
	}

	return stBox.Render(b.String()) + "\n"
}

func runTUI() error {
	key, keyFrom := ResolveAPIKey()
	gw := NewGateway(DefaultGatewayURL(), key)
	p := tea.NewProgram(newTUI(gw, key, keyFrom), tea.WithAltScreen())
	_, err := p.Run()
	return err
}
