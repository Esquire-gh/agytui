package ui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"agytui/internal/acp"

	tea "charm.land/bubbletea/v2"
	ansi "github.com/charmbracelet/x/ansi"
)

// Sessions: the picker, and attaching the transcript to a session that already
// exists on the agent side. Loading replays the history as ordinary
// session/update notifications, so the same block builder that draws a live
// turn draws the old ones.

type sessionsMsg struct {
	sessions []acp.SessionSummary
	err      error
}

type attachMsg struct {
	res    acp.SessionResult
	target string
	err    error
}

// attachSettledMsg arrives once the agent has stopped replaying history.
type attachSettledMsg struct{ seq int }

type picker struct {
	open    bool
	loading bool
	err     string
	all     []acp.SessionSummary
	shown   []acp.SessionSummary
	sel     int
	top     int
	filter  string
	allCwds bool
	listTop int // screen row of the first visible item, for clicks
	rows    int
}

const (
	attachSettle = 200 * time.Millisecond
	pickRowsMax  = 12
)

// debugf writes lifecycle notes when AGYTUI_DEBUG is set.
func debugf(format string, args ...any) {
	if os.Getenv("AGYTUI_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "agytui: "+format+"\n", args...)
	}
}

// ---------- commands ----------

func listSessionsCmd(c *acp.Client) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var res acp.ListSessionsResult
		err := c.Call(ctx, "session/list", map[string]any{}, &res)
		debugf("session/list returned %d sessions err=%v", len(res.Sessions), err)
		return sessionsMsg{sessions: res.Sessions, err: err}
	}
}

func attachCmd(c *acp.Client, cwd, id string, fork bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		target := id
		if fork {
			var f acp.SessionResult
			if err := c.Call(ctx, "session/fork", map[string]any{"sessionId": id, "cwd": cwd}, &f); err != nil {
				return attachMsg{target: id, err: err}
			}
			target = f.SessionID
		}
		var res acp.SessionResult
		debugf("attach: loading %s", target)
		err := c.Call(ctx, "session/load", map[string]any{
			"sessionId": target, "cwd": cwd, "mcpServers": []any{},
		}, &res)
		if err == nil && res.SessionID == "" && !fork {
			res.SessionID = target
		}
		debugf("attach: load done id=%s err=%v", res.SessionID, err)
		return attachMsg{res: res, target: target, err: err}
	}
}

func settleAttach(seq int) tea.Cmd {
	return tea.Tick(attachSettle, func(time.Time) tea.Msg { return attachSettledMsg{seq: seq} })
}

// ---------- picker state ----------

func (m *model) openSessions() tea.Cmd {
	if m.busy {
		m.notice("wait for the current turn to finish")
		return nil
	}
	if m.attaching != "" {
		return nil
	}
	m.pick = picker{open: true, loading: true}
	return listSessionsCmd(m.c)
}

func (m *model) closePicker() {
	m.pick = picker{}
}

func (m *model) pickRefresh() {
	p := &m.pick
	q := strings.ToLower(strings.TrimSpace(p.filter))
	var out []acp.SessionSummary
	for _, s := range p.all {
		if !p.allCwds && s.Cwd != m.cwd {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(s.Title+" "+s.SessionID), q) {
			continue
		}
		out = append(out, s)
	}
	p.shown = out
	if p.sel >= len(out) {
		p.sel = max(len(out)-1, 0)
	}
	if p.sel < 0 {
		p.sel = 0
	}
	m.pickScrollTo()
}

func (m *model) pickScrollTo() {
	p := &m.pick
	n := m.pickVisibleRows()
	if p.sel < p.top {
		p.top = p.sel
	}
	if p.sel >= p.top+n {
		p.top = p.sel - n + 1
	}
	if p.top < 0 {
		p.top = 0
	}
	if maxTop := len(p.shown) - n; p.top > maxTop {
		p.top = max(maxTop, 0)
	}
}

func (m *model) pickMove(d int) {
	p := &m.pick
	if len(p.shown) == 0 {
		return
	}
	p.sel = (p.sel + d + len(p.shown)) % len(p.shown)
	m.pickScrollTo()
}

// pickVisibleRows is how many session rows fit in the dialog. The box spends
// nine lines on chrome (border, padding, heading, hint) and the rest is rows.
func (m *model) pickVisibleRows() int {
	chrome := 10
	if m.bodyHeight() < 13 {
		chrome = 9
	}
	room := m.bodyHeight() - chrome
	if room < 1 {
		room = 1
	}
	return min(pickRowsMax, room)
}

