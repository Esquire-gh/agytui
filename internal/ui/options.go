package ui

import (
	"fmt"
	"strings"

	"github.com/Esquire-gh/agytui/internal/acp"

	tea "charm.land/bubbletea/v2"
	ansi "github.com/charmbracelet/x/ansi"
)

// optionPicker is an OpenCode DialogSelect-style modal for switching config
// options like /model, /effort, and /mode with arrow keys, live filtering,
// mouse scroll/click, and Enter to apply.
type optionPicker struct {
	open           bool
	returnToConfig bool
	id             string // ACP config option ID ("model", "thought_level", "mode")
	title          string
	current        string
	all            []acp.ConfigChoice
	shown          []acp.ConfigChoice
	sel            int
	scroll         int
	filter         string
	listTop        int // screen row where the first visible option row starts
}

func (m *model) openOptions(id string) bool {
	var title, current string
	var choices []acp.ConfigChoice

	for _, o := range m.cfg {
		if o.ID != id {
			continue
		}
		title = o.Name
		current = o.CurrentValue
		choices = append(choices, o.Options...)
		break
	}
	// Fallback to session.modes if the agent didn't expose mode under configOptions.
	if len(choices) == 0 && id == "mode" && len(m.modes) > 0 {
		title = "Mode"
		current = m.mode
		for _, md := range m.modes {
			choices = append(choices, acp.ConfigChoice{
				Value:       md.ID,
				Name:        md.Name,
				Description: md.Description,
			})
		}
	}
	if len(choices) == 0 {
		m.toast = "no " + optionCmd(id) + " options advertised"
		return false
	}
	if title == "" {
		title = optionTitle(id)
	}

	m.closeModals()
	m.optPick = optionPicker{
		open:    true,
		id:      id,
		title:   title,
		current: current,
		all:     choices,
	}
	m.optPickRefresh()
	// Pre-select the currently active option so pressing Up/Down starts from it.
	for i, c := range m.optPick.shown {
		if c.Value == current {
			m.optPick.sel = i
			break
		}
	}
	return true
}

func optionTitle(id string) string {
	switch id {
	case "model":
		return "Select model"
	case "thought_level":
		return "Thinking level"
	case "mode":
		return "Select mode"
	default:
		return id
	}
}

func (m *model) optPickRefresh() {
	q := strings.ToLower(strings.TrimSpace(m.optPick.filter))
	m.optPick.shown = m.optPick.shown[:0]
	for _, c := range m.optPick.all {
		if q != "" {
			hay := strings.ToLower(c.Name + " " + c.Value + " " + c.Description)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		m.optPick.shown = append(m.optPick.shown, c)
	}
	if m.optPick.sel >= len(m.optPick.shown) {
		m.optPick.sel = max(len(m.optPick.shown)-1, 0)
	}
	if m.optPick.sel < 0 {
		m.optPick.sel = 0
	}
}

func (m *model) optPickSel() *acp.ConfigChoice {
	if m.optPick.sel < 0 || m.optPick.sel >= len(m.optPick.shown) {
		return nil
	}
	c := m.optPick.shown[m.optPick.sel]
	return &c
}

func (m *model) optPickMove(d int) {
	if len(m.optPick.shown) == 0 {
		return
	}
	m.optPick.sel += d
	if m.optPick.sel < 0 {
		m.optPick.sel = len(m.optPick.shown) - 1
	} else if m.optPick.sel >= len(m.optPick.shown) {
		m.optPick.sel = 0
	}
}

func (m *model) optPickWheel(d int) {
	if len(m.optPick.shown) == 0 {
		return
	}
	m.optPick.sel += d
	if m.optPick.sel < 0 {
		m.optPick.sel = 0
	}
	if m.optPick.sel >= len(m.optPick.shown) {
		m.optPick.sel = len(m.optPick.shown) - 1
	}
}

func (m *model) optPickClick(y int) bool {
	if !m.optPick.open || len(m.optPick.shown) == 0 {
		return false
	}
	row := y - m.optPick.listTop
	if row < 0 {
		return false
	}
	idx := m.optPick.scroll + row
	if idx < 0 || idx >= len(m.optPick.shown) {
		return false
	}
	m.optPick.sel = idx
	return true
}

func (m *model) optPickApplySelected() tea.Cmd {
	c := m.optPickSel()
	id := m.optPick.id
	retCfg := m.optPick.returnToConfig
	m.optPick.open = false
	m.optPick.returnToConfig = false
	if retCfg {
		m.cfgModal.open = true
	}
	if c == nil {
		return nil
	}
	if c.Value == m.optPick.current {
		return nil
	}
	return m.setConfig(id, c.Value)
}

func (m *model) handleOptPickKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	switch k {
	case "esc":
		retCfg := m.optPick.returnToConfig
		m.optPick.open = false
		m.optPick.returnToConfig = false
		if retCfg {
			m.cfgModal.open = true
		}
		return m, nil
	case "ctrl+c":
		m.optPick.open = false
		m.optPick.returnToConfig = false
		return m, m.handleCtrlC()
	case "up", "ctrl+p":
		m.optPickMove(-1)
		return m, nil
	case "down", "ctrl+n":
		m.optPickMove(1)
		return m, nil
	case "pgup":
		m.optPickWheel(-6)
		return m, nil
	case "pgdown":
		m.optPickWheel(6)
		return m, nil
	case "enter":
		return m, m.optPickApplySelected()
	case "backspace":
		r := []rune(m.optPick.filter)
		if len(r) > 0 {
			m.optPick.filter = string(r[:len(r)-1])
			m.optPickRefresh()
		}
		return m, nil
	case "ctrl+u":
		m.optPick.filter = ""
		m.optPickRefresh()
		return m, nil
	}
	if msg.Text != "" {
		m.optPick.filter += msg.Text
		m.optPickRefresh()
	}
	return m, nil
}

