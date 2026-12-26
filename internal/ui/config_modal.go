package ui

import (
	"strings"

	"github.com/Esquire-gh/agytui/internal/acp"

	tea "charm.land/bubbletea/v2"
	ansi "github.com/charmbracelet/x/ansi"
)

type configItem struct {
	id          string
	name        string
	valueLabel  string
	current     string
	description string
	isLocal     bool
	choices     []acp.ConfigChoice
}

type configModal struct {
	open    bool
	sel     int
	listTop int
}

// configItems gathers every ACP config option advertised by the agent (model,
// thought_level, mode, plus any additional options agy exposes dynamically),
// followed by local TUI display preferences.
func (m *model) configItems() []configItem {
	var items []configItem
	seenMode := false

	for _, o := range m.cfg {
		if o.ID == "" {
			continue
		}
		if o.ID == "mode" {
			seenMode = true
		}
		name := o.Name
		if name == "" {
			name = optionTitle(o.ID)
		}
		valLabel := o.CurrentValue
		desc := strings.TrimSpace(o.Description)
		for _, c := range o.Options {
			if c.Value == o.CurrentValue {
				if c.Name != "" {
					valLabel = c.Name
				}
				if c.Description != "" {
					desc = strings.TrimSpace(c.Description)
				}
				break
			}
		}
		items = append(items, configItem{
			id:          o.ID,
			name:        name,
			valueLabel:  valLabel,
			current:     o.CurrentValue,
			description: desc,
			choices:     o.Options,
		})
	}

	// Fallback to session.modes if the agent exposed modes outside configOptions.
	if !seenMode && len(m.modes) > 0 {
		var choices []acp.ConfigChoice
		valLabel := m.mode
		desc := ""
		for _, md := range m.modes {
			choices = append(choices, acp.ConfigChoice{
				Value:       md.ID,
				Name:        md.Name,
				Description: md.Description,
			})
			if md.ID == m.mode {
				if md.Name != "" {
					valLabel = md.Name
				}
				desc = strings.TrimSpace(md.Description)
			}
		}
		items = append(items, configItem{
			id:          "mode",
			name:        "Mode",
			valueLabel:  valLabel,
			current:     m.mode,
			description: desc,
			choices:     choices,
		})
	}

	// Local TUI display preference
	thinkVal := "collapsed"
	if m.showThinking {
		thinkVal = "expanded"
	}
	items = append(items, configItem{
		id:          "_thinking",
		name:        "Thinking traces",
		valueLabel:  thinkVal,
		current:     thinkVal,
		description: "Show full reasoning steps expanded in the transcript (toggle with ctrl+t).",
		isLocal:     true,
		choices: []acp.ConfigChoice{
			{Value: "collapsed", Name: "collapsed"},
			{Value: "expanded", Name: "expanded"},
		},
	})

	return items
}

func (m *model) openConfigModal() {
	m.focusMode = false
	m.focusKey = ""
	m.pick.open = false
	m.optPick.open = false
	m.cfgModal.open = true
	items := m.configItems()
	if m.cfgModal.sel >= len(items) {
		m.cfgModal.sel = 0
	}
}

func (m *model) handleConfigCommand(arg string) tea.Cmd {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		m.openConfigModal()
		return nil
	}
	fields := strings.Fields(arg)
	key := strings.ToLower(fields[0])
	// Friendly aliases matching slash commands.
	if key == "effort" || key == "thinking_level" {
		key = "thought_level"
	}
	if key == "thinking" || key == "thoughts" {
		if len(fields) > 1 {
			v := strings.ToLower(fields[1])
			m.showThinking = v == "on" || v == "true" || v == "expanded" || v == "show"
		} else {
			m.showThinking = !m.showThinking
		}
		if m.showThinking {
			return m.showToast("✓ thinking traces → expanded")
		}
		return m.showToast("✓ thinking traces → collapsed")
	}

	if len(fields) == 1 {
		m.openOptions(key)
		return nil
	}
	val := strings.Join(fields[1:], " ")
	return m.setConfig(key, val)
}

func (m *model) cfgModalMove(d int) {
	items := m.configItems()
	if len(items) == 0 {
		return
	}
	m.cfgModal.sel += d
	if m.cfgModal.sel < 0 {
		m.cfgModal.sel = len(items) - 1
	} else if m.cfgModal.sel >= len(items) {
		m.cfgModal.sel = 0
	}
}

func (m *model) cfgModalCycle(delta int) tea.Cmd {
	items := m.configItems()
	if m.cfgModal.sel < 0 || m.cfgModal.sel >= len(items) {
		return nil
	}
	it := items[m.cfgModal.sel]
	if it.isLocal && it.id == "_thinking" {
		m.showThinking = !m.showThinking
		if m.showThinking {
			return m.showToast("✓ thinking traces → expanded")
		}
		return m.showToast("✓ thinking traces → collapsed")
	}
	if len(it.choices) < 2 {
		return nil
	}
	curIdx := 0
	for i, c := range it.choices {
		if c.Value == it.current {
			curIdx = i
			break
		}
	}
	nextIdx := (curIdx + delta) % len(it.choices)
	if nextIdx < 0 {
		nextIdx += len(it.choices)
	}
	next := it.choices[nextIdx]
	return m.setConfig(it.id, next.Value)
}

func (m *model) cfgModalActivate() tea.Cmd {
	items := m.configItems()
	if m.cfgModal.sel < 0 || m.cfgModal.sel >= len(items) {
		return nil
	}
	it := items[m.cfgModal.sel]
	if it.isLocal {
		return m.cfgModalCycle(1)
	}
	if m.openOptions(it.id) {
		m.cfgModal.open = false
		m.optPick.returnToConfig = true
	}
	return nil
}

