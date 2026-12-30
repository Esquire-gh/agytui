package ui

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/Esquire-gh/agytui/internal/acp"

	tea "charm.land/bubbletea/v2"
	ansi "github.com/charmbracelet/x/ansi"
)

// Sessions: instant cached picker, background prefetch, and attaching the
// transcript to a session that already exists on the agent side. Loading
// replays the history as ordinary session/update notifications, so the same
// block builder that draws a live turn draws the old ones.

type sessionsMsg struct {
	scope    string // "cwd" or "all"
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

type sessionCache struct {
	cwd         []acp.SessionSummary
	cwdReady    bool
	cwdFetching bool
	all         []acp.SessionSummary
	allReady    bool
	allFetching bool
}

type picker struct {
	open       bool
	loading    bool
	refreshing bool
	err        string
	all        []acp.SessionSummary
	shown      []acp.SessionSummary
	sel        int
	top        int
	filter     string
	allCwds    bool
	listTop    int // screen row of the first visible item, for clicks
	rows       int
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

func listSessionsCmd(c *acp.Client, cwd string) tea.Cmd {
	scope := "all"
	if cwd != "" {
		scope = "cwd"
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		sessions, err := c.ListAllSessions(ctx, cwd)
		debugf("session/list scope=%s returned %d sessions err=%v", scope, len(sessions), err)
		return sessionsMsg{scope: scope, sessions: sessions, err: err}
	}
}

func (m *model) prefetchSessions(scope string) tea.Cmd {
	if m.c == nil {
		return nil
	}
	if scope == "cwd" {
		if m.scache.cwdFetching {
			return nil
		}
		m.scache.cwdFetching = true
		return listSessionsCmd(m.c, m.cwd)
	}
	if m.scache.allFetching {
		return nil
	}
	m.scache.allFetching = true
	return listSessionsCmd(m.c, "")
}

func sortSessions(list []acp.SessionSummary) []acp.SessionSummary {
	out := make([]acp.SessionSummary, len(list))
	copy(out, list)
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out
}

func (m *model) applySessionsMsg(msg sessionsMsg) tea.Cmd {
	if msg.scope == "cwd" {
		m.scache.cwdFetching = false
	} else {
		m.scache.allFetching = false
	}

	if msg.err != nil {
		if m.pick.open && len(m.pick.all) == 0 {
			m.pick.loading = false
			m.pick.refreshing = false
			m.pick.err = msg.err.Error()
		} else {
			m.pick.refreshing = false
		}
		return nil
	}

	sorted := sortSessions(msg.sessions)
	var nextCmd tea.Cmd

	if msg.scope == "cwd" {
		m.scache.cwd = sorted
		m.scache.cwdReady = true
		// Warm the all-folders cache silently after cwd finishes so Tab is instant too.
		if !m.scache.allReady && !m.scache.allFetching {
			nextCmd = m.prefetchSessions("all")
		}
	} else {
		m.scache.all = sorted
		m.scache.allReady = true
		var inCwd []acp.SessionSummary
		for _, s := range sorted {
			if s.Cwd == m.cwd {
				inCwd = append(inCwd, s)
			}
		}
		m.scache.cwd = inCwd
		m.scache.cwdReady = true
	}

	var cmds []tea.Cmd
	if nextCmd != nil {
		cmds = append(cmds, nextCmd)
	}
	// Backfill session title (e.g. after --resume or async auto-naming) and
	// re-emit OSC 7501 so Herdr/Atuin Threads match and name the tab right away.
	if m.title == "" && m.sessionID != "" {
		for _, s := range sorted {
			if s.SessionID == m.sessionID && s.Title != "" {
				m.title = s.Title
				if cmd := m.reportCurrentStatus(); cmd != nil {
					cmds = append(cmds, cmd)
				}
				break
			}
		}
	}

	if m.pick.open {
		m.pick.err = ""
		m.syncPickerFromCache()
		m.pickRefresh()
	}
	return tea.Batch(cmds...)
}

func (m *model) syncPickerFromCache() {
	if m.scache.allReady {
		m.pick.all = m.scache.all
		m.pick.loading = false
		m.pick.refreshing = m.scache.allFetching || m.scache.cwdFetching
		return
	}
	if m.scache.cwdReady {
		m.pick.all = m.scache.cwd
		if m.pick.allCwds {
			m.pick.loading = m.scache.allFetching && len(m.pick.all) == 0
			m.pick.refreshing = m.scache.allFetching
		} else {
			m.pick.loading = false
			m.pick.refreshing = m.scache.cwdFetching
		}
		return
	}
	m.pick.loading = m.scache.cwdFetching || m.scache.allFetching
	m.pick.refreshing = false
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
		return m.showToast("wait for the current turn to finish")
	}
	if m.attaching != "" {
		return nil
	}
	m.closeModals()
	m.pick = picker{open: true}

	// Instant path: render cached sessions immediately and refresh in background.
	if m.scache.allReady || m.scache.cwdReady {
		m.syncPickerFromCache()
		m.pickRefresh()
		refresh := m.prefetchSessions("cwd")
		if refresh != nil {
			m.pick.refreshing = true
		}
		return refresh
	}

	// Cold path (opened right after launch before startup prefetch finished).
	m.pick.loading = true
	var cmds []tea.Cmd
	if cmd := m.prefetchSessions("cwd"); cmd != nil {
		cmds = append(cmds, cmd)
	}
	cmds = append(cmds, tick())
	return tea.Batch(cmds...)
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
		if q != "" && !strings.Contains(strings.ToLower(s.Title+" "+s.SessionID+" "+s.Cwd), q) {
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

// pickVisibleRows is how many session rows fit in the dialog.
func (m *model) pickVisibleRows() int {
	chrome := 10
	if m.bodyHeight() < 14 {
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
		m.closePicker()
		return m, m.handleCtrlC()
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
		var cmd tea.Cmd
		if p.allCwds && !m.scache.allReady && m.c != nil {
			cmd = m.prefetchSessions("all")
			p.refreshing = true
			if len(p.all) == 0 {
				p.loading = true
			}
		}
		m.pickRefresh()
		return m, cmd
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
	case "ctrl+r":
		scope := "cwd"
		if p.allCwds {
			scope = "all"
		}
		p.refreshing = true
		return m, m.prefetchSessions(scope)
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

// pickClick selects the session under a mouse click. Returns false if outside rows.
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
		return m.showToast("wait for the current turn to finish")
	}
	if m.attaching != "" {
		return nil
	}
	m.closeModals()
	m.closePicker()
	m.attaching = id
	m.attachSeq = 0
	m.attachRes = nil
	m.attachFork = fork
	m.replay = nil
	m.input.Placeholder = ""
	debugf("attach start %s fork=%v", id, fork)
	return tea.Batch(tick(), attachCmd(m.c, m.cwd, id, fork))
}

// newSession starts a fresh session and clears the transcript.
func (m *model) newSession() tea.Cmd {
	c := m.c
	cwd := m.cwd
	prevID := m.sessionID
	canClose := m.agentCaps.SupportsClose()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if canClose && prevID != "" {
			c.CloseSession(ctx, prevID)
		}
		var res acp.SessionResult
		err := c.Call(ctx, "session/new", map[string]any{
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
	m.turnUsage = nil
	m.busy = false
	m.cancelling = false
	m.lastBgCancelEsc = time.Time{}
	m.lastStreamAt = time.Time{}
	m.turnSeq++
	m.inFlight = map[int]queuedPrompt{}
	m.queue = nil
	m.attachments = nil
	if m.btw.parentID != "" && m.btw.parentID != res.SessionID {
		m.closeBtwSession()
	}
	m.bgTasks = nil
	m.subRoles = nil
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
	m.input.Placeholder = defaultPlaceholder

	verb := "resumed"
	if m.attachFork {
		verb = "forked"
	}
	m.attachFork = false
	debugf("attach: installed %d blocks", len(m.blocks))
	m.notice(fmt.Sprintf("%s %s · %d %s · %s",
		verb, shortID(m.sessionID), turns, plural(turns, "turn", "turns"), m.cfgName("model")))
}

// ---------- picker view (OpenCode DialogSelect style) ----------

func (m *model) pickerView() string {
	p := &m.pick
	bw := min(max(m.width-4, 24), 84)
	frameW := stModalBox.GetHorizontalFrameSize()
	inner := max(bw-frameW, 16)

	var lines []string

	// Header row: title left, status + esc right
	head := stModalTitle.Render("Sessions")
	right := stModalHint.Render("esc")
	if p.loading {
		right = stPanelAccent.Render(spin()+" loading") + stPanelFaint.Render("  esc")
	} else if p.refreshing {
		right = stPanelFaint.Render("updating…  esc")
	}
	lines = append(lines, paintPanel(spread(head, right, inner), inner))

	// Scope + count row
	where := shortPath(m.cwd, max(inner-16, 8))
	if p.allCwds {
		where = "all folders"
	}
	countTxt := ""
	if !p.loading {
		if len(p.all) > 0 {
			countTxt = fmt.Sprintf("%d/%d", len(p.shown), len(p.all))
		} else {
			countTxt = "0"
		}
	}
	scopeLine := spread(stPanelFaint.Render(where), stPanelFaint.Render(countTxt), inner)
	lines = append(lines, paintPanel(scopeLine, inner))

	// Search input line
	var searchLine string
	if p.filter != "" {
		q := truncateTo(p.filter, max(inner-4, 6))
		searchLine = stPanelAccent.Render("❯ ") + stPanelText.Render(q) + stPanelAccent.Render("█")
	} else {
		searchLine = stPanelAccent.Render("❯ ") + stPanelFaint.Render("Search sessions…")
	}
	lines = append(lines, paintPanel(searchLine, inner))

	// Subtle hairline separator
	lines = append(lines, paintPanel(stPanelRule.Render(strings.Repeat("─", inner)), inner))

	rows := m.pickVisibleRows()
	p.rows = rows
	compact := m.bodyHeight() < 14

	// Session rows (starts right after the 4 header lines + 2 box top lines = offset 6)
	switch {
	case p.err != "":
		lines = append(lines, paintPanel(stPanelRed.Render(truncateTo(p.err, inner)), inner))
	case p.loading:
		lines = append(lines, paintPanel(stPanelDim.Render(spin()+" loading sessions…"), inner))
	case len(p.shown) == 0:
		if p.filter != "" {
			lines = append(lines, paintPanel(stPanelDim.Render(truncateTo("No matches for \""+p.filter+"\"", inner)), inner))
		} else {
			lines = append(lines, paintPanel(stPanelDim.Render("No sessions in this folder yet"), inner))
		}
	default:
		for i := 0; i < rows; i++ {
			idx := p.top + i
			if idx >= len(p.shown) {
				break
			}
			lines = append(lines, m.pickRow(p.shown[idx], idx == p.sel, inner))
		}
	}

	if !compact {
		lines = append(lines, paintPanel(stPanelRule.Render(strings.Repeat("─", inner)), inner))
	}
	hint := pickHint(inner, p.allCwds, len(p.all) > 0 || m.scache.allReady)
	lines = append(lines, paintPanel(stModalHint.Render(hint), inner))

	return stModalBox.Render(strings.Join(lines, "\n"))
}

// pickHint is the longest hint line that fits the dialog.
func pickHint(width int, allCwds, haveAll bool) string {
	folder := "tab all folders"
	if allCwds {
		folder = "tab this folder"
	}
	full := "↑↓ move · enter open · ^f fork · ^n new · " + folder
	if !haveAll && !allCwds {
		full = "↑↓ move · enter open · ^f fork · ^n new · tab all"
	}
	for _, h := range []string{full, "↑↓ move · enter open · ^f fork · ^n new · tab", "↑↓ · enter open · ^f fork · ^n new", "↑↓ · enter · ^f · ^n · esc"} {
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
	prefix := "  "
	if s.SessionID == m.sessionID {
		prefix = "● "
	}
	if selected {
		prefix = "❯ "
	}
	metaW := ansi.StringWidth(meta)
	room := width - metaW - 4
	if room < 6 {
		room = 6
	}
	title = truncateTo(title, room)

	if selected {
		left := " " + prefix + title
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

	leftStyle := stPanelText
	if s.SessionID != m.sessionID {
		leftStyle = stPanelDim
	}
	dot := stPanelFaint.Render(prefix)
	if s.SessionID == m.sessionID {
		dot = stPanelAccent.Render("● ")
	}
	left := " " + dot + leftStyle.Render(title)
	pad := width - ansi.StringWidth(left) - metaW - 1
	if pad < 1 {
		pad = 1
	}
	return paintPanel(left+strings.Repeat(" ", pad)+stPanelFaint.Render(meta)+" ", width)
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

func shortPath(p string, maxW int) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(p, home) {
		p = "~" + strings.TrimPrefix(p, home)
	}
	if ansi.StringWidth(p) <= maxW || maxW < 8 {
		return p
	}
	r := []rune(p)
	if len(r) <= maxW {
		return p
	}
	return "…" + string(r[len(r)-maxW+1:])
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
