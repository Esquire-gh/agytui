package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	ansi "github.com/charmbracelet/x/ansi"
)

type tasksModal struct {
	open    bool
	sel     int
	scroll  int
	listTop int
	// visibleTaskIdx maps each rendered content row inside the scroll window to
	// its index in the flattened tasks list (-1 for section headers / spacers).
	visibleTaskIdx []int
}

func (m *model) openTasksModal() tea.Cmd {
	m.closeModals()
	m.tasksModal.open = true
	m.tasksModal.sel = 0
	m.tasksModal.scroll = 0
	var cmds []tea.Cmd
	if cmd := scanBackgroundCmd(m.sessionID, m.subRoles); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if m.hasActiveBackground() {
		cmds = append(cmds, tick())
	}
	return tea.Batch(cmds...)
}

// modalTaskList returns the ordered list of tasks shown in the /tasks modal:
// all currently running tasks first, followed by up to 16 recent finished/cancelled tasks.
func (m *model) modalTaskList() (running []bgTask, recent []bgTask) {
	running = m.activeBackground()
	for i := len(m.bgTasks) - 1; i >= 0 && len(recent) < 16; i-- {
		if m.bgTasks[i].status != "running" {
			recent = append(recent, m.bgTasks[i])
		}
	}
	return running, recent
}

func (m *model) allModalTasks() []bgTask {
	running, recent := m.modalTaskList()
	all := make([]bgTask, 0, len(running)+len(recent))
	all = append(all, running...)
	all = append(all, recent...)
	return all
}

func (m *model) tasksModalMove(delta int) {
	all := m.allModalTasks()
	if len(all) == 0 {
		m.tasksModal.sel = 0
		return
	}
	m.tasksModal.sel += delta
	if m.tasksModal.sel < 0 {
		m.tasksModal.sel = len(all) - 1
	} else if m.tasksModal.sel >= len(all) {
		m.tasksModal.sel = 0
	}
}

func (m *model) tasksModalWheel(delta int) {
	all := m.allModalTasks()
	if len(all) == 0 {
		return
	}
	m.tasksModal.sel += delta
	if m.tasksModal.sel < 0 {
		m.tasksModal.sel = 0
	}
	if m.tasksModal.sel >= len(all) {
		m.tasksModal.sel = len(all) - 1
	}
}

func (m *model) tasksModalClick(y int) bool {
	if !m.tasksModal.open {
		return false
	}
	row := y - m.tasksModal.listTop
	if row < 0 || row >= len(m.tasksModal.visibleTaskIdx) {
		return false
	}
	idx := m.tasksModal.visibleTaskIdx[row]
	if idx < 0 {
		return false
	}
	m.tasksModal.sel = idx
	return true
}

func (m *model) handleTasksModalKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "q":
		m.tasksModal.open = false
		return m, nil
	case "ctrl+c":
		m.tasksModal.open = false
		return m, m.handleCtrlC()
	case "up", "k", "ctrl+p":
		m.tasksModalMove(-1)
		return m, nil
	case "down", "j", "ctrl+n":
		m.tasksModalMove(1)
		return m, nil
	case "pgup", "ctrl+u":
		m.tasksModalWheel(-6)
		return m, nil
	case "pgdown", "ctrl+d":
		m.tasksModalWheel(6)
		return m, nil
	case "r":
		return m, tea.Batch(scanBackgroundCmd(m.sessionID, m.subRoles), m.showToast("refreshing tasks…"))
	}
	return m, nil
}