// pickSel is the highlighted session, if any.
func (m *model) pickSel() *acp.SessionSummary {
	p := &m.pick
	if p.sel < 0 || p.sel >= len(p.shown) {
		return nil
	}
	s := p.shown[p.sel]
	return &s
}

func (m *model) handlePickKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	p := &m.pick

	switch k {
	case "ctrl+c":
		return m, tea.Quit
	case "esc":
		m.closePicker()
		return m, nil
	case "up":
		m.pickMove(-1)
		return m, nil
	case "down":
		m.pickMove(1)
		return m, nil
	case "pgup":
		m.pickMove(-m.pickVisibleRows())
		return m, nil
	case "pgdown":
		m.pickMove(m.pickVisibleRows())
		return m, nil
	case "tab":
		p.allCwds = !p.allCwds
		m.pickRefresh()
		return m, nil
	case "backspace":
		if p.filter != "" {
			r := []rune(p.filter)
			p.filter = string(r[:len(r)-1])
			m.pickRefresh()
		}
		return m, nil
	case "ctrl+u":
		p.filter = ""
		m.pickRefresh()
		return m, nil
	case "ctrl+n":
		debugf("picker: new session")
		m.closePicker()
		return m, m.newSession()
	case "enter":
		if p.loading || len(p.shown) == 0 {
			return m, nil
		}
		s := p.shown[p.sel]
		debugf("picker: open %s", s.SessionID)
		m.title = s.Title
		return m, m.beginAttach(s.SessionID, false)
	case "ctrl+f":
		if p.loading || len(p.shown) == 0 {
			return m, nil
		}
		s := p.shown[p.sel]
		m.title = s.Title
		return m, m.beginAttach(s.SessionID, true)
	}

	if t := msg.Key().Text; t != "" {
		p.filter += t
		m.pickRefresh()
	}
	return m, nil
}

// pickClick opens the session under a mouse click. It returns false when the
// click was not on a row.
func (m *model) pickClick(y int) bool {
	p := &m.pick
	if !p.open || p.loading || len(p.shown) == 0 {
		return false
	}
	row := y - p.listTop
	if row < 0 || row >= p.rows {
		return false
	}
	i := p.top + row
	if i < 0 || i >= len(p.shown) {
		return false
	}
	p.sel = i
	return true
}

func (m *model) pickWheel(d int) {
	m.pickMove(d)
}

// ---------- attaching ----------

// beginAttach starts a load (or a fork, then a load) and marks the model as
// capturing, so the replayed history lands in a buffer instead of the current
// transcript.
func (m *model) beginAttach(id string, fork bool) tea.Cmd {
	if m.busy {
		m.notice("wait for the current turn to finish")
		return nil
	}
	if m.attaching != "" {
		return nil
	}
	m.closePicker()
	m.focusMode = false
	m.focusKey = ""
	m.attaching = id
	m.attachSeq = 0
	m.attachRes = nil
	m.attachFork = fork
	m.replay = nil
	m.input.Placeholder = ""
	debugf("attach start %s fork=%v", id, fork)
	return attachCmd(m.c, m.cwd, id, fork)
}

// newSession starts a fresh session and clears the transcript.
func (m *model) newSession() tea.Cmd {
	c := m.c
	cwd := m.cwd
	return func() tea.Msg {
		var res acp.SessionResult
		err := c.Call(context.Background(), "session/new", map[string]any{
			"cwd": cwd, "mcpServers": []any{},
		}, &res)
		if err == nil && res.SessionID == "" {
			err = fmt.Errorf("session/new returned no session id")
		}
		return newSessionMsg{res: res, err: err}
	}
}

// finishAttach installs the replayed history as the transcript.
func (m *model) finishAttach() {
	res := m.attachRes
	if res == nil {
		return
	}

	m.blocks = nil
	m.groups = map[string]bool{}
	m.commands = nil
	m.used, m.size = 0, 0
	m.cost = ""
	for _, u := range m.replay {
		m.applyUpdate(u)
	}
	m.finalizeText()

	m.sessionID = res.SessionID
	if res.Modes != nil {
		m.modes = res.Modes.AvailableModes
		m.mode = res.Modes.CurrentModeID
	}
	if len(res.ConfigOptions) > 0 {
		m.cfg = res.ConfigOptions
	}
	if t := res.Tier(); t != "" {
		m.tier = t
	}
	m.refreshConfigValues()

	turns := 0
	for _, b := range m.blocks {
		if b.kind == bkUser {
			turns++
		}
	}
	m.replay = nil
	m.attaching = ""
	m.attachRes = nil
	m.attachSeq = 0
	m.follow = true
	m.input.Placeholder = "Ask antigravity anything…  (/ for commands)"

	verb := "resumed"
	if m.attachFork {
		verb = "forked"
	}
	m.attachFork = false
	debugf("attach: installed %d blocks", len(m.blocks))
	m.notice(fmt.Sprintf("%s %s · %d %s · %s",
		verb, shortID(m.sessionID), turns, plural(turns, "turn", "turns"), m.cfgName("model")))
}