func (m *model) cfgModalClick(y int) bool {
	if !m.cfgModal.open {
		return false
	}
	items := m.configItems()
	row := y - m.cfgModal.listTop
	if row < 0 || row >= len(items) {
		return false
	}
	m.cfgModal.sel = row
	return true
}

func (m *model) handleCfgModalKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "q":
		m.cfgModal.open = false
		return m, nil
	case "ctrl+c":
		return m, m.quitCmd()
	case "up", "k", "ctrl+p":
		m.cfgModalMove(-1)
		return m, nil
	case "down", "j", "ctrl+n":
		m.cfgModalMove(1)
		return m, nil
	case "left", "h":
		return m, m.cfgModalCycle(-1)
	case "right", "l", " ", "space":
		return m, m.cfgModalCycle(1)
	case "enter":
		return m, m.cfgModalActivate()
	}
	return m, nil
}

func (m *model) cfgModalView() string {
	w := min(max(m.width-6, 36), 74)
	inner := max(w-6, 24)
	items := m.configItems()
	if m.cfgModal.sel >= len(items) {
		m.cfgModal.sel = max(len(items)-1, 0)
	}

	var lines []string
	// Header row
	headRight := stModalHint.Render("esc close")
	lines = append(lines, paintPanel(spread(stModalTitle.Render("Configuration"), headRight, inner), inner))

	// Subtitle: agent + tier
	subParts := []string{}
	if m.agentInfo.Name != "" {
		ag := m.agentInfo.Name
		if m.agentInfo.Version != "" {
			ag += " " + m.agentInfo.Version
		}
		subParts = append(subParts, ag)
	}
	if m.tier != "" {
		subParts = append(subParts, m.tier)
	}
	if len(subParts) == 0 {
		subParts = append(subParts, "ACP session settings")
	}
	lines = append(lines, paintPanel(stPanelFaint.Render(truncateTo(strings.Join(subParts, " · "), inner)), inner))
	lines = append(lines, paintPanel(stPanelRule.Render(strings.Repeat("─", inner)), inner))

	// Setting rows (listTop starts right after the 3 header/subtitle/rule rows)
	for i, it := range items {
		selected := i == m.cfgModal.sel
		val := it.valueLabel
		if val == "" {
			val = "—"
		}
		if selected {
			left := " ❯ " + it.name
			right := "◀ " + val + " ▶ "
			room := max(inner-ansi.StringWidth(right)-2, 8)
			row := spread(truncateTo(left, room), right, inner)
			lines = append(lines, stSelected.Render(truncateTo(row, inner)))
		} else {
			left := "   " + stPanelText.Render(it.name)
			right := stPanelAccent.Render(val) + " "
			if it.isLocal {
				right = stPanelCyan.Render(val) + " "
			}
			room := max(inner-ansi.StringWidth(right)-2, 8)
			row := spread(ansi.Truncate(left, room, "…"), right, inner)
			lines = append(lines, paintPanel(row, inner))
		}
	}

	// Description of highlighted option
	lines = append(lines, paintPanel("", inner))
	desc := ""
	if m.cfgModal.sel >= 0 && m.cfgModal.sel < len(items) {
		desc = items[m.cfgModal.sel].description
	}
	if desc == "" {
		desc = "Use ←/→ or Space to cycle, or Enter to open full picker."
	}
	lines = append(lines, paintPanel(stPanelDim.Render(truncateTo(desc, inner)), inner))

	// Live ACP capabilities summary
	if capLine := m.capabilitiesLine(); capLine != "" {
		lines = append(lines, paintPanel(stPanelRule.Render(strings.Repeat("─", inner)), inner))
		lines = append(lines, paintPanel(stPanelFaint.Render(truncateTo(capLine, inner)), inner))
	}

	lines = append(lines, paintPanel(stPanelRule.Render(strings.Repeat("─", inner)), inner))
	hint := "↑↓ move · ←→/space cycle · enter pick · esc close"
	if inner < 48 {
		hint = "↑↓ · ←→ cycle · enter · esc"
	}
	lines = append(lines, paintPanel(stModalHint.Render(truncateTo(hint, inner)), inner))

	return stModalBox.Render(strings.Join(lines, "\n"))
}

func (m *model) capabilitiesLine() string {
	var pCaps []string
	if m.agentCaps.PromptCapabilities.Image {
		pCaps = append(pCaps, "image")
	}
	if m.agentCaps.PromptCapabilities.Audio {
		pCaps = append(pCaps, "audio")
	}
	if m.agentCaps.PromptCapabilities.EmbeddedContext {
		pCaps = append(pCaps, "context")
	}
	var sCaps []string
	if m.agentCaps.SessionCapabilities.Resume != nil {
		sCaps = append(sCaps, "resume")
	}
	if m.agentCaps.SessionCapabilities.Fork != nil {
		sCaps = append(sCaps, "fork")
	}
	if m.agentCaps.SessionCapabilities.Load != nil || m.agentCaps.LoadSession {
		sCaps = append(sCaps, "load")
	}
	if m.agentCaps.SessionCapabilities.List != nil {
		sCaps = append(sCaps, "list")
	}
	if m.agentCaps.SessionCapabilities.Close != nil {
		sCaps = append(sCaps, "close")
	}
	var parts []string
	if len(pCaps) > 0 {
		parts = append(parts, "acp prompt: "+strings.Join(pCaps, ", "))
	}
	if len(sCaps) > 0 {
		parts = append(parts, "session: "+strings.Join(sCaps, ", "))
	}
	return strings.Join(parts, " · ")
}
