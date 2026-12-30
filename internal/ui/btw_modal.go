package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Esquire-gh/agytui/internal/acp"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	ansi "github.com/charmbracelet/x/ansi"
)

const btwSideInstruction = `<side_question>
You are answering a side question (/btw) forked from the user's main conversation.
Answer concisely and directly. You may read files, search the workspace, and run read-only lookups to verify facts, but do NOT edit files, modify workspace or external state, launch subagents/workflows, or schedule background tasks unless the user explicitly asks you to.
</side_question>

`

type btwForkDoneMsg struct {
	seq       int
	sessionID string
	parentID  string
	err       error
}

type btwTurnDoneMsg struct {
	seq     int
	started time.Time
	res     acp.PromptResult
	err     error
}

type btwModal struct {
	open       bool
	sessionID  string
	parentID   string
	seq        int
	forking    bool
	busy       bool
	cancelling bool
	prompted   bool
	turnStart  time.Time
	blocks     []*block
	queue      []string
	used, size int
	scroll     int
	follow     bool
	input      textarea.Model
}

// Hookable ACP operations for deterministic unit tests.
var (
	btwForkFn = func(ctx context.Context, c *acp.Client, parentID, cwd string) (string, error) {
		if c == nil {
			return "", fmt.Errorf("no active ACP client")
		}
		var sess acp.SessionResult
		if parentID != "" {
			err := c.Call(ctx, "session/fork", map[string]any{
				"sessionId":  parentID,
				"cwd":        cwd,
				"mcpServers": []any{},
			}, &sess)
			if err == nil && sess.SessionID != "" {
				return sess.SessionID, nil
			}
		}
		// Fallback to a fresh session if session/fork isn't supported.
		if err := c.Call(ctx, "session/new", map[string]any{
			"cwd":        cwd,
			"mcpServers": []any{},
		}, &sess); err != nil {
			return "", err
		}
		if sess.SessionID == "" {
			return "", fmt.Errorf("agent returned empty sessionId for /btw")
		}
		return sess.SessionID, nil
	}
	btwPromptFn = func(ctx context.Context, c *acp.Client, sessionID, text string) (acp.PromptResult, error) {
		var res acp.PromptResult
		if c == nil {
			return res, fmt.Errorf("no active ACP client")
		}
		err := c.Call(ctx, "session/prompt", map[string]any{
			"sessionId": sessionID,
			"prompt":    []map[string]any{{"type": "text", "text": text}},
		}, &res)
		return res, err
	}
	btwCancelFn = func(c *acp.Client, sessionID string) {
		if c != nil && sessionID != "" {
			c.Notify("session/cancel", map[string]any{"sessionId": sessionID})
		}
	}
	btwCloseFn = func(c *acp.Client, sessionID string) {
		if c == nil || sessionID == "" {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			c.CloseSession(ctx, sessionID)
		}()
	}
)

func newBtwModal() btwModal {
	ta := textarea.New()
	ta.Placeholder = "Ask a side question or follow-up…"
	ta.ShowLineNumbers = false
	ta.CharLimit = 0
	ta.DynamicHeight = true
	ta.MinHeight = 1
	ta.MaxHeight = 3
	ta.MaxContentHeight = 2000
	ta.EndOfBufferCharacter = ' '
	ta.SetVirtualCursor(true)
	ta.SetHeight(1)
	ta.SetPromptFunc(2, func(info textarea.PromptInfo) string {
		if info.LineNumber == 0 {
			return "❯ "
		}
		return "  "
	})

	km := textarea.DefaultKeyMap()
	km.InsertNewline = key.NewBinding(
		key.WithKeys("shift+enter", "alt+enter", "ctrl+j"),
		key.WithHelp("shift+enter", "newline"),
	)
	ta.KeyMap = km

	st := ta.Styles()
	st.Focused.Base = lipgloss.NewStyle().Background(colPanel)
	st.Focused.CursorLine = lipgloss.NewStyle().Foreground(colText).Background(colPanel)
	st.Focused.Prompt = lipgloss.NewStyle().Foreground(colCyan).Background(colPanel).Bold(true)
	st.Focused.Placeholder = lipgloss.NewStyle().Foreground(colFaint).Background(colPanel)
	st.Focused.Text = lipgloss.NewStyle().Foreground(colText).Background(colPanel)
	st.Focused.EndOfBuffer = lipgloss.NewStyle().Foreground(colPanel).Background(colPanel)
	st.Focused.Selection = stSelection
	st.Blurred = st.Focused
	st.Cursor.Color = colCyan
	ta.SetStyles(st)

	return btwModal{
		follow: true,
		input:  ta,
	}
}