func (m *model) optPickView() string {
	w := min(max(m.width-8, 30), 68)
	inner := max(w-6, 20)

	// Determine whether any choice carries a description so height stays stable.
	hasDesc := false
	for _, c := range m.optPick.all {
		if strings.TrimSpace(c.Description) != "" {
			hasDesc = true
			break
		}
	}

	overhead := 10
	if hasDesc {
		overhead += 2
	}
	maxRows := min(max(m.bodyHeight()-overhead, 3), 12)

	var lines []string

	// Header row: title + count + esc hint
	count := fmt.Sprintf("%d/%d", len(m.optPick.shown), len(m.optPick.all))
	headLeft := stModalTitle.Render(m.optPick.title)
	headRight := stPanelFaint.Render(count+"  ") + stModalHint.Render("esc")
	lines = append(lines, paintPanel(spread(headLeft, headRight, inner), inner))

	// Search input row
	search := stPanelAccent.Render("❯ ")
	if m.optPick.filter == "" {
		search += stPanelFaint.Render("Search…")
	} else {
		search += stPanelText.Render(m.optPick.filter)
	}
	lines = append(lines, paintPanel(search, inner))

	// Subtle divider rule
	lines = append(lines, paintPanel(stPanelRule.Render(strings.Repeat("─", inner)), inner))

	// Scroll window
	if m.optPick.sel < m.optPick.scroll {
		m.optPick.scroll = m.optPick.sel
	}
	if m.optPick.sel >= m.optPick.scroll+maxRows {
		m.optPick.scroll = m.optPick.sel - maxRows + 1
	}
	if m.optPick.scroll < 0 {
		m.optPick.scroll = 0
	}

	if len(m.optPick.shown) == 0 {
		lines = append(lines, paintPanel("  "+stPanelFaint.Render("no matching options"), inner))
	} else {
		end := min(m.optPick.scroll+maxRows, len(m.optPick.shown))
		for i := m.optPick.scroll; i < end; i++ {
			c := m.optPick.shown[i]
			lines = append(lines, formatOptionRow(c, i == m.optPick.sel, c.Value == m.optPick.current, inner))
		}
	}

	// Selected choice description when available (e.g. /mode)
	if hasDesc {
		lines = append(lines, paintPanel("", inner))
		desc := ""
		if c := m.optPickSel(); c != nil {
			desc = strings.TrimSpace(c.Description)
		}
		lines = append(lines, paintPanel(stPanelDim.Render(truncateTo(desc, inner)), inner))
	}

	// Bottom divider + compact hint bar
	lines = append(lines, paintPanel(stPanelRule.Render(strings.Repeat("─", inner)), inner))
	hint := "↑↓ move · enter select · type to filter · esc close"
	if inner < 52 {
		hint = "↑↓ · enter select · esc"
	}
	lines = append(lines, paintPanel(stModalHint.Render(hint), inner))

	return stModalBox.Render(strings.Join(lines, "\n"))
}

func formatOptionRow(c acp.ConfigChoice, selected, current bool, width int) string {
	meta := ""
	if c.Value != "" && !strings.EqualFold(c.Value, c.Name) {
		meta = c.Value
	}
	if current {
		if meta != "" {
			meta = "active  " + meta
		} else {
			meta = "active"
		}
	}

	metaW := ansi.StringWidth(meta)
	if width < 38 {
		if current {
			meta = "●"
		} else {
			meta = ""
		}
		metaW = ansi.StringWidth(meta)
	}

	prefix := "   "
	if selected {
		prefix = " ❯ "
	}

	nameRoom := width - ansi.StringWidth(prefix) - metaW - 3
	if nameRoom < 8 {
		nameRoom = max(width-ansi.StringWidth(prefix)-2, 4)
		meta = ""
		metaW = 0
	}
	name := truncateTo(c.Name, nameRoom)

	if selected {
		left := " " + prefix + name
		pad := width - ansi.StringWidth(left) - metaW - 1
		if pad < 1 {
			pad = 1
		}
		row := left + strings.Repeat(" ", pad) + meta + " "
		if ansi.StringWidth(row) > width {
			row = ansi.Truncate(row, width, "…")
		}
		if rw := ansi.StringWidth(row); rw < width {
			row += strings.Repeat(" ", width-rw)
		}
		return stSelected.Render(row)
	}

	var left string
	if current {
		left = " " + stPanelAccent.Render(" ● ") + stPanelBold.Render(name)
	} else {
		left = " " + stPanelFaint.Render(prefix) + stChoice.Render(name)
	}
	right := ""
	if meta != "" {
		if current {
			right = stPanelAccent.Render(meta) + " "
		} else {
			right = stPanelFaint.Render(meta) + " "
		}
	}
	return paintPanel(spread(left, right, width), width)
}