// ---------- picker view ----------

func (m *model) pickerView() string {
	p := &m.pick
	bw := min(max(m.width-6, 30), 86)
	inner := bw - 4

	var b strings.Builder

	head := stBoldAcc.Render("sessions")
	right := ""
	if p.loading {
		right = stFaint.Render("loading…")
	} else if len(p.all) > 0 {
		right = stFaint.Render(fmt.Sprintf("%d of %d", len(p.shown), len(p.all)))
	}
	b.WriteString(spread(head, right, inner) + "\n")

	where := m.cwd
	if p.allCwds {
		where = "all folders"
	} else {
		where = shortPath(where, inner-12)
	}
	b.WriteString(stFaint.Render(where) + "\n")
	if p.filter != "" {
		b.WriteString(stDim.Render("filter ") + stText.Render(p.filter) + "\n")
	} else {
		b.WriteString(stFaint.Render("type to filter") + "\n")
	}

	rows := m.pickVisibleRows()
	p.rows = rows
	compact := m.bodyHeight() < 13

	if p.err != "" {
		b.WriteString("\n" + stRed.Render(truncateTo(p.err, inner)))
	} else if p.loading {
		b.WriteString("\n" + stDim.Render(spin()+" reading session list"))
	} else if len(p.shown) == 0 {
		if p.filter != "" {
			b.WriteString("\n" + stDim.Render("no session matches "+p.filter))
		} else {
			b.WriteString("\n" + stDim.Render("no sessions in this folder yet"))
		}
	} else {
		for i := 0; i < rows; i++ {
			idx := p.top + i
			if idx >= len(p.shown) {
				break
			}
			b.WriteString("\n" + m.pickRow(p.shown[idx], idx == p.sel, inner))
		}
	}

	hint := pickHint(inner, p.allCwds, len(p.all) > 0)
	if compact {
		b.WriteString("\n" + stModalHint.Render(hint))
	} else {
		b.WriteString("\n\n" + stModalHint.Render(hint))
	}

	return stModalBox.Render(strings.TrimRight(b.String(), "\n"))
}

// pickHint is the longest hint line that fits the dialog.
func pickHint(width int, allCwds, haveAll bool) string {
	folder := "tab all folders"
	if allCwds {
		folder = "tab this folder"
	}
	if !haveAll && !allCwds {
		folder = ""
	}
	full := "↑↓ move · enter open · ^f fork · ^n new · esc close"
	if folder != "" {
		full = "↑↓ move · enter open · ^f fork · ^n new · " + folder + " · esc close"
	}
	for _, h := range []string{full, "↑↓ move · enter open · ^f fork · ^n new · esc", "↑↓ · enter open · ^f fork · ^n new", "↑↓ · enter · ^f · ^n · esc"} {
		if ansi.StringWidth(h) <= width {
			return h
		}
	}
	return "↑↓ · enter · esc"
}

func (m *model) pickRow(s acp.SessionSummary, selected bool, width int) string {
	title := strings.TrimSpace(s.Title)
	if title == "" {
		title = "(untitled)"
	}
	meta := relTime(s.UpdatedAt) + "  " + shortID(s.SessionID)
	if s.Cwd != m.cwd {
		meta = "↪ " + meta
	}
	room := width - ansi.StringWidth(meta) - 4
	if room < 8 {
		room = 8
	}
	title = truncateTo(title, room)
	if selected {
		line := "❯ " + title
		pad := width - ansi.StringWidth(line) - ansi.StringWidth(meta) - 1
		if pad < 1 {
			pad = 1
		}
		return stSelected.Render(line + strings.Repeat(" ", pad) + meta)
	}
	gap := width - 2 - ansi.StringWidth(title) - ansi.StringWidth(meta)
	if gap < 1 {
		gap = 1
	}
	return stDim.Render("  "+title) + strings.Repeat(" ", gap) + stFaint.Render(meta)
}

// ---------- helpers ----------

func relTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
	return t.Local().Format("Jan 2")
}

func shortPath(p string, max int) string {
	if ansi.StringWidth(p) <= max || max < 8 {
		return p
	}
	r := []rune(p)
	if len(r) <= max {
		return p
	}
	return "…" + string(r[len(r)-max+1:])
}

func truncateTo(s string, width int) string {
	if width <= 0 {
		return ""
	}
	return ansi.Truncate(s, width, "…")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