// focusBtw moves textarea focus from the main composer into the /btw drawer and
// returns the /btw cursor's blink command so its cursor is visible and blinking.
func (m *model) focusBtw() tea.Cmd {
	m.input.Blur()
	m.btw.open = true
	m.btw.follow = true
	return m.btw.input.Focus()
}

// focusMain returns textarea focus from the /btw drawer back to the main
// composer and returns the main cursor's blink command so the main cursor is
// immediately visible, focused, and blinking.
func (m *model) focusMain() tea.Cmd {
	m.btw.open = false
	m.btw.input.Blur()
	m.focusMode = false
	m.focusKey = ""
	return m.input.Focus()
}

func (b *btwModal) hasActivity() bool {
	return b.forking || b.busy || len(b.blocks) > 0 || b.sessionID != ""
}

func (b *btwModal) turnCount() int {
	n := 0
	for _, blk := range b.blocks {
		if blk.kind == bkUser {
			n++
		}
	}
	return n
}

func (b *btwModal) lastQuestion() string {
	for i := len(b.blocks) - 1; i >= 0; i-- {
		if b.blocks[i].kind == bkUser && strings.TrimSpace(b.blocks[i].text) != "" {
			return b.blocks[i].text
		}
	}
	return ""
}

func (b *btwModal) lastAnswer() string {
	for i := len(b.blocks) - 1; i >= 0; i-- {
		if b.blocks[i].kind == bkText && strings.TrimSpace(b.blocks[i].text) != "" {
			return b.blocks[i].text
		}
	}
	return ""
}

func (m *model) closeBtwSession() {
	if m.btw.sessionID != "" {
		if m.btw.busy {
			btwCancelFn(m.c, m.btw.sessionID)
		}
		btwCloseFn(m.c, m.btw.sessionID)
	}
	nextSeq := m.btw.seq + 1
	m.btw = newBtwModal()
	m.btw.seq = nextSeq
}

// handleBtwCommand handles `/btw [question]`, `/btw new [question]`, and `/btw close|clear|reset`.
func (m *model) handleBtwCommand(arg string) tea.Cmd {
	arg = strings.TrimSpace(arg)
	low := strings.ToLower(arg)

	switch {
	case low == "close" || low == "clear" || low == "reset" || low == "discard":
		if !m.btw.hasActivity() {
			return m.showToast("no active /btw session")
		}
		m.closeBtwSession()
		return tea.Batch(m.focusMain(), m.showToast("✓ closed /btw side session"))
	case low == "new" || strings.HasPrefix(low, "new "):
		q := strings.TrimSpace(arg[3:])
		m.closeBtwSession()
		m.closeModals()
		focusCmd := m.focusBtw()
		if q != "" {
			return tea.Batch(focusCmd, m.submitBtwQuestion(q))
		}
		return tea.Batch(focusCmd, m.showToast("✦ started fresh /btw session"))
	}

	// If the main session changed since the last /btw fork, reset the stale fork.
	if m.btw.parentID != "" && m.btw.parentID != m.sessionID {
		m.closeBtwSession()
	}

	m.closeModals()
	focusCmd := m.focusBtw()
	if arg != "" {
		return tea.Batch(focusCmd, m.submitBtwQuestion(arg))
	}
	return focusCmd
}

