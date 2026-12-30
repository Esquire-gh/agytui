package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	ansi "github.com/charmbracelet/x/ansi"
)

type helpModal struct {
	open   bool
	scroll int
}

type helpEntry struct {
	key  string
	desc string
}

type helpSection struct {
	title   string
	entries []helpEntry
}

var helpSections = []helpSection{
	{
		title: "Built-in Commands",
		entries: []helpEntry{
			{"/btw [question]", "side question with follow-ups (works while main chat is busy)"},
			{"/usage", "account quota progress bars & session token usage"},
			{"/context", "context window progress bar & session metadata"},
			{"/tasks", "live subagents & background shells"},
			{"/config", "configure all ACP options & display settings"},
			{"/resume [id]", "list, open, or fork past sessions"},
			{"/fork [id]", "branch a session into a new one"},
			{"/model [name]", "switch model"},
			{"/mode [name]", "default · accept-edits · auto · plan"},
			{"/effort [level]", "low · medium · high · xhigh"},
			{"/send [prompt]", "send next queued prompt now without stopping subagents (ctrl+enter)"},
			{"/image [path]", "attach image file or clipboard screenshot (/image clear)"},
			{"/thinking", "toggle expanded thinking traces (ctrl+t)"},
			{"/copy", "copy active selection or last assistant response (ctrl+y)"},
			{"/editor", "compose prompt in $EDITOR (ctrl+g)"},
			{"/new", "start a fresh session"},
			{"/clear", "clear the screen"},
			{"/help", "show this reference"},
			{"/exit, /quit", "exit agytui"},
		},
	},
	{
		title: "Inline Shortcuts & Agent Commands",
		entries: []helpEntry{
			{"@file", "fuzzy-pick a workspace file into your prompt"},
			{"!command", "run a local shell command without spending quota"},
			{"queueing", "press enter while busy to queue; ctrl+enter sends now; ↑ edits"},
			{"/<agent-cmd>", "forwarded to agy: /plan /goal /compact /swarm /boost …"},
		},
	},
	{
		title: "Keys & Mouse",
		entries: []helpEntry{
			{"enter", "send prompt (or queue follow-up while busy)"},
			{"ctrl+enter", "send next queued prompt now (keeps subagents running)"},
			{"shift+enter", "insert newline (also alt+enter, ctrl+j, \\+enter)"},
			{"esc", "clear selection → dismiss popup → stop turn (2× if subagents active)"},
			{"ctrl+c", "copy selection → interrupt agent (press twice to exit)"},
			{"tab", "walk collapsible tool/thinking rows (enter expands)"},
			{"ctrl+o / ctrl+t", "toggle all tool groups / toggle thinking traces"},
			{"ctrl+y / cmd+c", "copy selection or last answer (cmd+x cut, cmd+a select all)"},
			{"ctrl+v / cmd+v", "paste screenshot image or text (drag & drop files works too)"},
			{"ctrl+g", "open prompt in $VISUAL / $EDITOR"},
			{"↑↓ / pgup / pgdn", "history / multiline / scroll transcript (mouse wheel works)"},
			{"mouse drag", "select & auto-copy chat text (2× word, 3× line, click links to open, right-click)"},
		},
	},
}

func (m *model) openHelpModal() {
	m.closeModals()
	m.helpModal.open = true
	m.helpModal.scroll = 0
}

func (m *model) helpModalScroll(delta int) {
	m.helpModal.scroll += delta
	if m.helpModal.scroll < 0 {
		m.helpModal.scroll = 0
	}
}

func (m *model) handleHelpModalKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "q", "enter":
		m.helpModal.open = false
		return m, nil
	case "ctrl+c":
		m.helpModal.open = false
		return m, m.handleCtrlC()
	case "up", "k", "ctrl+p":
		m.helpModalScroll(-1)
		return m, nil
	case "down", "j", "ctrl+n":
		m.helpModalScroll(1)
		return m, nil
	case "pgup", "ctrl+u", "b":
		m.helpModalScroll(-8)
		return m, nil
	case "pgdown", "ctrl+d", " ", "space", "f":
		m.helpModalScroll(8)
		return m, nil
	case "g", "home":
		m.helpModal.scroll = 0
		return m, nil
	case "G", "end":
		m.helpModal.scroll = 1 << 20
		return m, nil
	}
	return m, nil
}

func (m *model) helpModalView() string {
	bw := min(max(m.width-4, 24), 82)
	if m.width > 0 && bw > m.width {
		bw = m.width
	}
	inner := max(bw-stModalBox.GetHorizontalFrameSize(), 16)

	var content []string
	keyCol := 17
	if inner < 50 {
		keyCol = 14
	}
	if inner < 34 {
		keyCol = 11
	}
	descW := max(inner-keyCol-2, 8)

	for si, sec := range helpSections {
		if si > 0 {
			content = append(content, paintPanel("", inner))
		}
		content = append(content, paintPanel(stPanelCyan.Bold(true).Render(sec.title), inner))
		for _, e := range sec.entries {
			kPad := keyCol - ansi.StringWidth(e.key)
			if kPad < 1 {
				kPad = 1
			}
			left := stPanelAccent.Render(truncateTo(e.key, keyCol)) + stPanelText.Render(strings.Repeat(" ", kPad))
			right := stPanelDim.Render(truncateTo(e.desc, descW))
			content = append(content, paintPanel(" "+left+right, inner))
		}
	}

	maxRows := min(max(m.bodyHeight()-9, 5), 22)
	maxScroll := len(content) - maxRows
	if maxScroll < 0 {
		maxScroll = 0
	}
	if m.helpModal.scroll > maxScroll {
		m.helpModal.scroll = maxScroll
	}
	if m.helpModal.scroll < 0 {
		m.helpModal.scroll = 0
	}
	end := min(m.helpModal.scroll+maxRows, len(content))

	var lines []string
	right := stModalHint.Render("esc close")
	if maxScroll > 0 {
		right = stPanelFaint.Render(fmt.Sprintf("%d–%d/%d  ", m.helpModal.scroll+1, end, len(content))) + stModalHint.Render("esc")
	}
	lines = append(lines, paintPanel(spread(stModalTitle.Render("Help & Shortcuts"), right, inner), inner))
	lines = append(lines, paintPanel(stPanelFaint.Render(truncateTo("agytui commands, inline shortcuts, keys & mouse", inner)), inner))
	lines = append(lines, paintPanel(stPanelRule.Render(strings.Repeat("─", inner)), inner))
	lines = append(lines, content[m.helpModal.scroll:end]...)
	lines = append(lines, paintPanel(stPanelRule.Render(strings.Repeat("─", inner)), inner))
	hint := "↑↓ / pgup / pgdn scroll · esc close"
	if maxScroll == 0 {
		hint = "esc close"
	}
	lines = append(lines, paintPanel(stModalHint.Render(truncateTo(hint, inner)), inner))

	return stModalBox.Render(strings.Join(lines, "\n"))
}