func (m *model) tasksModalView() string {
	bw := min(max(m.width-4, 24), 80)
	if m.width > 0 && bw > m.width {
		bw = m.width
	}
	inner := max(bw-stModalBox.GetHorizontalFrameSize(), 16)

	running, recent := m.modalTaskList()
	all := make([]bgTask, 0, len(running)+len(recent))
	all = append(all, running...)
	all = append(all, recent...)
	if m.tasksModal.sel >= len(all) {
		m.tasksModal.sel = max(len(all)-1, 0)
	}
	if m.tasksModal.sel < 0 {
		m.tasksModal.sel = 0
	}

	var lines []string

	// Header row
	rightBadge := stPanelFaint.Render("0 active")
	if len(running) > 0 {
		rightBadge = stPanelCyan.Bold(true).Render(formatBgSummary(running))
	}
	lines = append(lines, paintPanel(spread(stModalTitle.Render("Background Tasks"), rightBadge, inner), inner))
	lines = append(lines, paintPanel(stPanelFaint.Render(truncateTo("Live subagents & background shells in this session", inner)), inner))
	lines = append(lines, paintPanel(stPanelRule.Render(strings.Repeat("─", inner)), inner))

	// Build content rows and map each row back to its task index (-1 for headers).
	type taskRow struct {
		rendered string
		taskIdx  int
	}
	var rows []taskRow
	selectedRow := 0

	if len(all) == 0 {
		rows = append(rows, taskRow{rendered: paintPanel("", inner), taskIdx: -1})
		rows = append(rows, taskRow{rendered: paintPanel(stPanelDim.Render("No active subagents or background shells in this session."), inner), taskIdx: -1})
		rows = append(rows, taskRow{rendered: paintPanel("", inner), taskIdx: -1})
	} else {
		idx := 0
		if len(running) > 0 {
			rows = append(rows, taskRow{rendered: paintPanel(stPanelCyan.Bold(true).Render("Running"), inner), taskIdx: -1})
			for _, t := range running {
				if idx == m.tasksModal.sel {
					selectedRow = len(rows)
				}
				rows = append(rows, taskRow{rendered: formatTaskModalRow(t, idx == m.tasksModal.sel, inner), taskIdx: idx})
				idx++
			}
		}
		if len(recent) > 0 {
			if len(running) > 0 {
				rows = append(rows, taskRow{rendered: paintPanel("", inner), taskIdx: -1})
			}
			rows = append(rows, taskRow{rendered: paintPanel(stPanelDim.Bold(true).Render("Recent"), inner), taskIdx: -1})
			for _, t := range recent {
				if idx == m.tasksModal.sel {
					selectedRow = len(rows)
				}
				rows = append(rows, taskRow{rendered: formatTaskModalRow(t, idx == m.tasksModal.sel, inner), taskIdx: idx})
				idx++
			}
		}
	}

	// Scroll window keeps selected row visible
	maxRows := min(max(m.bodyHeight()-11, 4), 16)
	if len(all) > 0 {
		if selectedRow < m.tasksModal.scroll {
			m.tasksModal.scroll = selectedRow
		}
		if selectedRow >= m.tasksModal.scroll+maxRows {
			m.tasksModal.scroll = selectedRow - maxRows + 1
		}
	}
	maxScroll := len(rows) - maxRows
	if maxScroll < 0 {
		maxScroll = 0
	}
	if m.tasksModal.scroll > maxScroll {
		m.tasksModal.scroll = maxScroll
	}
	if m.tasksModal.scroll < 0 {
		m.tasksModal.scroll = 0
	}

	end := min(m.tasksModal.scroll+maxRows, len(rows))
	m.tasksModal.visibleTaskIdx = m.tasksModal.visibleTaskIdx[:0]
	for i := m.tasksModal.scroll; i < end; i++ {
		lines = append(lines, rows[i].rendered)
		m.tasksModal.visibleTaskIdx = append(m.tasksModal.visibleTaskIdx, rows[i].taskIdx)
	}

	// Selected task detail footer
	if len(all) > 0 && m.tasksModal.sel >= 0 && m.tasksModal.sel < len(all) {
		sel := all[m.tasksModal.sel]
		lines = append(lines, paintPanel(stPanelRule.Render(strings.Repeat("─", inner)), inner))
		var meta []string
		meta = append(meta, "id: "+shortTaskID(sel.id))
		meta = append(meta, sel.kind)
		meta = append(meta, sel.status)
		if sel.steps > 0 {
			meta = append(meta, fmt.Sprintf("%d %s", sel.steps, plural(sel.steps, "step", "steps")))
		}
		if dur := taskDurationLabel(sel); dur != "" {
			meta = append(meta, dur)
		}
		if sel.logPath != "" {
			meta = append(meta, filepath.Base(sel.logPath))
		}
		lines = append(lines, paintPanel(stPanelDim.Render(truncateTo(strings.Join(meta, " · "), inner)), inner))
	}

	lines = append(lines, paintPanel(stPanelRule.Render(strings.Repeat("─", inner)), inner))
	hint := "↑↓ select · r refresh · esc close"
	if len(all) == 0 {
		hint = "r refresh · esc close"
	} else if inner < 38 {
		hint = "↑↓ · r refresh · esc"
	}
	lines = append(lines, paintPanel(stModalHint.Render(truncateTo(hint, inner)), inner))

	return stModalBox.Render(strings.Join(lines, "\n"))
}

func taskDurationLabel(t bgTask) string {
	if t.status == "running" {
		if !t.started.IsZero() {
			if d := time.Since(t.started); d >= time.Second {
				return shortDur(d)
			}
		}
		return ""
	}
	if !t.started.IsZero() && !t.ended.IsZero() && t.ended.After(t.started) {
		return shortDur(t.ended.Sub(t.started))
	}
	return ""
}

func formatTaskModalRow(t bgTask, selected bool, width int) string {
	var icon string
	var iconStyle = stPanelFaint
	switch t.status {
	case "running":
		icon = spin()
		if t.kind == "subagent" {
			iconStyle = stPanelPurple
		} else {
			iconStyle = stPanelCyan
		}
	case "cancelled":
		icon = "✕"
		iconStyle = stPanelRed
	default:
		icon = "✓"
		iconStyle = stPanelGreen
	}

	kindTag := fmt.Sprintf("[%-8s]", t.kind)
	var metaParts []string
	if t.steps > 0 {
		metaParts = append(metaParts, fmt.Sprintf("%d %s", t.steps, plural(t.steps, "step", "steps")))
	}
	if dur := taskDurationLabel(t); dur != "" {
		metaParts = append(metaParts, dur)
	}
	meta := strings.Join(metaParts, " · ")

	metaW := ansi.StringWidth(meta)
	prefix := "   "
	if selected {
		prefix = " ❯ "
	}
	room := max(width-ansi.StringWidth(prefix)-ansi.StringWidth(icon)-1-len(kindTag)-1-metaW-2, 8)
	label := truncateTo(t.label, room)

	if selected {
		left := prefix + icon + " " + kindTag + " " + label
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

	kindSt := stPanelFaint
	if t.kind == "subagent" && t.status == "running" {
		kindSt = stPanelPurple
	} else if t.status == "running" {
		kindSt = stPanelCyan
	}
	labelSt := stPanelDim
	if t.status == "running" {
		labelSt = stPanelText
	}
	left := prefix + iconStyle.Render(icon) + " " + kindSt.Render(kindTag) + " " + labelSt.Render(label)
	right := ""
	if meta != "" {
		right = stPanelFaint.Render(meta) + " "
	}
	return paintPanel(spread(left, right, width), width)
}