// submitBtwQuestion sends a question (or follow-up) inside the /btw session.
// On the first question, it forks the main session asynchronously (even while
// the main session is busy) and dispatches the prompt once the fork is ready.
func (m *model) submitBtwQuestion(text string) tea.Cmd {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if m.btw.busy || m.btw.forking {
		m.btw.queue = append(m.btw.queue, text)
		m.btw.follow = true
		return tick()
	}

	// If we already have a live forked session for the current parent, send
	// the follow-up directly in the same session!
	if m.btw.sessionID != "" && m.btw.parentID == m.sessionID {
		return m.dispatchBtwPrompt(text)
	}

	// Fork from the current main session first, then send this question.
	m.btw.forking = true
	m.btw.parentID = m.sessionID
	m.btw.queue = append([]string{text}, m.btw.queue...)
	m.btw.follow = true
	m.btw.input.Placeholder = "Forking session… (enter queues follow-up)"

	seq := m.btw.seq
	c := m.c
	parentID := m.sessionID
	cwd := m.cwd
	return tea.Batch(tick(), func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		sid, err := btwForkFn(ctx, c, parentID, cwd)
		return btwForkDoneMsg{
			seq:       seq,
			sessionID: sid,
			parentID:  parentID,
			err:       err,
		}
	})
}

func (m *model) dispatchBtwPrompt(text string) tea.Cmd {
	m.btw.blocks = append(m.btw.blocks, &block{kind: bkUser, text: text})
	m.btw.busy = true
	m.btw.cancelling = false
	m.btw.turnStart = time.Now()
	m.btw.follow = true
	m.btw.input.Placeholder = "Type a follow-up to queue…"

	wireText := text
	if !m.btw.prompted {
		m.btw.prompted = true
		wireText = btwSideInstruction + text
	}

	seq := m.btw.seq
	c := m.c
	sid := m.btw.sessionID
	start := m.btw.turnStart
	return tea.Batch(tick(), func() tea.Msg {
		res, err := btwPromptFn(context.Background(), c, sid, wireText)
		return btwTurnDoneMsg{
			seq:     seq,
			started: start,
			res:     res,
			err:     err,
		}
	})
}

func (m *model) applyBtwForkDone(msg btwForkDoneMsg) tea.Cmd {
	if msg.seq != m.btw.seq {
		// Stale fork from an already-closed /btw session: clean it up quietly.
		if msg.sessionID != "" {
			btwCloseFn(m.c, msg.sessionID)
		}
		return nil
	}
	m.btw.forking = false
	if msg.err != nil {
		m.btw.queue = nil
		m.btw.input.Placeholder = "Ask a side question or follow-up…"
		m.btw.blocks = append(m.btw.blocks, &block{kind: bkError, text: "could not start /btw fork: " + msg.err.Error()})
		m.btw.follow = true
		return nil
	}
	m.btw.sessionID = msg.sessionID
	m.btw.parentID = msg.parentID
	if len(m.btw.queue) > 0 {
		next := m.btw.queue[0]
		m.btw.queue = m.btw.queue[1:]
		return m.dispatchBtwPrompt(next)
	}
	m.btw.input.Placeholder = "Ask a side question or follow-up…"
	return nil
}

func (m *model) applyBtwTurnDone(msg btwTurnDoneMsg) tea.Cmd {
	if msg.seq != m.btw.seq {
		return nil
	}
	m.btw.busy = false
	m.btw.cancelling = false
	m.btw.input.Placeholder = "Ask a follow-up…"
	now := time.Now()
	for _, b := range m.btw.blocks {
		if b.kind == bkText || b.kind == bkThought || b.kind == bkUser {
			b.streaming = false
		}
		if b.kind == bkTool && (b.status == "in_progress" || b.status == "pending") {
			b.status = "completed"
			if b.ended.IsZero() {
				b.ended = now
			}
		}
	}
	cancelled := msg.res.StopReason == "cancelled" || (msg.err != nil && strings.Contains(strings.ToLower(msg.err.Error()), "cancel"))
	if msg.err != nil && !cancelled {
		m.btw.blocks = append(m.btw.blocks, &block{kind: bkError, text: msg.err.Error()})
	} else if cancelled {
		m.btw.blocks = append(m.btw.blocks, &block{kind: bkNotice, text: "side question stopped"})
	}
	m.btw.follow = true

	if !cancelled && msg.err == nil && len(m.btw.queue) > 0 {
		next := m.btw.queue[0]
		m.btw.queue = m.btw.queue[1:]
		return m.dispatchBtwPrompt(next)
	}
	return nil
}

func (m *model) applyBtwUpdate(u acp.Update) {
	switch u.SessionUpdate {
	case "agent_message_chunk":
		if t := u.Text(); t != "" {
			b := m.btwTextBlock(bkText)
			b.text += t
		}
	case "agent_thought_chunk":
		if t := u.Text(); t != "" {
			b := m.btwTextBlock(bkThought)
			if b.started.IsZero() {
				b.started = time.Now()
			}
			b.text += t
		}
	case "tool_call":
		b := m.btwToolBlock(u.ToolCallID)
		if u.Title != "" {
			b.title = u.Title
		}
		if u.Name != "" {
			b.toolName = u.Name
		}
		if u.Kind != "" {
			b.toolKind = u.Kind
		}
		if u.Status != "" {
			b.status = u.Status
		}
		if b.status == "" {
			b.status = "in_progress"
		}
		if s := summarizeToolArgs(u, m.cwd); s != "" {
			b.argsSummary = s
		}
	case "tool_call_update":
		b := m.btwToolBlock(u.ToolCallID)
		if u.Title != "" {
			b.title = u.Title
		}
		if u.Name != "" {
			b.toolName = u.Name
		}
		if u.Kind != "" {
			b.toolKind = u.Kind
		}
		if u.Status != "" {
			b.status = u.Status
			if u.Status == "completed" || u.Status == "failed" {
				b.ended = time.Now()
			}
		}
		if s := summarizeToolArgs(u, m.cwd); s != "" && b.argsSummary == "" {
			b.argsSummary = s
		}
	case "usage_update":
		if u.Used > 0 || u.Size > 0 {
			m.btw.used, m.btw.size = u.Used, u.Size
		}
	}
}

func (m *model) btwTextBlock(kind blockKind) *block {
	for i := len(m.btw.blocks) - 1; i >= 0; i-- {
		b := m.btw.blocks[i]
		if b.kind == kind && b.streaming {
			return b
		}
		break
	}
	b := &block{kind: kind, streaming: true}
	m.btw.blocks = append(m.btw.blocks, b)
	return b
}

func (m *model) btwToolBlock(id string) *block {
	if id != "" {
		for i := len(m.btw.blocks) - 1; i >= 0; i-- {
			if m.btw.blocks[i].kind == bkTool && m.btw.blocks[i].id == id {
				return m.btw.blocks[i]
			}
		}
	}
	b := &block{kind: bkTool, id: id, started: time.Now(), status: "in_progress"}
	m.btw.blocks = append(m.btw.blocks, b)
	return b
}

func (m *model) btwModalScroll(delta int) {
	if delta < 0 {
		m.btw.follow = false
	}
	m.btw.scroll += delta
	if m.btw.scroll < 0 {
		m.btw.scroll = 0
	}
}

func (m *model) cancelBtwTurn() {
	if !m.btw.busy || m.btw.cancelling {
		return
	}
	m.btw.cancelling = true
	m.btw.queue = nil
	btwCancelFn(m.c, m.btw.sessionID)
}

func (m *model) handleBtwModalKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	switch k {
	case "esc":
		return m, m.focusMain()

	case "ctrl+c":
		if m.btw.busy {
			m.cancelBtwTurn()
			return m, m.showToast("stopping /btw…")
		}
		return m, tea.Batch(m.focusMain(), m.handleCtrlC())

	case "ctrl+w":
		m.closeBtwSession()
		return m, tea.Batch(m.focusMain(), m.showToast("✓ closed /btw side session"))

	case "ctrl+n":
		m.closeBtwSession()
		return m, tea.Batch(m.focusBtw(), m.showToast("✦ fresh /btw fork ready"))

	case "ctrl+y", "cmd+c", "super+c":
		if m.btw.input.HasSelection() {
			return m, m.copyWithToast(m.btw.input.SelectedText(), "copied")
		}
		if ans := m.btw.lastAnswer(); ans != "" {
			return m, m.copyWithToast(ans, "copied /btw answer")
		}
		return m, m.showToast("no /btw answer to copy yet")

	case "pgup", "ctrl+u":
		m.btwModalScroll(-8)
		return m, nil

	case "pgdown", "ctrl+d":
		m.btwModalScroll(8)
		return m, nil

	case "enter":
		v := m.btw.input.Value()
		if strings.HasSuffix(v, "\\") && m.btw.input.Line() == m.btw.input.LineCount()-1 {
			m.btw.input.SetValue(v[:len(v)-1] + "\n")
			m.btw.input.MoveToEnd()
			return m, nil
		}
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return m, nil
		}
		m.btw.input.Reset()
		m.btw.input.SetHeight(1)

		low := strings.ToLower(trimmed)
		switch {
		case low == "/close" || low == "/clear" || low == "/reset" || low == "/discard":
			m.closeBtwSession()
			return m, tea.Batch(m.focusMain(), m.showToast("✓ closed /btw side session"))
		case low == "/new" || strings.HasPrefix(low, "/new "):
			q := strings.TrimSpace(trimmed[4:])
			m.closeBtwSession()
			focusCmd := m.focusBtw()
			if q != "" {
				return m, tea.Batch(focusCmd, m.submitBtwQuestion(q))
			}
			return m, tea.Batch(focusCmd, m.showToast("✦ fresh /btw fork ready"))
		case low == "/btw" || low == "/hide" || low == "/minimize":
			return m, m.focusMain()
		}
		return m, m.submitBtwQuestion(trimmed)
	}

	var cmd tea.Cmd
	m.btw.input, cmd = m.btw.input.Update(msg)
	return m, cmd
}

// ---------- rendering ----------

// btwDrawerView renders /btw as a docked bottom drawer that replaces the main
// composer while focused. The main conversation stays live, full-color, and
// readable in the upper viewport, and there is always only one composer on screen.
func (m *model) btwDrawerView() string {
	w := m.width
	outerPad, cardW, textW := m.composerGeometry()
	bodyW := max(cardW-1, 10) // cardW minus the 1-cell cyan left rail
	inner := max(bodyW-2, 10) // 1-cell left & right breathing pad inside drawer
	margin := strings.Repeat(" ", outerPad)
	rail := stCyan.Render("┃")

	panelRow := func(s string) string {
		return paintCanvas(margin+rail+paintPanel(" "+s, bodyW), w)
	}
	ruleRow := func() string {
		return paintCanvas(margin+rail+paintPanel(" "+stPanelRule.Render(strings.Repeat("─", inner)), bodyW), w)
	}

	// Status badge on right side of drawer header
	var rightParts []string
	switch {
	case m.btw.forking:
		rightParts = append(rightParts, stPanelCyan.Bold(true).Render(spin()+" forking…"))
	case m.btw.cancelling:
		rightParts = append(rightParts, stPanelYellow.Bold(true).Render("stopping…"))
	case m.btw.busy:
		elapsed := ""
		if !m.btw.turnStart.IsZero() {
			if d := time.Since(m.btw.turnStart); d >= time.Second {
				elapsed = " · " + shortDur(d)
			}
		}
		rightParts = append(rightParts, stPanelCyan.Bold(true).Render(spin()+" answering"+elapsed))
	case m.btw.turnCount() > 0:
		n := m.btw.turnCount()
		lbl := fmt.Sprintf("%d %s", n, plural(n, "turn", "turns"))
		if m.btw.used > 0 {
			lbl += " · " + fmtTokens(m.btw.used)
		}
		rightParts = append(rightParts, stPanelGreen.Render(lbl))
	default:
		rightParts = append(rightParts, stPanelFaint.Render("ready"))
	}

	// Size input textarea to match the composer geometry cleanly.
	m.btw.input.SetWidth(textW)
	taLines := strings.Split(m.btw.input.View(), "\n")

	// Build scrollable side-conversation lines.
	content := m.btwBodyLines(inner)

	// Cap drawer body height so the live main conversation stays visible above
	// (at least 6 rows for main transcript + header/footer + drawer chrome).
	chromeRows := 7 + len(taLines) // top breathing + header + rule + rule + input + meta + cap
	if len(m.btw.queue) > 0 {
		chromeRows++
	}
	avail := m.height - m.headerHeight() - m.footerHeight() - 6 - chromeRows
	maxRows := min(max(avail, 3), 18)
	if m.height > 0 && m.height < 22 {
		maxRows = min(max(m.height/3, 2), maxRows)
	}

	visibleRows := len(content)
	if visibleRows > maxRows {
		visibleRows = maxRows
	}
	if visibleRows < 3 {
		visibleRows = min(3, maxRows)
	}

	maxScroll := len(content) - visibleRows
	if maxScroll < 0 {
		maxScroll = 0
	}
	if m.btw.follow {
		m.btw.scroll = maxScroll
	}
	if m.btw.scroll > maxScroll {
		m.btw.scroll = maxScroll
		m.btw.follow = true
	}
	if m.btw.scroll < 0 {
		m.btw.scroll = 0
	}
	end := min(m.btw.scroll+visibleRows, len(content))
	if maxScroll > 0 {
		rightParts = append(rightParts, stPanelFaint.Render(fmt.Sprintf("%d–%d/%d", m.btw.scroll+1, end, len(content))))
	}

	var rows []string
	// Blank canvas breathing row separating the live main transcript from the /btw card
	rows = append(rows, paintCanvas("", w))

	// Top header row inside card
	titleLeft := stPanelCyan.Bold(true).Render("✦ /btw") + stPanelFaint.Render(" · ") + stPanelBold.Render("Side Question")
	if m.busy && inner >= 56 {
		titleLeft += stPanelFaint.Render("  (main agent working)")
	}
	rightHdr := strings.Join(rightParts, stPanelFaint.Render(" · "))
	rows = append(rows, panelRow(spread(titleLeft, rightHdr, inner)))
	rows = append(rows, ruleRow())

	// Scrollable side conversation
	for _, cl := range content[m.btw.scroll:end] {
		rows = append(rows, paintCanvas(margin+rail+paintPanel(" "+cl, bodyW), w))
	}
	for pad := end - m.btw.scroll; pad < visibleRows; pad++ {
		rows = append(rows, paintCanvas(margin+rail+paintPanel("", bodyW), w))
	}

	// Optional queued follow-up strip
	if len(m.btw.queue) > 0 {
		qText := singleLine(m.btw.queue[0], max(inner-18, 10))
		qLine := stPanelCyan.Bold(true).Render(fmt.Sprintf("↳ queued (%d): ", len(m.btw.queue))) + stPanelDim.Render(qText)
		rows = append(rows, panelRow(truncateTo(qLine, inner)))
	}

	// Divider + clean composer input (same feel as main composer, no double-rail clutter)
	rows = append(rows, ruleRow())
	for _, tl := range taLines {
		rows = append(rows, paintCanvas(margin+rail+paintPanel(" "+tl, bodyW), w))
	}

	// Bottom metadata row inside card (matches main composer metadata row)
	var metaParts []string
	metaParts = append(metaParts, stPanelCyan.Bold(true).Render("side thread"))
	if m.btw.sessionID != "" {
		metaParts = append(metaParts, stPanelFaint.Render("fork "+shortID(m.btw.sessionID)))
	} else if m.sessionID != "" {
		metaParts = append(metaParts, stPanelFaint.Render("forks "+shortID(m.sessionID)))
	}
	if n := m.cfgName("model"); n != "" && inner >= 58 {
		metaParts = append(metaParts, stPanelDim.Render(n))
	}
	sep := stPanelFaint.Render(" · ")

	var rightMeta string
	switch {
	case m.btw.input.LineCount() > 1:
		rightMeta = stPanelCyan.Render(fmt.Sprintf("%d lines", m.btw.input.LineCount())) + stPanelFaint.Render(" · enter send")
	case m.btw.busy:
		rightMeta = stPanelFaint.Render("enter queue · ^c stop · ") + stPanelCyan.Render("esc main")
	default:
		rightMeta = stPanelFaint.Render("shift+enter newline · ") + stPanelCyan.Render("esc main")
	}
	rightW := ansi.StringWidth(rightMeta)
	for len(metaParts) > 1 && ansi.StringWidth(strings.Join(metaParts, sep))+rightW+3 > inner {
		metaParts = metaParts[:len(metaParts)-1]
	}
	leftMeta := strings.Join(metaParts, sep)
	if ansi.StringWidth(leftMeta)+rightW+2 > inner {
		rightMeta = ""
	}
	if rightMeta != "" {
		rows = append(rows, panelRow(spread(leftMeta, rightMeta, inner)))
	} else {
		rows = append(rows, panelRow(truncateTo(leftMeta, inner)))
	}

	// OpenCode SplitBorder half-block bottom edge matching main composer
	rows = append(rows, paintCanvas(margin+stCyan.Render("╹")+stPanelCap.Render(strings.Repeat("▀", bodyW)), w))

	return strings.Join(rows, "\n")
}

func (m *model) btwBodyLines(inner int) []string {
	if len(m.btw.blocks) == 0 {
		if m.btw.forking {
			return []string{
				paintPanel("", inner),
				paintPanel(stPanelCyan.Render(spin())+" "+stPanelDim.Render("Forking conversation context for side question…"), inner),
				paintPanel("", inner),
			}
		}
		return []string{
			paintPanel("", inner),
			paintPanel(stPanelDim.Render("Ask a side question without interrupting or cluttering the main chat."), inner),
			paintPanel(stPanelFaint.Render("Inherits your full conversation context · follow-ups stay in this side thread."), inner),
		}
	}

	var out []string
	addGap := func() {
		if len(out) > 0 {
			out = append(out, paintPanel("", inner))
		}
	}

	for i := 0; i < len(m.btw.blocks); {
		b := m.btw.blocks[i]
		switch b.kind {
		case bkUser:
			addGap()
			qLines := wrapText(b.text, max(inner-4, 10))
			for li, ql := range qLines {
				prefix := "  "
				if li == 0 {
					prefix = "❯ "
				}
				out = append(out, paintRaised(stPanelCyan.Background(colRaised).Bold(true).Render(prefix)+stUserText.Render(ql), inner))
			}
			// Breathing space between user question card and agent response/tools
			out = append(out, paintPanel("", inner))
			i++

		case bkTool:
			j := i
			for j < len(m.btw.blocks) && m.btw.blocks[j].kind == bkTool {
				j++
			}
			run := m.btw.blocks[i:j]
			anyLive := false
			for _, tb := range run {
				if tb.status == "in_progress" || tb.status == "pending" {
					anyLive = true
					break
				}
			}
			if anyLive {
				for _, tb := range run {
					icon := stPanelGreen.Render("✓")
					if tb.status == "failed" {
						icon = stPanelRed.Render("✕")
					} else if tb.status == "in_progress" || tb.status == "pending" {
						icon = stPanelCyan.Render(spin())
					}
					lbl := tb.title
					if lbl == "" {
						lbl = tb.toolName
					}
					if tb.argsSummary != "" {
						lbl += " " + tb.argsSummary
					}
					out = append(out, paintPanel("  "+icon+" "+stPanelDim.Render(truncateTo(lbl, max(inner-5, 10))), inner))
				}
			} else {
				summary := formatBtwToolSummary(run)
				out = append(out, paintPanel("  "+stPanelFaint.Render("↳ "+truncateTo(summary, max(inner-4, 10))), inner))
			}
			i = j

		case bkThought:
			if b.streaming {
				out = append(out, paintPanel("  "+stPanelPurple.Render(spin()+" thinking…"), inner))
			}
			i++

		case bkText:
			if strings.TrimSpace(b.text) != "" {
				rendered := strings.Split(markdownOnPanel(b.text, max(inner-4, 14)), "\n")
				for _, rl := range rendered {
					out = append(out, paintPanel("  "+rl, inner))
				}
			}
			i++

		case bkError:
			addGap()
			for _, el := range wrapText(b.text, max(inner-4, 10)) {
				out = append(out, paintPanel("  "+stPanelRed.Render(el), inner))
			}
			i++

		case bkNotice:
			out = append(out, paintPanel("  "+stPanelFaint.Italic(true).Render(truncateTo(b.text, max(inner-4, 10))), inner))
			i++

		default:
			i++
		}
	}

	if m.btw.busy {
		last := m.btw.blocks[len(m.btw.blocks)-1]
		if last.kind == bkUser || (last.kind == bkText && strings.TrimSpace(last.text) == "") {
			out = append(out, paintPanel("  "+stPanelCyan.Render(spin())+" "+stPanelFaint.Render("working…"), inner))
		}
	}

	return out
}

func formatBtwToolSummary(run []*block) string {
	counts := map[string]int{}
	var order []string
	for _, b := range run {
		name := b.toolName
		if name == "" {
			name = b.title
		}
		if name == "" {
			name = "tool"
		}
		if _, ok := counts[name]; !ok {
			order = append(order, name)
		}
		counts[name]++
	}
	var parts []string
	for _, name := range order {
		parts = append(parts, fmt.Sprintf("%d %s", counts[name], name))
	}
	n := len(run)
	return fmt.Sprintf("Called %d %s (%s)", n, plural(n, "tool", "tools"), strings.Join(parts, ", "))
}

// btwStripView renders a pinned strip above the main composer when a /btw side
// session is active or running in the background while minimized.
func (m *model) btwStripView(outerPad, cardW int) []string {
	if m.btw.open || !m.btw.hasActivity() {
		return nil
	}
	w := m.width
	margin := strings.Repeat(" ", outerPad)
	rail := stCyan.Render("┃")
	bodyW := max(cardW-1, 10)

	badge := stPanelCyan.Bold(true).Render(" ✦ /btw")
	var detail string
	switch {
	case m.btw.forking:
		detail = stPanelCyan.Render(spin()) + " " + stPanelText.Render("forking session…")
	case m.btw.busy:
		lbl := "answering…"
		if q := m.btw.lastQuestion(); q != "" {
			lbl = singleLine(q, 36)
		}
		detail = stPanelCyan.Render(spin()) + " " + stPanelText.Render(lbl)
	default:
		n := m.btw.turnCount()
		summary := fmt.Sprintf("%d %s", n, plural(n, "turn", "turns"))
		if q := m.btw.lastQuestion(); q != "" {
			summary += " · " + singleLine(q, 36)
		}
		detail = stPanelDim.Render(summary)
	}

	hint := ""
	if bodyW >= 54 {
		hint = " /btw to open "
	}
	left := badge + stPanelFaint.Render(":  ") + detail
	room := max(bodyW-ansi.StringWidth(hint)-1, 12)
	if ansi.StringWidth(left) > room {
		left = ansi.Truncate(left, room, "…")
	}
	var row string
	if hint != "" {
		row = spread(left, stPanelFaint.Render(hint), bodyW)
	} else {
		row = truncateTo(left, bodyW)
	}
	return []string{paintCanvas(margin+rail+paintPanel(row, bodyW), w)}
}
