package ui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Esquire-gh/agytui/internal/acp"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	ansi "github.com/charmbracelet/x/ansi"
)

const (
	defaultPlaceholder    = "Ask anything…  (@ files · ! shell · / commands)"
	busyPlaceholder       = "Type a follow-up…  (enter queue · ^↵ send now)"
	maxComposerRows       = 8
	ctrlCQuitWindow       = 2 * time.Second
	bgCancelConfirmWindow = 3 * time.Second
)

// animOff turns off the spinner and shimmer for people who want a still screen.
var animOff = os.Getenv("AGYTUI_NO_ANIM") != ""

// Event is one asynchronous thing the ACP agent did.
type Event struct {
	Update *acp.Update
	Perm   *acp.PermissionRequest
	Log    string
	Exit   error
}

type turnDoneMsg struct {
	seq       int
	sessionID string
	started   time.Time
	prompt    queuedPrompt
	res       acp.PromptResult
	err       error
}

type configDoneMsg struct {
	id    string
	value string
	cfg   []acp.ConfigOption
	err   error
}

type newSessionMsg struct {
	res acp.SessionResult
	err error
}

type model struct {
	c   *acp.Client
	ev  chan Event
	cwd string

	width, height int

	blocks []*block
	groups map[string]bool
	scroll int
	follow bool

	// focus mode walks collapsible rows
	focusMode bool
	focusKey  string
	focusKeys []string

	// screen mapping & text selection (transcript + composer)
	screenKeys    []string
	lastLines     []string
	bodyTop       int
	lineCount     int
	overlayTop    int
	sel           transcriptSelection
	inputDragging bool
	inClickAt     time.Time
	inClickX      int
	inClickY      int
	inClicks      int
	toast         string
	toastSeq      int

	input    textarea.Model
	prompt   []string
	psel     int
	files    []string
	mentions []string
	msel     int
	mstart   int

	// prompt history, attachments & follow-up queue
	history     []string
	histIdx     int
	histDraft   string
	queue       []queuedPrompt
	attachments []imageAttachment
	clipImgSeq  int

	// session & capabilities
	sessionID string
	title     string
	branch    string
	agentInfo acp.AgentInfo
	agentCaps acp.AgentCapabilities
	modes     []acp.Mode
	mode      string
	cfg       []acp.ConfigOption
	commands  []acp.Command
	tier      string

	// display preferences
	showThinking bool

	// sessions, option & inspection dialogs
	pick       picker
	optPick    optionPicker
	cfgModal   configModal
	usageModal usageModal
	tasksModal tasksModal
	helpModal  helpModal
	btw        btwModal
	scache     sessionCache

	// attaching captures the history the agent replays during session/load
	attaching  string
	attachSeq  int
	attachRes  *acp.SessionResult
	attachFork bool
	replay     []acp.Update

	// telemetry
	used, size int
	cost       string
	turnUsage  *acp.TurnUsage

	busy            bool
	cancelling      bool
	turnSeq         int
	inFlight        map[int]queuedPrompt
	turnStart       time.Time
	lastStreamAt    time.Time
	lastCtrlC       time.Time
	lastBgCancelEsc time.Time
	nowFn           func() time.Time
	onCancel        func(sessionID string)
	onPrompt        func(sessionID string, prompt []map[string]any)

	// background subagents & shells (from Antigravity session logs + local shells)
	bgTasks  []bgTask
	subRoles []string

	// terminal integration (OSC 7501 program status + OSC 7577 program resume)
	lastTermStatus termStatus
	osc7577Token   string
	agentCmd       string
	lastResumeSID  string

	perms []acp.PermissionRequest
}

// Option adjusts the model at construction.
type Option func(*model)

// WithInit records the initialize handshake result (agent info, capabilities, tier).
func WithInit(res acp.InitializeResult) Option {
	return func(m *model) {
		m.agentInfo = res.AgentInfo
		m.agentCaps = res.AgentCapabilities
		if t := res.Tier(); t != "" && m.tier == "" {
			m.tier = t
		}
	}
}

// Resumed installs a session that was loaded before the program started,
// together with the history the agent replayed for it.
func Resumed(res acp.SessionResult, replay []acp.Update) Option {
	return func(m *model) {
		m.attaching = res.SessionID
		m.attachRes = &res
		m.replay = replay
		m.finishAttach()
	}
}

// SessionID returns the currently active session ID.
func (m *model) SessionID() string { return m.sessionID }

// HasTurns reports whether the transcript has at least one user turn.
func (m *model) HasTurns() bool {
	for _, b := range m.blocks {
		if b.kind == bkUser {
			return true
		}
	}
	return false
}

// New builds the TUI model for an initialized ACP session.
func New(c *acp.Client, ev chan Event, sess acp.SessionResult, cwd string, opts ...Option) *model {
	ta := textarea.New()
	ta.Placeholder = defaultPlaceholder
	ta.ShowLineNumbers = false
	ta.CharLimit = 0
	ta.DynamicHeight = true
	ta.MinHeight = 1
	ta.MaxHeight = maxComposerRows
	ta.MaxContentHeight = 10000
	ta.EndOfBufferCharacter = ' '
	ta.SetVirtualCursor(true)
	ta.SetHeight(1)
	ta.SetPromptFunc(2, func(info textarea.PromptInfo) string {
		if info.LineNumber == 0 {
			return "❯ "
		}
		return "  "
	})
	ta.Focus()

	km := textarea.DefaultKeyMap()
	km.InsertNewline = key.NewBinding(
		key.WithKeys("shift+enter", "alt+enter", "ctrl+j"),
		key.WithHelp("shift+enter", "newline"),
	)
	ta.KeyMap = km

	st := ta.Styles()
	st.Focused.Base = lipgloss.NewStyle().Background(colPanel)
	st.Focused.CursorLine = lipgloss.NewStyle().Foreground(colText).Background(colPanel)
	st.Focused.Prompt = lipgloss.NewStyle().Foreground(colAccent).Background(colPanel).Bold(true)
	st.Focused.Placeholder = lipgloss.NewStyle().Foreground(colFaint).Background(colPanel)
	st.Focused.Text = lipgloss.NewStyle().Foreground(colText).Background(colPanel)
	st.Focused.EndOfBuffer = lipgloss.NewStyle().Foreground(colPanel).Background(colPanel)
	st.Focused.Selection = stSelection
	st.Blurred = st.Focused
	st.Cursor.Color = colAccent
	ta.SetStyles(st)

	m := &model{
		c:         c,
		ev:        ev,
		cwd:       cwd,
		input:     ta,
		btw:       newBtwModal(),
		follow:    true,
		groups:    map[string]bool{},
		inFlight:  map[int]queuedPrompt{},
		histIdx:   -1,
		bodyTop:   2,
		sessionID: sess.SessionID,
		cfg:       sess.ConfigOptions,
	}
	if sess.Modes != nil {
		m.modes = sess.Modes.AvailableModes
		m.mode = sess.Modes.CurrentModeID
	}
	if t := sess.Tier(); t != "" {
		m.tier = t
	}
	m.refreshConfigValues()
	for _, opt := range opts {
		opt(m)
	}
	return m
}

func (m *model) refreshConfigValues() {
	for _, o := range m.cfg {
		if o.ID == "mode" && o.CurrentValue != "" {
			m.mode = o.CurrentValue
		}
	}
}

func (m *model) cfgValue(id string) string {
	for _, o := range m.cfg {
		if o.ID == id {
			return o.CurrentValue
		}
	}
	return ""
}

func (m *model) cfgName(id string) string {
	v := m.cfgValue(id)
	for _, o := range m.cfg {
		if o.ID != id {
			continue
		}
		for _, c := range o.Options {
			if c.Value == v && c.Name != "" {
				return c.Name
			}
		}
	}
	return v
}

func (m *model) Init() tea.Cmd {
	cmds := []tea.Cmd{textarea.Blink, waitEvent(m.ev), bgPollTick()}
	if cmd := scanBackgroundCmd(m.sessionID, m.subRoles); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if cmd := m.reportStatus("idle", "", ""); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if cmd := m.reportResumeCmd(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if cmd := m.prefetchSessions("cwd"); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if cmd := m.prefetchUsage(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if cmd := gitBranchCmd(m.cwd); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if cmd := indexFilesCmd(m.cwd); cmd != nil {
		cmds = append(cmds, cmd)
	}
	return tea.Batch(cmds...)
}

// ---------- commands ----------

func waitEvent(ch chan Event) tea.Cmd {
	return func() tea.Msg {
		e, ok := <-ch
		if !ok {
			return nil
		}
		return e
	}
}

func (m *model) recordHistory(text string) {
	if text == "" {
		return
	}
	if len(m.history) == 0 || m.history[len(m.history)-1] != text {
		m.history = append(m.history, text)
		if len(m.history) > 200 {
			m.history = m.history[len(m.history)-200:]
		}
	}
	m.histIdx = -1
	m.histDraft = ""
}

func (m *model) hasActiveShell() bool {
	for i := len(m.blocks) - 1; i >= 0; i-- {
		b := m.blocks[i]
		if b.kind == bkTool && strings.HasPrefix(b.id, "shell-") && b.status == "in_progress" {
			return true
		}
	}
	return false
}

func (m *model) submit(text string) tea.Cmd {
	return m.submitPrompt(text, nil)
}

func (m *model) submitPrompt(text string, images []imageAttachment) tea.Cmd {
	text = strings.TrimSpace(text)
	if text == "" && len(images) == 0 {
		return nil
	}
	// Inline local shell: `!git status` runs directly in cwd without consuming agent quota.
	if len(images) == 0 && strings.HasPrefix(text, "!") && len(strings.TrimSpace(text[1:])) > 0 {
		m.recordHistory(text)
		cmd := m.runLocalShell(text[1:])
		if cmd == nil {
			return nil
		}
		return tea.Batch(tick(), cmd)
	}
	if m.attaching != "" {
		return m.showToast("still opening a session")
	}
	if len(images) == 0 {
		if handled, cmd := m.slash(text); handled {
			return cmd
		}
	}
	if text != "" {
		m.recordHistory(text)
	}
	if m.busy {
		// Queue follow-up prompts (with any attached images) while the agent works;
		// they fire in FIFO order once the current turn finishes, or immediately via
		// Ctrl+Enter / `/send` without cancelling running subagents.
		m.queue = append(m.queue, queuedPrompt{text: text, images: images})
		return nil
	}
	return m.dispatchPrompt(text, images)
}

// dispatchPrompt sends a user prompt immediately over ACP (`session/prompt`).
// When called while a turn is already active (via Ctrl+Enter / `/send`), it
// streams the prompt directly into the live session without sending
// `session/cancel`, so `agy acp` hands off the active stream while keeping all
// running subagents, timers, and background shells alive.
func (m *model) dispatchPrompt(text string, images []imageAttachment) tea.Cmd {
	var imgLabels []string
	promptBlocks := make([]map[string]any, 0, len(images)+1)
	for _, img := range images {
		imgLabels = append(imgLabels, img.label())
		promptBlocks = append(promptBlocks, img.toPromptBlock())
	}
	promptText := text
	if promptText == "" && len(images) > 0 {
		promptText = "Inspect the attached image."
	}
	if promptText != "" {
		promptBlocks = append(promptBlocks, map[string]any{"type": "text", "text": promptText})
	}

	if m.busy {
		// Close out any open streaming text/thought blocks before appending the
		// new user card, while leaving in-progress tool blocks running so their
		// completion updates still land on the right rows.
		m.finalizeStreamingProse()
	}

	m.blocks = append(m.blocks, &block{kind: bkUser, text: text, images: imgLabels})
	m.busy = true
	m.cancelling = false
	m.lastBgCancelEsc = time.Time{}
	m.turnUsage = nil
	m.turnStart = m.now()
	m.lastStreamAt = time.Time{}
	m.input.Placeholder = busyPlaceholder
	m.follow = true
	m.focusMode = false
	m.focusKey = ""

	m.turnSeq++
	seq := m.turnSeq
	if m.inFlight == nil {
		m.inFlight = map[int]queuedPrompt{}
	}
	qp := queuedPrompt{text: text, images: images}
	m.inFlight[seq] = qp

	sid := m.sessionID
	c := m.c
	start := m.turnStart
	onPrompt := m.onPrompt
	if onPrompt != nil {
		onPrompt(sid, promptBlocks)
	}
	return tea.Batch(tick(), m.reportStatus("working", "", ""), func() tea.Msg {
		// Do not impose an arbitrary timeout on session/prompt: multi-subagent
		// coding sessions can legitimately run longer than 30 minutes and are
		// cancelled explicitly via session/cancel or client shutdown.
		debugf("prompt start seq=%d sid=%s images=%d", seq, sid, len(images))
		var res acp.PromptResult
		if c == nil {
			return turnDoneMsg{seq: seq, sessionID: sid, started: start, prompt: qp, err: fmt.Errorf("no active ACP client")}
		}
		err := c.Call(context.Background(), "session/prompt", map[string]any{
			"sessionId": sid,
			"prompt":    promptBlocks,
		}, &res)
		debugf("prompt done seq=%d stop=%s err=%v", seq, res.StopReason, err)
		return turnDoneMsg{seq: seq, sessionID: sid, started: start, prompt: qp, res: res, err: err}
	})
}

// slash handles built-in commands and returns whether the text was consumed.
func (m *model) slash(text string) (bool, tea.Cmd) {
	if !strings.HasPrefix(text, "/") {
		return false, nil
	}
	fields := strings.Fields(text)
	cmd := strings.ToLower(fields[0])
	arg := ""
	if len(fields) > 1 {
		arg = strings.Join(fields[1:], " ")
	}

	switch cmd {
	case "/quit", "/exit", "/q":
		return true, m.quitCmd()
	case "/clear":
		m.blocks = nil
		m.groups = map[string]bool{}
		m.follow = true
		return true, nil
	case "/help":
		m.openHelpModal()
		return true, nil
	case "/thinking":
		m.showThinking = !m.showThinking
		if m.showThinking {
			return true, m.showToast("✓ thinking traces → expanded")
		}
		return true, m.showToast("✓ thinking traces → collapsed")
	case "/copy":
		return true, m.copyLastResponse()
	case "/image", "/attach":
		return true, m.attachImageCommand(arg)
	case "/config", "/settings":
		return true, m.handleConfigCommand(arg)
	case "/editor":
		return true, m.openExternalEditor()
	case "/usage", "/quota":
		return true, m.openUsageModal(usageTabQuota)
	case "/context":
		return true, m.openUsageModal(usageTabContext)
	case "/tasks", "/subagents", "/bg":
		return true, m.openTasksModal()
	case "/btw":
		return true, m.handleBtwCommand(arg)
	case "/model", "/mode", "/effort":
		id := map[string]string{"/model": "model", "/mode": "mode", "/effort": "thought_level"}[cmd]
		if arg == "" {
			m.openOptions(id)
			return true, nil
		}
		return true, m.setConfig(id, arg)
	case "/send", "/now":
		if arg != "" {
			m.recordHistory(arg)
			m.queue = append([]queuedPrompt{{text: arg}}, m.queue...)
		}
		return true, m.forceSendQueue()
	}

	if m.busy {
		// Session-switching built-ins wait until idle so we never clobber an active turn.
		switch cmd {
		case "/sessions", "/resume", "/fork", "/new":
			return true, m.showToast("wait for the current turn to finish (or press esc) before running " + cmd)
		}
		return false, nil
	}

	switch cmd {
	case "/sessions", "/resume":
		if arg != "" {
			return true, m.beginAttach(arg, false)
		}
		return true, m.openSessions()
	case "/fork":
		if arg != "" {
			return true, m.beginAttach(arg, true)
		}
		return true, m.beginAttach(m.sessionID, true)
	case "/new":
		return true, m.newSession()
	}
	return false, nil
}

func (m *model) contextSummary() string {
	var lines []string
	if m.size > 0 {
		pct := (m.used * 100) / m.size
		lines = append(lines, fmt.Sprintf("context   %s / %s (%d%%)", fmtTokens(m.used), fmtTokens(m.size), pct))
	} else {
		lines = append(lines, "context   no usage reported yet")
	}
	if u := m.latestTurnUsage(); u != nil && !u.Empty() {
		parts := []string{
			fmt.Sprintf("in %s", fmtTokens(u.InputTokens)),
			fmt.Sprintf("out %s", fmtTokens(u.OutputTokens)),
		}
		if u.ThoughtTokens > 0 {
			parts = append(parts, fmt.Sprintf("thought %s", fmtTokens(u.ThoughtTokens)))
		}
		if u.CachedReadTokens > 0 {
			parts = append(parts, fmt.Sprintf("cached %s", fmtTokens(u.CachedReadTokens)))
		}
		lines = append(lines, "last turn "+strings.Join(parts, " · "))
	}
	if m.cost != "" {
		lines = append(lines, "cost      "+m.cost)
	}
	if m.agentInfo.Name != "" {
		ag := m.agentInfo.Title
		if ag == "" {
			ag = m.agentInfo.Name
		}
		if m.agentInfo.Version != "" {
			ag += " " + m.agentInfo.Version
		}
		lines = append(lines, "agent     "+ag)
	}
	lines = append(lines, "session   "+m.sessionID)
	return strings.Join(lines, "\n")
}

func (m *model) latestTurnUsage() *acp.TurnUsage {
	if m.turnUsage != nil && !m.turnUsage.Empty() {
		return m.turnUsage
	}
	for i := len(m.blocks) - 1; i >= 0; i-- {
		if m.blocks[i].kind == bkTurn && m.blocks[i].usage != nil && !m.blocks[i].usage.Empty() {
			return m.blocks[i].usage
		}
	}
	return nil
}

// setConfig asks the agent for a config change and refreshes the options from
// its answer, which is the only source of truth for what took effect.
func (m *model) setConfig(id, value string) tea.Cmd {
	want := strings.ToLower(strings.TrimSpace(value))
	var exact, prefix, contains string
	consider := func(v string) {
		switch {
		case v == want:
			exact = v
		case strings.HasPrefix(v, want) && prefix == "":
			prefix = v
		case strings.Contains(v, want) && contains == "":
			contains = v
		}
	}
	for _, o := range m.cfg {
		if o.ID != id {
			continue
		}
		for _, c := range o.Options {
			consider(strings.ToLower(c.Value))
			consider(strings.ToLower(c.Name))
		}
	}
	resolved := exact
	if resolved == "" {
		resolved = prefix
	}
	if resolved == "" {
		resolved = contains
	}
	for _, o := range m.cfg {
		if o.ID != id {
			continue
		}
		for _, c := range o.Options {
			if strings.ToLower(c.Value) == resolved || strings.ToLower(c.Name) == resolved {
				resolved = c.Value
			}
		}
	}
	// Fallback to session.modes when the agent exposes modes outside configOptions.
	useSetMode := false
	if resolved == "" && id == "mode" && len(m.modes) > 0 {
		for _, md := range m.modes {
			consider(strings.ToLower(md.ID))
			consider(strings.ToLower(md.Name))
		}
		resolved = exact
		if resolved == "" {
			resolved = prefix
		}
		if resolved == "" {
			resolved = contains
		}
		for _, md := range m.modes {
			if strings.ToLower(md.ID) == resolved || strings.ToLower(md.Name) == resolved {
				resolved = md.ID
				useSetMode = true
				break
			}
		}
	}
	if resolved == "" {
		return m.showToast(fmt.Sprintf("unknown %s: %s (try /%s)", optionCmd(id), value, optionCmd(id)))
	}

	sid := m.sessionID
	c := m.c
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if useSetMode {
			err := c.Call(ctx, "session/set_mode", map[string]any{
				"sessionId": sid, "modeId": resolved,
			}, nil)
			return configDoneMsg{id: id, value: resolved, err: err}
		}
		var res struct {
			ConfigOptions []acp.ConfigOption `json:"configOptions"`
		}
		err := c.Call(ctx, "session/set_config_option", map[string]any{
			"sessionId": sid, "configId": id, "value": resolved,
		}, &res)
		return configDoneMsg{id: id, value: resolved, cfg: res.ConfigOptions, err: err}
	}
}

func (m *model) optionList(id string) string {
	for _, o := range m.cfg {
		if o.ID != id {
			continue
		}
		var parts []string
		for _, c := range o.Options {
			mark := "  "
			if c.Value == o.CurrentValue {
				mark = "● "
			}
			line := mark + c.Name
			if c.Name != c.Value {
				line += "  " + c.Value
			}
			if c.Description != "" {
				line += "\n    " + c.Description
			}
			parts = append(parts, line)
		}
		return fmt.Sprintf("%s options\n%s\n\nuse /%s <value>", id, strings.Join(parts, "\n"), optionCmd(id))
	}
	return "no " + id + " options advertised"
}

func optionCmd(id string) string {
	if id == "thought_level" {
		return "effort"
	}
	return id
}

func (m *model) now() time.Time {
	if m.nowFn != nil {
		return m.nowFn()
	}
	return time.Now()
}

func (m *model) cancelTurn() {
	if m.cancelling {
		return
	}
	m.cancelling = true
	if m.onCancel != nil {
		m.onCancel(m.sessionID)
	}
	if m.c != nil {
		m.c.Notify("session/cancel", map[string]any{"sessionId": m.sessionID})
	}
}

// handleEscStop stops an active turn on Esc. Because `session/cancel` in
// `agy acp` force-stops the entire cascade tree (including all running
// subagents and background shells), require a confirming second Esc within
// bgCancelConfirmWindow whenever background tasks are active.
func (m *model) handleEscStop() tea.Cmd {
	if m.cancelling {
		return nil
	}
	if active := m.activeBackground(); len(active) > 0 {
		now := m.now()
		if m.lastBgCancelEsc.IsZero() || now.Sub(m.lastBgCancelEsc) > bgCancelConfirmWindow {
			m.lastBgCancelEsc = now
			return m.showToast(fmt.Sprintf("⚠ %s running · press esc again to stop all (^↵ sends to main)", formatBgSummary(active)))
		}
		m.lastBgCancelEsc = time.Time{}
		m.cancelTurn()
		return m.showToast("stopping main session and all background tasks…")
	}
	m.cancelTurn()
	return nil
}

// handleCtrlC interrupts an active turn (or warns when idle / when background
// subagents are running) on the first press, and only exits agytui when pressed
// twice within ctrlCQuitWindow.
func (m *model) handleCtrlC() tea.Cmd {
	now := m.now()
	if !m.lastCtrlC.IsZero() && now.Sub(m.lastCtrlC) <= ctrlCQuitWindow {
		m.lastCtrlC = time.Time{}
		return m.quitCmd()
	}
	m.lastCtrlC = now
	if m.busy {
		if active := m.activeBackground(); len(active) > 0 && !m.cancelling {
			return m.showToast(fmt.Sprintf("⚠ %s running · press ctrl+c again to exit (esc×2 to stop all)", formatBgSummary(active)))
		}
		wasCancelling := m.cancelling
		m.cancelTurn()
		if wasCancelling {
			return m.showToast("stopping… · press ctrl+c again to exit")
		}
		return m.showToast("interrupted agent · press ctrl+c again to exit")
	}
	return m.showToast("press ctrl+c again to exit")
}

// forceSendQueue immediately sends the front queued prompt directly to the
// active session via `session/prompt` WITHOUT sending `session/cancel`, so
// running subagents, timers, and background shells keep running undisturbed.
// If the queue is empty and the composer has text or images, it sends that
// prompt directly.
func (m *model) forceSendQueue() tea.Cmd {
	if m.attaching != "" {
		return m.showToast("still opening a session")
	}
	if len(m.queue) == 0 {
		if strings.TrimSpace(m.input.Value()) != "" || len(m.attachments) > 0 {
			if cmd := m.submitInput(); cmd != nil {
				return cmd
			}
		}
		if len(m.queue) == 0 {
			return m.showToast("no queued message to send")
		}
	}
	next := m.queue[0]
	m.queue = m.queue[1:]
	wasBusy := m.busy
	cmd := m.dispatchPrompt(next.text, next.images)
	if wasBusy {
		toast := "sent message to active session"
		if m.hasActiveBackground() {
			toast = "sent to main session · background tasks kept running"
		}
		return tea.Batch(cmd, m.showToast(toast))
	}
	return cmd
}

func (m *model) closeModals() {
	m.focusMode = false
	m.focusKey = ""
	m.pick.open = false
	m.optPick.open = false
	m.cfgModal.open = false
	m.usageModal.open = false
	m.tasksModal.open = false
	m.helpModal.open = false
	m.btw.open = false
	m.btw.input.Blur()
}

func (m *model) hasModalOpen() bool {
	return len(m.perms) > 0 || m.cfgModal.open || m.optPick.open || m.pick.open ||
		m.usageModal.open || m.tasksModal.open || m.helpModal.open || m.btw.open
}

func (m *model) notice(s string) {
	m.blocks = append(m.blocks, &block{kind: bkNotice, text: s})
	m.follow = true
}

// ---------- input plumbing ----------

func (m *model) submitInput() tea.Cmd {
	v := m.input.Value()
	if strings.TrimSpace(v) == "" && len(m.attachments) == 0 {
		return nil
	}
	imgs := m.attachments
	m.attachments = nil
	m.input.Reset()
	m.input.SetHeight(1)
	m.prompt = nil
	m.psel = 0
	m.mentions = nil
	m.msel = 0
	return m.submitPrompt(v, imgs)
}

// inputMultiline reports whether the composer currently spans more than one
// visual line (either via explicit newlines or soft-wrapping).
func (m *model) inputMultiline() bool {
	if m.input.LineCount() > 1 || m.input.Height() > 1 {
		return true
	}
	return m.input.LineInfo().Height > 1
}

// continueBackslash turns a trailing "\" + Enter into a newline, giving users
// on terminals without Shift+Enter disambiguation a universal multiline escape.
func (m *model) continueBackslash() bool {
	v := m.input.Value()
	if !strings.HasSuffix(v, "\\") {
		return false
	}
	// Only strip if the cursor is at the end of the last line.
	if m.input.Line() != m.input.LineCount()-1 {
		return false
	}
	m.input.SetValue(v[:len(v)-1] + "\n")
	m.input.MoveToEnd()
	return true
}

func (m *model) updateCompletions() {
	m.updatePalette()
	if len(m.prompt) > 0 {
		m.mentions = nil
		m.msel = 0
		return
	}
	m.updateMentions()
}

func (m *model) updatePalette() {
	v := m.input.Value()
	m.prompt = nil
	m.psel = 0
	if !strings.HasPrefix(v, "/") || strings.ContainsAny(v, " \n") {
		return
	}
	q := strings.ToLower(v)
	var exact, rest []string
	for _, name := range m.allCommands() {
		base := "/" + name
		low := strings.ToLower(base)
		if low == q {
			exact = append(exact, base)
		} else if strings.HasPrefix(low, q) || q == "/" {
			rest = append(rest, base)
		}
	}
	m.prompt = append(exact, rest...)
	if len(m.prompt) > 8 {
		m.prompt = m.prompt[:8]
	}
}

func (m *model) allCommands() []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range []string{"btw", "resume", "new", "fork", "config", "usage", "context", "tasks", "send", "model", "mode", "effort", "image", "thinking", "copy", "editor", "clear", "help", "exit", "quit"} {
		out = append(out, n)
		seen[n] = true
	}
	for _, c := range m.commands {
		if c.Name != "" && !seen[c.Name] {
			out = append(out, c.Name)
			seen[c.Name] = true
		}
	}
	return out
}

func isBuiltInSlash(cmd string) bool {
	switch strings.ToLower(strings.TrimSpace(cmd)) {
	case "/btw", "/sessions", "/resume", "/new", "/fork", "/config", "/settings", "/usage", "/quota", "/tasks", "/subagents", "/bg", "/send", "/now", "/model", "/mode", "/effort", "/image", "/attach", "/thinking", "/copy", "/editor", "/context", "/clear", "/help", "/quit", "/exit", "/q":
		return true
	}
	return false
}

func (m *model) commandDesc(cmd string) string {
	switch cmd {
	case "/btw":
		return "ask a side question with follow-ups (runs alongside main chat)"
	case "/resume", "/sessions":
		return "resume or switch session"
	case "/new":
		return "start a fresh session"
	case "/fork":
		return "branch this session"
	case "/config", "/settings":
		return "configure all ACP options & preferences"
	case "/usage", "/quota":
		return "show account quota & session token usage"
	case "/tasks", "/subagents", "/bg":
		return "show running subagents & background shells"
	case "/send", "/now":
		return "send next queued prompt now (keeps subagents running)"
	case "/model":
		return "switch model"
	case "/mode":
		return "default · accept-edits · auto · plan"
	case "/effort":
		return "low · medium · high · xhigh"
	case "/image", "/attach":
		return "attach image file or clipboard screenshot"
	case "/thinking":
		return "toggle expanded thinking traces"
	case "/copy":
		return "copy last assistant response"
	case "/editor":
		return "compose prompt in $EDITOR"
	case "/context":
		return "show context & turn token usage"
	case "/clear":
		return "clear transcript"
	case "/help":
		return "show commands and keys"
	case "/exit", "/quit":
		return "exit agytui"
	}
	name := strings.TrimPrefix(cmd, "/")
	for _, c := range m.commands {
		if c.Name == name {
			return c.Description
		}
	}
	return ""
}

// ---------- update ----------

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.layout()
		return m, nil

	case gitBranchMsg:
		m.branch = msg.branch
		return m, nil

	case fileIndexMsg:
		m.files = msg.files
		return m, nil

	case shellDoneMsg:
		m.applyShellDone(msg)
		return m, gitBranchCmd(m.cwd)

	case editorDoneMsg:
		if msg.err != nil {
			m.notice("editor error: " + msg.err.Error())
			return m, m.input.Focus()
		}
		m.input.SetValue(msg.text)
		m.input.MoveToEnd()
		m.updateCompletions()
		return m, m.input.Focus()

	case tickMsg:
		if m.busy || m.attaching != "" || m.pick.loading || m.hasActiveShell() || m.hasActiveBackground() ||
			m.btw.busy || m.btw.forking ||
			(m.usageModal.open && (m.usageModal.loading || m.usageModal.refreshing)) {
			return m, tick()
		}
		return m, nil

	case btwForkDoneMsg:
		return m, m.applyBtwForkDone(msg)

	case btwTurnDoneMsg:
		return m, m.applyBtwTurnDone(msg)

	case usageFetchMsg:
		m.applyUsageFetchMsg(msg)
		return m, nil

	case bgPollTickMsg:
		return m, tea.Batch(bgPollTick(), scanBackgroundCmd(m.sessionID, m.subRoles))

	case bgScanMsg:
		if msg.sessionID != m.sessionID {
			return m, nil
		}
		wasActive := m.hasActiveBackground()
		m.bgTasks = msg.tasks
		nowActive := m.hasActiveBackground()
		var cmds []tea.Cmd
		if nowActive && !wasActive && !m.busy && m.attaching == "" {
			cmds = append(cmds, tick())
		}
		if nowActive != wasActive {
			if nowActive {
				if cmd := m.reportStatus("working", "", ""); cmd != nil {
					cmds = append(cmds, cmd)
				}
			} else if !m.busy && len(m.perms) == 0 {
				if cmd := m.reportStatus("done", "", m.lastAssistantPreview()); cmd != nil {
					cmds = append(cmds, cmd)
				}
			}
		}
		return m, tea.Batch(cmds...)

	case Event:
		cmds := m.handleEvent(msg)
		cmds = append(cmds, waitEvent(m.ev))
		return m, tea.Batch(cmds...)

	case turnDoneMsg:
		if msg.sessionID != "" && m.sessionID != "" && msg.sessionID != m.sessionID {
			return m, nil
		}
		cancelled := msg.res.StopReason == "cancelled" || (msg.err != nil && strings.Contains(strings.ToLower(msg.err.Error()), "cancel"))
		if msg.seq > 0 {
			delete(m.inFlight, msg.seq)
			if msg.seq != m.turnSeq {
				// Earlier prompt resolved cleanly (typically `end_turn`) when a
				// newer mid-turn prompt took ownership of the live stream.
				return m, nil
			}
			if msg.err != nil && !cancelled && len(m.inFlight) > 0 {
				// A strict ACP server rejected concurrent mid-turn prompting
				// while the previous turn is still running: preserve the prompt
				// at the front of the queue without cancelling running work.
				prevSeq := 0
				for s := range m.inFlight {
					if s > prevSeq {
						prevSeq = s
					}
				}
				m.turnSeq = prevSeq
				if len(m.blocks) > 0 {
					last := m.blocks[len(m.blocks)-1]
					if last.kind == bkUser && last.text == msg.prompt.text {
						m.blocks = m.blocks[:len(m.blocks)-1]
					}
				}
				m.queue = append([]queuedPrompt{msg.prompt}, m.queue...)
				return m, m.showToast("agent rejected mid-turn send · kept in queue (esc to stop first)")
			}
			m.inFlight = map[int]queuedPrompt{}
		} else {
			m.inFlight = map[int]queuedPrompt{}
		}

		m.busy = false
		m.cancelling = false
		m.lastBgCancelEsc = time.Time{}
		m.lastStreamAt = time.Time{}
		m.input.Placeholder = defaultPlaceholder
		m.finalizeText()

		usage := msg.res.Usage
		if usage == nil || usage.Empty() {
			usage = m.turnUsage
		}
		toolCount, thoughtCount, hadEdits := m.countCurrentTurnWork()
		agentLabel := "antigravity"
		if m.agentInfo.Name != "" && !strings.Contains(strings.ToLower(m.agentInfo.Name), "antigravity") {
			agentLabel = m.agentInfo.Name
		}

		if msg.err != nil && !cancelled {
			m.blocks = append(m.blocks, &block{kind: bkError, text: msg.err.Error()})
		} else {
			stop := msg.res.StopReason
			if cancelled && stop == "" {
				stop = "cancelled"
			}
			m.blocks = append(m.blocks, &block{
				kind:         bkTurn,
				agent:        agentLabel,
				model:        m.cfgName("model"),
				started:      msg.started,
				ended:        time.Now(),
				usage:        usage,
				stopReason:   stop,
				toolCount:    toolCount,
				thoughtCount: thoughtCount,
			})
		}
		m.turnUsage = nil
		m.follow = true

		// Ring gentle terminal bell if a long turn (>= 8s) completed cleanly.
		if !cancelled && os.Getenv("AGYTUI_NO_BELL") == "" && !msg.started.IsZero() && time.Since(msg.started) >= 8*time.Second {
			if tty, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0); err == nil {
				_, _ = tty.WriteString("\a")
				_ = tty.Close()
			}
		}

		var cmds []tea.Cmd
		switch {
		case msg.err != nil && !cancelled:
			if cmd := m.reportStatus("error", "", msg.err.Error()); cmd != nil {
				cmds = append(cmds, cmd)
			}
		case m.hasActiveBackground():
			// Parent yielded while subagents or background shells are still running.
			if cmd := m.reportStatus("working", "", ""); cmd != nil {
				cmds = append(cmds, cmd)
			}
		case cancelled:
			if cmd := m.reportStatus("idle", "", ""); cmd != nil {
				cmds = append(cmds, cmd)
			}
		default:
			if cmd := m.reportStatus("done", "", m.lastAssistantPreview()); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		if cmd := scanBackgroundCmd(m.sessionID, m.subRoles); cmd != nil {
			cmds = append(cmds, cmd)
		}
		if cmd := m.prefetchSessions("cwd"); cmd != nil {
			cmds = append(cmds, cmd)
		}
		if hadEdits {
			if cmd := indexFilesCmd(m.cwd); cmd != nil {
				cmds = append(cmds, cmd)
			}
			if cmd := gitBranchCmd(m.cwd); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		// Auto-dispatch next queued follow-up prompt when turn completed normally.
		if len(m.queue) > 0 && !cancelled && msg.err == nil {
			next := m.queue[0]
			m.queue = m.queue[1:]
			if cmd := m.submitPrompt(next.text, next.images); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		return m, tea.Batch(cmds...)

	case configDoneMsg:
		if msg.err != nil {
			m.notice("config change failed: " + msg.err.Error())
			return m, nil
		}
		if len(msg.cfg) > 0 {
			m.cfg = msg.cfg
			m.refreshConfigValues()
		} else if msg.id == "mode" && msg.value != "" {
			m.mode = msg.value
		}
		name := m.cfgName(msg.id)
		if name == "" {
			name = msg.value
		}
		return m, m.showToast(fmt.Sprintf("✓ %s → %s", optionCmd(msg.id), name))

	case newSessionMsg:
		m.attaching = ""
		m.replay = nil
		m.attachRes = nil
		if msg.err != nil {
			m.notice("new session failed: " + msg.err.Error())
			return m, nil
		}
		m.sessionID = msg.res.SessionID
		m.title = ""
		if msg.res.Modes != nil {
			m.modes = msg.res.Modes.AvailableModes
			m.mode = msg.res.Modes.CurrentModeID
		}
		if len(msg.res.ConfigOptions) > 0 {
			m.cfg = msg.res.ConfigOptions
		}
		m.refreshConfigValues()
		m.blocks = nil
		m.groups = map[string]bool{}
		m.used, m.size = 0, 0
		m.cost = ""
		m.turnUsage = nil
		m.queue = nil
		m.attachments = nil
		m.bgTasks = nil
		m.subRoles = nil
		m.busy = false
		m.cancelling = false
		m.lastBgCancelEsc = time.Time{}
		m.lastStreamAt = time.Time{}
		m.turnSeq++
		m.inFlight = map[int]queuedPrompt{}
		m.closeBtwSession()
		m.notice("started a new session " + shortID(m.sessionID))
		return m, tea.Batch(m.input.Focus(), m.prefetchSessions("cwd"), m.reportStatus("idle", "", ""), m.reportResumeCmd())

	case sessionsMsg:
		return m, m.applySessionsMsg(msg)

	case attachMsg:
		if msg.err != nil {
			m.attaching = ""
			m.replay = nil
			m.attachRes = nil
			m.input.Placeholder = defaultPlaceholder
			m.notice("could not open session: " + msg.err.Error())
			return m, nil
		}
		m.attachRes = &msg.res
		if msg.target != "" {
			m.attaching = msg.target
		}
		m.attachSeq++
		return m, settleAttach(m.attachSeq)

	case attachSettledMsg:
		if m.attaching == "" || m.attachRes == nil || msg.seq != m.attachSeq {
			return m, nil
		}
		m.finishAttach()
		return m, tea.Batch(m.input.Focus(), m.reportStatus("idle", "", ""), m.reportResumeCmd(), scanBackgroundCmd(m.sessionID, m.subRoles))

	case toastClearMsg:
		if msg.seq == m.toastSeq {
			m.toast = ""
		}
		return m, nil

	case linkOpenErrMsg:
		return m, m.showToast("could not open " + msg.label + ": " + msg.err.Error())

	case tea.PasteMsg:
		if len(m.perms) > 0 || m.cfgModal.open || m.usageModal.open || m.tasksModal.open || m.helpModal.open {
			return m, nil
		}
		if m.btw.open {
			normalized := strings.ReplaceAll(strings.ReplaceAll(msg.Content, "\r\n", "\n"), "\r", "\n")
			var cmd tea.Cmd
			m.btw.input, cmd = m.btw.input.Update(tea.PasteMsg{Content: normalized})
			return m, cmd
		}
		if m.optPick.open {
			clean := strings.ReplaceAll(strings.ReplaceAll(msg.Content, "\r\n", " "), "\n", " ")
			clean = strings.ReplaceAll(clean, "\r", " ")
			m.optPick.filter += clean
			m.optPickRefresh()
			return m, nil
		}
		if m.pick.open {
			clean := strings.ReplaceAll(strings.ReplaceAll(msg.Content, "\r\n", " "), "\n", " ")
			clean = strings.ReplaceAll(clean, "\r", " ")
			m.pick.filter += clean
			m.pickRefresh()
			return m, nil
		}
		if m.focusMode {
			m.focusMode = false
			m.focusKey = ""
		}
		m.sel.clear()
		// Drag-and-drop image file(s) from Finder/Desktop into the terminal sends
		// the escaped file path(s) as a PasteMsg. Attach them directly as images.
		if paths := extractPastedImagePaths(msg.Content, m.cwd); len(paths) > 0 {
			return m, m.attachImagePaths(paths)
		}
		if m.input.HasSelection() {
			m.input.DeleteSelection()
		}
		// Normalize CRLF / CR so bracketed pastes always produce real newlines.
		normalized := strings.ReplaceAll(msg.Content, "\r\n", "\n")
		normalized = strings.ReplaceAll(normalized, "\r", "\n")
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(tea.PasteMsg{Content: normalized})
		m.updateCompletions()
		return m, cmd

	case tea.KeyPressMsg:
		return m.handleKey(msg)

	case tea.MouseWheelMsg:
		if m.cfgModal.open {
			if msg.Button == tea.MouseWheelUp {
				m.cfgModalMove(-1)
			} else {
				m.cfgModalMove(1)
			}
			return m, nil
		}
		if m.usageModal.open {
			if msg.Button == tea.MouseWheelUp {
				m.usageModalMoveScroll(-2)
			} else {
				m.usageModalMoveScroll(2)
			}
			return m, nil
		}
		if m.tasksModal.open {
			if msg.Button == tea.MouseWheelUp {
				m.tasksModalWheel(-1)
			} else {
				m.tasksModalWheel(1)
			}
			return m, nil
		}
		if m.helpModal.open {
			if msg.Button == tea.MouseWheelUp {
				m.helpModalScroll(-3)
			} else {
				m.helpModalScroll(3)
			}
			return m, nil
		}
		if m.btw.open && msg.Y >= m.headerHeight()+m.bodyHeight() {
			if msg.Button == tea.MouseWheelUp {
				m.btwModalScroll(-3)
			} else {
				m.btwModalScroll(3)
			}
			return m, nil
		}
		if m.optPick.open {
			if msg.Button == tea.MouseWheelUp {
				m.optPickWheel(-1)
			} else {
				m.optPickWheel(1)
			}
			return m, nil
		}
		if m.pick.open {
			if msg.Button == tea.MouseWheelUp {
				m.pickWheel(-1)
			} else {
				m.pickWheel(1)
			}
			return m, nil
		}
		switch msg.Button {
		case tea.MouseWheelUp:
			m.follow = false
			m.scroll -= 3
			if m.scroll < 0 {
				m.scroll = 0
			}
		case tea.MouseWheelDown:
			m.scroll += 3
			m.clampScrollBottom()
		}
		return m, nil

	case tea.MouseClickMsg:
		return m, m.handleMouseClick(msg)

	case tea.MouseMotionMsg:
		return m, m.handleMouseMotion(msg)

	case tea.MouseReleaseMsg:
		return m, m.handleMouseRelease(msg)

	case tea.FocusMsg:
		if m.btw.open {
			return m, m.btw.input.Focus()
		}
		return m, m.input.Focus()

	case tea.BlurMsg:
		m.input.Blur()
		m.btw.input.Blur()
		return m, nil

	default:
		// Forward non-key messages (e.g. cursor.BlinkMsg) to the active textarea so the
		// virtual cursor blinks and stays in sync.
		if m.btw.open {
			var cmd tea.Cmd
			m.btw.input, cmd = m.btw.input.Update(msg)
			return m, cmd
		}
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
}

// handleClick toggles the row under the pointer, or opens a session in the picker.
func (m *model) handleClick(y int) tea.Cmd {
	if len(m.perms) > 0 {
		return nil
	}
	if m.cfgModal.open {
		if !m.cfgModalClick(y) {
			return nil
		}
		return m.cfgModalActivate()
	}
	if m.tasksModal.open {
		m.tasksModalClick(y)
		return nil
	}
	if m.usageModal.open || m.helpModal.open || m.btw.open {
		return nil
	}
	if m.optPick.open {
		if !m.optPickClick(y) {
			return nil
		}
		return m.optPickApplySelected()
	}
	if m.pick.open {
		if !m.pickClick(y) {
			return nil
		}
		if s := m.pickSel(); s != nil {
			m.title = s.Title
			return m.beginAttach(s.SessionID, false)
		}
		return nil
	}
	row := y - m.bodyTop
	if row < 0 || row >= len(m.screenKeys) {
		return nil
	}
	k := m.screenKeys[row]
	if k == "" {
		return nil
	}
	m.toggle(k)
	return nil
}

func (m *model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	if k != "ctrl+c" {
		m.lastCtrlC = time.Time{}
	}
	if k != "esc" {
		m.lastBgCancelEsc = time.Time{}
	}

	// permission modal captures everything
	if len(m.perms) > 0 {
		return m.handlePermKey(k)
	}

	// /config modal captures everything while open
	if m.cfgModal.open {
		return m.handleCfgModalKey(msg)
	}

	// /usage and /context modal captures everything while open
	if m.usageModal.open {
		return m.handleUsageModalKey(msg)
	}

	// /tasks modal captures everything while open
	if m.tasksModal.open {
		return m.handleTasksModalKey(msg)
	}

	// /help modal captures everything while open
	if m.helpModal.open {
		return m.handleHelpModalKey(msg)
	}

	// /btw side-question modal captures everything while open
	if m.btw.open {
		return m.handleBtwModalKey(msg)
	}

	// the option picker (/model, /effort, /mode) captures everything while open
	if m.optPick.open {
		return m.handleOptPickKey(msg)
	}

	// the session picker captures everything while it is open
	if m.pick.open {
		return m.handlePickKey(msg)
	}

	// focus mode walks the collapsible rows
	if m.focusMode {
		switch k {
		case "up", "k":
			m.moveFocus(-1)
			return m, nil
		case "down", "j":
			m.moveFocus(1)
			return m, nil
		case "enter", " ", "space":
			m.toggle(m.focusKey)
			return m, nil
		case "esc", "q":
			m.focusMode = false
			m.focusKey = ""
			return m, nil
		case "ctrl+o":
			m.toggleAll()
			return m, nil
		case "ctrl+c":
			m.focusMode = false
			m.focusKey = ""
			return m, m.handleCtrlC()
		}
		m.focusMode = false
		m.focusKey = ""
	}

	switch k {
	case "ctrl+c":
		if m.input.HasSelection() {
			return m, m.copyWithToast(m.input.SelectedText(), "copied")
		}
		if m.sel.hasRange() {
			if txt := m.sel.extract(m.lastLines); txt != "" {
				return m, m.copyWithToast(txt, "copied")
			}
		}
		return m, m.handleCtrlC()
	case "ctrl+enter":
		return m, m.forceSendQueue()
	case "super+c", "cmd+c":
		if m.input.HasSelection() {
			return m, m.copyWithToast(m.input.SelectedText(), "copied")
		}
		if m.sel.hasRange() {
			if txt := m.sel.extract(m.lastLines); txt != "" {
				return m, m.copyWithToast(txt, "copied")
			}
		}
		return m, m.copyLastResponse()
	case "super+x", "cmd+x", "ctrl+x":
		if m.input.HasSelection() {
			txt := m.input.SelectedText()
			m.input.DeleteSelection()
			m.updateCompletions()
			return m, m.copyWithToast(txt, "cut")
		}
		if k != "ctrl+x" {
			return m, nil
		}
	case "super+v", "cmd+v", "ctrl+v":
		return m, m.handleSmartPaste()
	case "super+a", "cmd+a":
		m.sel.clear()
		m.input.SelectAll()
		return m, nil
	case "backspace":
		if m.input.Value() == "" && len(m.attachments) > 0 {
			removed := m.attachments[len(m.attachments)-1]
			m.attachments = m.attachments[:len(m.attachments)-1]
			return m, m.showToast("removed " + removed.name)
		}
	case "esc":
		if m.sel.hasRange() {
			m.sel.clear()
			return m, nil
		}
		if m.input.HasSelection() {
			m.input.ClearSelection()
			return m, nil
		}
		if len(m.mentions) > 0 {
			m.mentions = nil
			m.msel = 0
			return m, nil
		}
		if len(m.prompt) > 0 {
			m.prompt = nil
			m.psel = 0
			return m, nil
		}
		if m.busy {
			return m, m.handleEscStop()
		}
		if m.input.Value() != "" {
			m.input.Reset()
			m.input.SetHeight(1)
			m.prompt = nil
			m.psel = 0
			m.mentions = nil
			m.msel = 0
			m.histIdx = -1
			return m, nil
		}
		if len(m.attachments) > 0 {
			n := len(m.attachments)
			m.attachments = nil
			return m, m.showToast(fmt.Sprintf("cleared %d attached image(s)", n))
		}
		if len(m.queue) > 0 {
			m.queue = nil
			return m, m.showToast("cleared queued prompts")
		}
		return m, nil
	case "enter":
		if len(m.mentions) > 0 {
			m.applyMention(true)
			return m, nil
		}
		if len(m.prompt) > 0 && m.input.Value() != m.prompt[m.psel] {
			picked := m.prompt[m.psel]
			m.input.SetValue(picked)
			m.input.CursorEnd()
			m.prompt = nil
			m.psel = 0
			if m.attaching == "" && isBuiltInSlash(picked) {
				return m, m.submitInput()
			}
			return m, nil
		}
		if m.continueBackslash() {
			m.updateCompletions()
			return m, nil
		}
		m.prompt = nil
		m.mentions = nil
		if m.attaching != "" {
			return m, nil
		}
		return m, m.submitInput()
	case "tab":
		if len(m.mentions) > 0 {
			m.applyMention(true)
			return m, nil
		}
		if len(m.prompt) > 0 {
			m.input.SetValue(m.prompt[m.psel] + " ")
			m.prompt = nil
			m.input.CursorEnd()
			return m, nil
		}
		if m.input.Value() == "" && len(m.focusable()) > 0 {
			m.focusMode = true
			m.focusKey = m.focusable()[len(m.focusable())-1]
			return m, nil
		}
	case "up":
		if len(m.mentions) > 0 {
			m.msel--
			if m.msel < 0 {
				m.msel = len(m.mentions) - 1
			}
			return m, nil
		}
		if len(m.prompt) > 0 {
			m.psel--
			if m.psel < 0 {
				m.psel = len(m.prompt) - 1
			}
			return m, nil
		}
		if m.inputMultiline() {
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(msg)
			return m, cmd
		}
		// When prompts are queued and composer is empty, Up pops the last queued
		// prompt (and any attached images) back into the composer for quick editing.
		if m.input.Value() == "" && len(m.queue) > 0 {
			last := m.queue[len(m.queue)-1]
			m.queue = m.queue[:len(m.queue)-1]
			m.input.SetValue(last.text)
			m.input.MoveToEnd()
			if len(last.images) > 0 {
				m.attachments = append(m.attachments, last.images...)
			}
			m.updateCompletions()
			return m, nil
		}
		// Prompt history navigation when at bottom of transcript and composer is
		// empty (or already browsing history).
		if len(m.history) > 0 && (m.histIdx >= 0 || (m.input.Value() == "" && m.follow)) {
			if m.histIdx < 0 {
				m.histDraft = m.input.Value()
				m.histIdx = len(m.history) - 1
			} else if m.histIdx > 0 {
				m.histIdx--
			}
			m.input.SetValue(m.history[m.histIdx])
			m.input.MoveToEnd()
			m.updateCompletions()
			return m, nil
		}
		m.follow = false
		m.scroll--
		if m.scroll < 0 {
			m.scroll = 0
		}
		return m, nil
	case "down":
		if len(m.mentions) > 0 {
			m.msel = (m.msel + 1) % len(m.mentions)
			return m, nil
		}
		if len(m.prompt) > 0 {
			m.psel = (m.psel + 1) % len(m.prompt)
			return m, nil
		}
		if m.inputMultiline() {
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(msg)
			return m, cmd
		}
		if m.histIdx >= 0 {
			if m.histIdx < len(m.history)-1 {
				m.histIdx++
				m.input.SetValue(m.history[m.histIdx])
			} else {
				m.histIdx = -1
				m.input.SetValue(m.histDraft)
				m.histDraft = ""
			}
			m.input.MoveToEnd()
			m.updateCompletions()
			return m, nil
		}
		m.scroll++
		m.clampScrollBottom()
		return m, nil
	case "pgup", "ctrl+u":
		m.follow = false
		m.scroll -= m.bodyHeight() - 2
		if m.scroll < 0 {
			m.scroll = 0
		}
		return m, nil
	case "pgdown", "ctrl+d":
		m.scroll += m.bodyHeight() - 2
		m.clampScrollBottom()
		return m, nil
	case "ctrl+o":
		m.toggleAll()
		return m, nil
	case "ctrl+t":
		m.showThinking = !m.showThinking
		if m.showThinking {
			return m, m.showToast("✓ thinking traces → expanded")
		}
		return m, m.showToast("✓ thinking traces → collapsed")
	case "ctrl+y":
		if m.input.HasSelection() {
			return m, m.copyWithToast(m.input.SelectedText(), "copied")
		}
		if m.sel.hasRange() {
			if txt := m.sel.extract(m.lastLines); txt != "" {
				return m, m.copyWithToast(txt, "copied")
			}
		}
		return m, m.copyLastResponse()
	case "ctrl+g":
		return m, m.openExternalEditor()
	case "ctrl+l":
		m.blocks = nil
		m.groups = map[string]bool{}
		m.sel.clear()
		m.follow = true
		return m, nil
	}

	m.sel.clear()
	m.histIdx = -1
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.updateCompletions()
	return m, cmd
}

func (m *model) handlePermKey(k string) (tea.Model, tea.Cmd) {
	req := m.perms[0]
	pick := -1
	switch {
	case k == "esc", k == "n", k == "ctrl+c":
		pick = -1
	case k == "y", k == "enter":
		pick = 0
	case k == "a":
		for i, o := range req.Options {
			if strings.Contains(o.Kind, "always") {
				pick = i
			}
		}
		if pick < 0 {
			pick = 0
		}
	default:
		if len(k) == 1 && k[0] >= '1' && k[0] <= '9' {
			i := int(k[0] - '1')
			if i < len(req.Options) {
				pick = i
			}
		}
	}

	optionID := ""
	if pick >= 0 && pick < len(req.Options) {
		optionID = req.Options[pick].OptionID
	}
	m.c.ResolvePermission(req.ID, optionID)
	m.perms = m.perms[1:]
	return m, m.reportCurrentStatus()
}

func (m *model) finalizeText() {
	now := time.Now()
	for _, b := range m.blocks {
		if b.kind == bkText || b.kind == bkThought || b.kind == bkUser {
			if b.streaming && b.kind == bkThought && b.ended.IsZero() {
				b.ended = now
			}
			b.streaming = false
		}
		if b.kind == bkTool && (b.status == "in_progress" || b.status == "pending") {
			b.status = "completed"
			if b.ended.IsZero() {
				b.ended = now
			}
		}
	}
}

func (m *model) finalizeStreamingProse() {
	now := m.now()
	for i := len(m.blocks) - 1; i >= 0; i-- {
		b := m.blocks[i]
		if b.kind == bkUser || b.kind == bkTurn {
			break
		}
		if b.streaming && (b.kind == bkText || b.kind == bkThought) {
			b.streaming = false
			if b.kind == bkThought && b.ended.IsZero() {
				b.ended = now
			}
		}
	}
}

func (m *model) finalizeStreamingThoughts() {
	now := time.Now()
	for i := len(m.blocks) - 1; i >= 0; i-- {
		b := m.blocks[i]
		if b.kind == bkThought && b.streaming {
			b.streaming = false
			if b.ended.IsZero() {
				b.ended = now
			}
		}
		if b.kind == bkUser || b.kind == bkTurn {
			break
		}
	}
}

func (m *model) countCurrentTurnWork() (tools, thoughts int, hadEdits bool) {
	for i := len(m.blocks) - 1; i >= 0; i-- {
		b := m.blocks[i]
		if b.kind == bkUser || b.kind == bkTurn {
			break
		}
		switch b.kind {
		case bkTool:
			if strings.HasPrefix(b.id, "shell-") {
				continue
			}
			tools++
			switch strings.ToLower(b.toolKind) {
			case "edit", "write", "delete", "move", "execute":
				hadEdits = true
			}
		case bkThought:
			thoughts++
		}
	}
	return tools, thoughts, hadEdits
}

// ---------- event handling ----------

func (m *model) handleEvent(e Event) []tea.Cmd {
	var cmds []tea.Cmd
	if e.Exit != nil {
		m.busy = false
		m.cancelling = false
		m.lastBgCancelEsc = time.Time{}
		m.lastStreamAt = time.Time{}
		m.turnSeq++
		m.inFlight = map[int]queuedPrompt{}
		m.attaching = ""
		m.input.Placeholder = defaultPlaceholder
		m.finalizeText()
		m.blocks = append(m.blocks, &block{kind: bkError, text: "agent exited: " + e.Exit.Error()})
		m.follow = true
		if cmd := m.reportStatus("error", "", "agent exited: "+e.Exit.Error()); cmd != nil {
			cmds = append(cmds, cmd)
		}
		return cmds
	}
	if e.Perm != nil {
		m.perms = append(m.perms, *e.Perm)
		if cmd := m.reportStatus("blocked", "permission", e.Perm.ToolCall); cmd != nil {
			cmds = append(cmds, cmd)
		}
		return cmds
	}
	if e.Update == nil {
		return cmds
	}
	u := *e.Update
	debugf("update %s", u.SessionUpdate)
	if m.btw.sessionID != "" && u.SessionID == m.btw.sessionID {
		m.applyBtwUpdate(u)
		return cmds
	}
	if m.attaching != "" {
		if !m.attachFork && u.SessionID != "" && u.SessionID != m.attaching {
			return cmds
		}
		// session/load replays the history as normal updates; hold them until
		// the agent stops talking, then draw them in one pass.
		m.replay = append(m.replay, u)
		m.attachSeq++
		cmds = append(cmds, settleAttach(m.attachSeq))
		return cmds
	}
	if u.SessionID != "" && m.sessionID != "" && u.SessionID != m.sessionID {
		return cmds
	}
	prevTitle := m.title
	m.applyUpdate(u)
	if m.title != prevTitle {
		if cmd := m.reportCurrentStatus(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	if u.SessionUpdate == "tool_call" || u.SessionUpdate == "tool_call_update" {
		if strings.EqualFold(u.Name, "invoke_subagent") ||
			strings.EqualFold(u.Name, "run_command") ||
			strings.EqualFold(u.Name, "manage_task") ||
			strings.EqualFold(u.Name, "manage_subagents") ||
			strings.EqualFold(u.Name, "send_message") ||
			strings.EqualFold(u.Name, "schedule") {
			if cmd := scanBackgroundCmd(m.sessionID, m.subRoles); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
	}
	return cmds
}

// applyUpdate folds one session/update into the transcript.
func (m *model) applyUpdate(u acp.Update) {
	switch u.SessionUpdate {
	case "user_message_chunk":
		if t := u.Text(); t != "" {
			b := m.textBlock(bkUser)
			b.text += t
		}
	case "agent_message_chunk":
		if t := u.Text(); t != "" {
			m.finalizeStreamingThoughts()
			b := m.textBlock(bkText)
			b.text += t
			m.lastStreamAt = m.now()
		}
	case "agent_thought_chunk":
		if t := u.Text(); t != "" {
			b := m.textBlock(bkThought)
			if b.started.IsZero() {
				b.started = time.Now()
			}
			b.text += t
			m.lastStreamAt = m.now()
		}
	case "tool_call":
		m.finalizeStreamingThoughts()
		b := m.toolBlock(u.ToolCallID)
		if u.Title != "" {
			b.title = u.Title
		}
		if u.Name != "" {
			b.toolName = u.Name
		}
		if strings.EqualFold(u.Name, "invoke_subagent") {
			inMap := u.InputMap()
			role := strVal(inMap["Role"])
			if role == "" {
				role = strVal(inMap["TypeName"])
			}
			if role != "" {
				m.subRoles = append(m.subRoles, role)
				if b.title == "" || b.title == "Run invoke_subagent" {
					b.title = "Subagent: " + role
				}
			}
		}
		if u.Kind != "" {
			b.toolKind = u.Kind
		}
		if u.Status != "" {
			b.status = u.Status
		}
		if b.status == "" {
			b.status = "pending"
		}
		if b.started.IsZero() {
			b.started = time.Now()
		}
		if s := summarizeToolArgs(u, m.cwd); s != "" {
			b.argsSummary = s
		}
		if locs := shortLocations(u.Locations, m.cwd); len(locs) > 0 {
			b.locations = locs
		}
		m.addToolContent(b, u)
	case "tool_call_update":
		b := m.toolBlock(u.ToolCallID)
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
		if locs := shortLocations(u.Locations, m.cwd); len(locs) > 0 {
			b.locations = locs
		}
		m.addToolContent(b, u)
	case "plan":
		var p *block
		for i := len(m.blocks) - 1; i >= 0; i-- {
			if m.blocks[i].kind == bkPlan {
				p = m.blocks[i]
				break
			}
		}
		if p == nil {
			p = &block{kind: bkPlan}
			m.blocks = append(m.blocks, p)
		}
		p.entries = nil
		for _, e := range u.Entries {
			p.entries = append(p.entries, &planEntry{content: e.Content, status: e.Status, priority: e.Priority})
		}
	case "session_info_update":
		if u.Title != "" {
			m.title = u.Title
		}
	case "available_commands_update":
		m.commands = u.Commands
	case "config_option_update":
		if len(u.ConfigOptions) > 0 {
			m.cfg = u.ConfigOptions
			m.refreshConfigValues()
		}
	case "current_mode_update":
		if u.ModeID != "" {
			m.mode = u.ModeID
			for i := range m.cfg {
				if m.cfg[i].ID == "mode" {
					m.cfg[i].CurrentValue = u.ModeID
				}
			}
		}
	case "usage_update":
		if u.Used > 0 || u.Size > 0 {
			m.used, m.size = u.Used, u.Size
		}
		if u.Cost != nil {
			m.cost = fmt.Sprintf("%.2f %s", u.Cost.Amount, u.Cost.Currency)
		}
		if tu := u.TurnUsage(); tu != nil && !tu.Empty() {
			m.turnUsage = tu
		}
	}
}

func (m *model) textBlock(kind blockKind) *block {
	for i := len(m.blocks) - 1; i >= 0; i-- {
		b := m.blocks[i]
		if b.kind == kind && b.streaming {
			return b
		}
		break
	}
	b := &block{kind: kind, streaming: true}
	if kind == bkThought {
		b.started = time.Now()
	}
	m.blocks = append(m.blocks, b)
	return b
}

func (m *model) toolBlock(id string) *block {
	if id != "" {
		for i := len(m.blocks) - 1; i >= 0; i-- {
			if m.blocks[i].kind == bkTool && m.blocks[i].id == id {
				return m.blocks[i]
			}
		}
	}
	b := &block{kind: bkTool, id: id, started: time.Now(), status: "pending"}
	m.blocks = append(m.blocks, b)
	return b
}

func (m *model) addToolContent(b *block, u acp.Update) {
	addedStructured := false
	for _, c := range u.ToolContents() {
		switch c.Type {
		case "diff":
			addedStructured = true
			if c.Path != "" {
				b.detail = append(b.detail, detailLine{kind: "hdr", text: relToCwd(c.Path, m.cwd)})
			}
			if c.OldText != nil {
				for _, l := range capLines(strings.Split(strings.TrimRight(*c.OldText, "\n"), "\n"), 24) {
					b.detail = append(b.detail, detailLine{kind: "del", text: "- " + l})
				}
			}
			if c.NewText != nil {
				for _, l := range capLines(strings.Split(strings.TrimRight(*c.NewText, "\n"), "\n"), 24) {
					b.detail = append(b.detail, detailLine{kind: "add", text: "+ " + l})
				}
			}
		case "content":
			if c.Content != nil {
				txt := c.Content.Text
				if txt == "" && c.Content.Resource != nil {
					txt = c.Content.Resource.Text
				}
				if txt == "" && c.Content.URI != "" {
					txt = c.Content.URI
				}
				if txt != "" {
					addedStructured = true
					for _, l := range capLines(trimBlank(strings.Split(txt, "\n")), 16) {
						b.detail = append(b.detail, detailLine{kind: "code", text: l})
					}
				}
			}
		case "terminal":
			if c.TerminalID != "" {
				addedStructured = true
				b.detail = append(b.detail, detailLine{kind: "cmd", text: "terminal " + c.TerminalID})
			}
		}
	}
	if addedStructured {
		b.hasContent = true
		return
	}
	// agy acp frequently places tool output in rawOutput rather than structured content.
	if !b.hasContent {
		if raw := u.OutputText(); raw != "" {
			lines := capLines(trimBlank(strings.Split(raw, "\n")), 16)
			if len(lines) > 0 {
				b.detail = nil // replace any earlier partial rawOutput snapshot
				for _, l := range lines {
					b.detail = append(b.detail, detailLine{kind: "code", text: l})
				}
			}
		}
	}
}

func capLines(lines []string, limit int) []string {
	if len(lines) <= limit {
		return lines
	}
	out := append([]string{}, lines[:limit]...)
	out = append(out, fmt.Sprintf("… %d more lines", len(lines)-limit))
	return out
}

func trimBlank(lines []string) []string {
	start, end := 0, len(lines)
	for start < end && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	for end > start && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return lines[start:end]
}

// ---------- layout & rendering ----------

func (m *model) composerGeometry() (outerPad, cardW, textW int) {
	w := m.width
	if w < 24 {
		w = 24
	}
	outerPad = 2
	if w < 48 {
		outerPad = 1
	}
	if w < 32 {
		outerPad = 0
	}
	cardW = max(w-outerPad*2, 16)
	// Inside card: 1-cell left rail + 1-cell left pad + textW + 1-cell right pad
	textW = max(cardW-3, 10)
	return outerPad, cardW, textW
}

func (m *model) layout() {
	_, _, textW := m.composerGeometry()
	m.input.SetWidth(textW)
}

func (m *model) headerHeight() int { return 2 }
func (m *model) footerHeight() int { return 1 }

func (m *model) bodyHeight() int {
	// Total lines = header (2) + body + composer + footer (1)
	compH := lipgloss.Height(m.composerView())
	h := m.height - m.headerHeight() - m.footerHeight() - compH
	if h < 4 {
		h = 4
	}
	return h
}

func (m *model) clampScrollBottom() {
	maxScroll := m.lineCount - m.bodyHeight()
	if maxScroll < 0 {
		maxScroll = 0
	}
	if m.scroll >= maxScroll {
		m.scroll = maxScroll
		m.follow = true
	}
}

func (m *model) contentWidth() int {
	w := m.width - 4
	if w < 20 {
		w = 20
	}
	return w
}

func (m *model) modeRailStyle() lipgloss.Style {
	if m.busy || m.attaching != "" {
		return lipgloss.NewStyle().Foreground(colAccent).Background(colBg)
	}
	switch strings.ToLower(m.mode) {
	case "plan":
		return lipgloss.NewStyle().Foreground(colSecondary).Background(colBg)
	case "accept-edits", "auto":
		return lipgloss.NewStyle().Foreground(colGreen).Background(colBg)
	default:
		return lipgloss.NewStyle().Foreground(colAccent).Background(colBg)
	}
}

func (m *model) modeBadgeStyle() lipgloss.Style {
	switch strings.ToLower(m.mode) {
	case "plan":
		return lipgloss.NewStyle().Foreground(colSecondary).Background(colPanel).Bold(true)
	case "accept-edits", "auto":
		return lipgloss.NewStyle().Foreground(colGreen).Background(colPanel).Bold(true)
	default:
		return lipgloss.NewStyle().Foreground(colAccent).Background(colPanel).Bold(true)
	}
}

func (m *model) splash(w, bh int) []string {
	cardW := min(max(w-4, 24), 62)
	inner := max(cardW-4, 16)

	var blockLines []string
	// OpenCode-inspired centered wordmark
	sub := "antigravity"
	if m.agentInfo.Version != "" {
		sub += " " + m.agentInfo.Version
	}
	logo := stBoldAcc.Render("agytui") + stFaint.Render("  ·  "+sub)
	blockLines = append(blockLines, centerLine(logo, m.width))
	blockLines = append(blockLines, "")

	// Subtle #0b253a info panel
	kv := func(k, v string) string {
		if v == "" {
			return ""
		}
		left := stPanelFaint.Render(fmt.Sprintf("%-8s", k))
		val := stPanelText.Render(truncateTo(v, max(inner-10, 6)))
		return paintPanel("  "+left+val, cardW)
	}
	var rows []string
	if r := kv("model", m.cfgName("model")); r != "" {
		rows = append(rows, r)
	}
	if r := kv("mode", m.mode); r != "" {
		rows = append(rows, r)
	}
	if r := kv("effort", m.cfgValue("thought_level")); r != "" {
		rows = append(rows, r)
	}
	if m.tier != "" {
		rows = append(rows, kv("account", m.tier))
	}
	folder := shortPath(m.cwd, max(inner-10, 6))
	if m.branch != "" {
		folder = shortPath(m.cwd, max(inner-14-len(m.branch), 10)) + "  ⎇ " + m.branch
	}
	rows = append(rows, kv("folder", folder))

	rail := stUserRail.Render("┃")
	leftPad := strings.Repeat(" ", max((m.width-cardW-1)/2, 0))
	blockLines = append(blockLines, leftPad+rail+paintPanel("", cardW))
	for _, r := range rows {
		blockLines = append(blockLines, leftPad+rail+r)
	}
	blockLines = append(blockLines, leftPad+rail+paintPanel("", cardW))
	blockLines = append(blockLines, "")

	hints := stFaint.Render("/resume") + stDim.Render(" sessions  ·  ") +
		stFaint.Render("@file") + stDim.Render(" mention  ·  ") +
		stFaint.Render("!cmd") + stDim.Render(" shell  ·  ") +
		stFaint.Render("/help")
	if m.width < 58 {
		hints = stFaint.Render("/resume · @file · !cmd · /help")
	}
	blockLines = append(blockLines, centerLine(hints, m.width))

	// Vertically center within the body viewport
	topPad := (bh - len(blockLines)) / 2
	if topPad < 1 {
		topPad = 0
	}
	out := make([]string, 0, topPad+len(blockLines))
	for i := 0; i < topPad; i++ {
		out = append(out, "")
	}
	out = append(out, blockLines...)
	return out
}

func centerLine(s string, width int) string {
	vis := ansi.StringWidth(s)
	if vis >= width {
		return ansi.Truncate(s, width, "…")
	}
	return strings.Repeat(" ", (width-vis)/2) + s
}

func (m *model) headerView() string {
	w := m.width
	name := m.title
	if name == "" {
		name = shortID(m.sessionID)
	}

	// Working/thinking status lives inline in the transcript directly below the
	// latest chat item — never pinned to the top-right corner. The header stays
	// calm and displays only session title, git branch, and context pressure.
	var rightParts []string
	if m.branch != "" && w >= 66 {
		rightParts = append(rightParts, stPanelCyan.Render("⎇ "+truncateTo(m.branch, 22)))
	}
	if m.size > 0 && w >= 48 {
		pct := (m.used * 100) / m.size
		ctxSt := stPanelFaint
		switch {
		case pct >= 85:
			ctxSt = stPanelRed.Bold(true)
		case pct >= 65:
			ctxSt = stPanelYellow
		}
		rightParts = append(rightParts, ctxSt.Render(fmt.Sprintf("%s · %d%%", fmtTokens(m.used), pct)))
	}
	right1 := ""
	if len(rightParts) > 0 {
		right1 = strings.Join(rightParts, stPanelFaint.Render("   ")) + "  "
	}

	room := max(w-ansi.StringWidth(right1)-14, 6)
	left1 := "  " + stPanelBoldAc.Render("agytui") + stPanelFaint.Render(" · ") + stPanelBold.Render(truncateTo(name, room))
	var line1 string
	if right1 != "" {
		line1 = paintPanel(spread(left1, right1, w), w)
	} else {
		line1 = paintPanel(left1, w)
	}

	// OpenCode-style half-block bottom edge separates the #0b253a bar cleanly
	// from the #011627 transcript canvas without wasting a full empty row.
	line2 := stPanelCap.Render(strings.Repeat("▀", max(w, 0)))

	return line1 + "\n" + line2
}

func (m *model) composerView() string {
	if m.btw.open {
		return m.btwDrawerView()
	}
	w := m.width
	outerPad, cardW, textW := m.composerGeometry()
	m.input.SetWidth(textW)

	bodyW := max(cardW-1, 10) // cardW minus the 1-cell left rail
	margin := strings.Repeat(" ", outerPad)
	railStyle := m.modeRailStyle()
	rail := railStyle.Render("┃")

	var rows []string

	// Breathing room between the last visible transcript line and the composer card.
	rows = append(rows, paintCanvas("", w))

	// Floating slash command or @file mention autocomplete directly above composer.
	if pal := m.paletteView(outerPad, cardW); len(pal) > 0 {
		rows = append(rows, pal...)
	} else if men := m.mentionView(outerPad, cardW); len(men) > 0 {
		rows = append(rows, men...)
	}

	// Pinned live plan progress bar when an incomplete plan exists.
	if planStrip := m.planStripView(outerPad, cardW); len(planStrip) > 0 {
		rows = append(rows, planStrip...)
	}

	// Pinned live background subagents & shells strip when any are running.
	if bgStrip := m.bgStripView(outerPad, cardW); len(bgStrip) > 0 {
		rows = append(rows, bgStrip...)
	}

	// Pinned minimized /btw side-question strip when active in the background.
	if btwStrip := m.btwStripView(outerPad, cardW); len(btwStrip) > 0 {
		rows = append(rows, btwStrip...)
	}

	// Queued follow-up prompt strip while the agent is working.
	if qStrip := m.queueStripView(outerPad, cardW); len(qStrip) > 0 {
		rows = append(rows, qStrip...)
	}

	// Pending image attachment chips (clipboard screenshots or dropped files).
	if aStrip := m.attachmentStripView(outerPad, cardW); len(aStrip) > 0 {
		rows = append(rows, aStrip...)
	}

	// Top subtle spacing inside the composer card
	rows = append(rows, paintCanvas(margin+rail+paintPanel("", bodyW), w))

	// Textarea lines (multiline + dynamic height)
	taLines := strings.Split(m.input.View(), "\n")
	for _, l := range taLines {
		rows = append(rows, paintCanvas(margin+rail+paintPanel(" "+l, bodyW), w))
	}

	// OpenCode-style breathing room between the prompt input and metadata row
	if m.height >= 16 {
		rows = append(rows, paintCanvas(margin+rail+paintPanel("", bodyW), w))
	}

	// OpenCode-style metadata bar inside bottom of the composer card
	var metaParts []string
	modeLabel := m.mode
	if modeLabel == "" {
		modeLabel = "default"
	}
	metaParts = append(metaParts, m.modeBadgeStyle().Render(modeLabel))
	if n := m.cfgName("model"); n != "" {
		metaParts = append(metaParts, stPanelText.Render(n))
	}
	if e := m.cfgValue("thought_level"); e != "" {
		metaParts = append(metaParts, stPanelFaint.Render(e))
	}
	if m.cost != "" {
		metaParts = append(metaParts, stPanelFaint.Render(m.cost))
	}
	sep := stPanelFaint.Render(" · ")

	var rightMeta string
	if lc := m.input.LineCount(); lc > 1 {
		rightMeta = stPanelAccent.Render(fmt.Sprintf("%d lines", lc)) + stPanelFaint.Render(" · enter send")
	} else if m.cancelling {
		rightMeta = stPanelYellow.Render("stopping…")
	} else if m.busy && len(m.queue) > 0 {
		if bodyW >= 54 {
			rightMeta = stPanelAccent.Render("^↵ send now") + stPanelFaint.Render(" · esc stop")
		} else {
			rightMeta = stPanelAccent.Render("^↵ send")
		}
	} else if m.busy {
		if bodyW >= 54 {
			rightMeta = stPanelFaint.Render("enter queue · ") + stPanelAccent.Render("^↵ send now")
		} else {
			rightMeta = stPanelAccent.Render("^↵ send now")
		}
	} else if m.size > 0 && w < 48 {
		rightMeta = stPanelFaint.Render("ctx " + fmtTokens(m.used) + "/" + fmtTokens(m.size))
	} else {
		rightMeta = stPanelFaint.Render("shift+enter newline")
	}

	rightW := ansi.StringWidth(rightMeta)
	for len(metaParts) > 1 && ansi.StringWidth(" "+strings.Join(metaParts, sep))+rightW+3 > bodyW {
		metaParts = metaParts[:len(metaParts)-1]
	}
	leftMeta := " " + strings.Join(metaParts, sep)
	if ansi.StringWidth(leftMeta)+rightW+2 > bodyW {
		rightMeta = ""
	}
	var metaRow string
	if rightMeta != "" {
		metaRow = spread(leftMeta, rightMeta+" ", bodyW)
	} else {
		metaRow = truncateTo(leftMeta, bodyW)
	}
	rows = append(rows, paintCanvas(margin+rail+paintPanel(metaRow, bodyW), w))

	// OpenCode SplitBorder half-block bottom edge (╹ + ▀ in #0b253a on #011627)
	rows = append(rows, paintCanvas(margin+railStyle.Render("╹")+stPanelCap.Render(strings.Repeat("▀", bodyW)), w))

	return strings.Join(rows, "\n")
}

// paletteView renders an OpenCode-style elevated command suggestion popup above the composer.
func (m *model) paletteView(outerPad, cardW int) []string {
	if len(m.prompt) == 0 {
		return nil
	}
	w := m.width
	margin := strings.Repeat(" ", outerPad)
	rail := stRailDim.Render("┃")
	bodyW := max(cardW-1, 10)

	lo := 0
	maxShow := 6
	if m.psel >= maxShow {
		lo = m.psel - maxShow + 1
	}
	var out []string
	for i := lo; i < len(m.prompt) && len(out) < maxShow; i++ {
		cmd := m.prompt[i]
		desc := m.commandDesc(cmd)
		if i == m.psel {
			left := " ❯ " + cmd
			row := left
			if desc != "" && bodyW-ansi.StringWidth(left) > 12 {
				row = spread(left, truncateTo(desc, bodyW-ansi.StringWidth(left)-3)+" ", bodyW)
			} else {
				row = left + strings.Repeat(" ", max(0, bodyW-ansi.StringWidth(left)))
			}
			out = append(out, paintCanvas(margin+rail+stSelected.Render(truncateTo(row, bodyW)), w))
		} else {
			left := "   " + stPanelText.Render(cmd)
			row := left
			if desc != "" && bodyW-ansi.StringWidth(left) > 12 {
				row = spread(left, stPanelFaint.Render(truncateTo(desc, bodyW-ansi.StringWidth(left)-3))+" ", bodyW)
			}
			out = append(out, paintCanvas(margin+rail+paintPanel(row, bodyW), w))
		}
	}
	// Subtle divider between popup and composer
	out = append(out, paintCanvas(margin+rail+paintPanel(stPanelRule.Render(strings.Repeat("─", bodyW)), bodyW), w))
	return out
}

func (m *model) footerView() string {
	w := m.width
	outerPad, _, _ := m.composerGeometry()
	pad := strings.Repeat(" ", outerPad)

	var hints []string
	switch {
	case m.focusMode:
		hints = []string{"↑↓ move · enter expand · ctrl+o all · esc done", "↑↓ · enter · esc"}
	case len(m.perms) > 0:
		hints = []string{"1-9 choose · y allow · a always · n deny", "y allow · n deny"}
	case m.cfgModal.open:
		hints = []string{"↑↓ move · ←→/space cycle · enter pick · esc close", "←→ cycle · enter · esc"}
	case m.usageModal.open:
		if m.usageModal.tab == usageTabQuota {
			hints = []string{"tab context · r refresh · ↑↓ scroll · esc close", "tab · r refresh · esc"}
		} else {
			hints = []string{"tab usage · ↑↓ scroll · esc close", "tab · esc"}
		}
	case m.tasksModal.open:
		hints = []string{"↑↓ select · r refresh · esc close", "r refresh · esc"}
	case m.helpModal.open:
		hints = []string{"↑↓ / pgup / pgdn scroll · esc close", "↑↓ scroll · esc"}
	case m.btw.open:
		if m.btw.busy {
			hints = []string{"esc main · ^c stop /btw · enter queue · pgup/pgdn scroll · ^w close", "esc main · ^c stop /btw"}
		} else {
			hints = []string{"esc main · enter follow-up · ^y copy · ^n new fork · ^w close", "esc main · enter send · ^w close"}
		}
	case m.optPick.open:
		hints = []string{"↑↓ move · enter select · type to filter · esc close", "↑↓ · enter select · esc"}
	case m.pick.open:
		hints = []string{"↑↓ move · enter open · ^f fork · ^n new · tab folders · esc close", "enter open · ^f fork · esc"}
	case len(m.mentions) > 0:
		hints = []string{"↑↓ select file · enter/tab insert · esc dismiss", "enter insert · esc"}
	case m.input.HasSelection():
		hints = []string{"^c/^y copy · ^x cut · del clear · esc deselect", "^c copy · esc deselect"}
	case m.sel.hasRange():
		hints = []string{"^c/^y copy · esc clear selection", "^c copy · esc"}
	case m.attaching != "":
		hints = []string{"opening session…", "opening…"}
	case m.busy && len(m.queue) > 0:
		hints = []string{"^↵ send queued · esc/^c stop · ^t thinking · ^o tools", "^↵ send queued · esc/^c stop", "^↵ send"}
	case m.busy:
		hints = []string{"esc/^c stop · ^t thinking · ^o tools · enter queue", "esc/^c stop · ^t thinking", "esc/^c stop"}
	case len(m.queue) > 0:
		hints = []string{"^↵ send queued · ↑ edit queued · esc clear queue", "^↵ send queued · esc clear"}
	default:
		hints = []string{"/resume · /model · @file · !cmd · ^g editor · /help", "/resume · /model · /help", "/help"}
	}

	var leftRaw, leftStyled string
	if m.toast != "" {
		leftRaw = m.toast
		leftStyled = stToast.Render(m.toast)
	} else if !m.follow && m.lineCount > m.bodyHeight() {
		leftRaw = "↑ scrolled · pgdn to bottom"
		leftStyled = stAccent.Render("↑ scrolled") + stFaint.Render(" · pgdn to bottom")
	} else {
		leftRaw = shortPath(m.cwd, max(w/3, 10))
		if m.tier != "" && w >= 72 {
			leftRaw += " · " + m.tier
		}
		leftStyled = stFaint.Render(leftRaw)
	}

	hint := hints[len(hints)-1]
	for _, h := range hints {
		if ansi.StringWidth(pad+leftRaw)+ansi.StringWidth(h)+outerPad+4 <= w {
			hint = h
			break
		}
	}

	var left string
	if ansi.StringWidth(pad+leftRaw)+ansi.StringWidth(hint)+outerPad+4 <= w {
		left = pad + leftStyled
	} else {
		left = pad
	}

	hintStyled := stFaint.Render(hint)
	if m.focusMode || m.hasModalOpen() || len(m.mentions) > 0 || m.input.HasSelection() || m.sel.hasRange() {
		hintStyled = stAccent.Render(hint)
	}
	if m.attaching != "" {
		hintStyled = shimmer(hint, stAccent.Render, stBoldText.Render)
	}
	return paintCanvas(spread(left, hintStyled+pad, w), w)
}

func (m *model) permView() string {
	req := m.perms[0]
	bw := min(max(m.width-4, 24), 76)
	inner := max(bw-stModalBox.GetHorizontalFrameSize(), 16)

	var lines []string
	titleRight := "esc deny"
	if len(m.perms) > 1 {
		titleRight = fmt.Sprintf("+%d queued · esc deny", len(m.perms)-1)
	}
	permTitle := "Permission required"
	if req.SessionID != "" && req.SessionID == m.btw.sessionID {
		permTitle = "Permission required (/btw)"
	}
	lines = append(lines, paintPanel(spread(stModalTitle.Render(permTitle), stModalHint.Render(titleRight), inner), inner))
	lines = append(lines, paintPanel(stPanelRule.Render(strings.Repeat("─", inner)), inner))
	lines = append(lines, paintPanel(stPanelBold.Render(truncateTo(req.ToolCall, inner)), inner))

	metaParts := []string{}
	if req.Kind != "" {
		metaParts = append(metaParts, req.Kind)
	}
	if locs := shortLocations(req.Locations, m.cwd); len(locs) > 0 {
		metaParts = append(metaParts, strings.Join(locs, ", "))
	}
	if len(metaParts) > 0 {
		lines = append(lines, paintPanel(stPanelFaint.Render(truncateTo(strings.Join(metaParts, " · "), inner)), inner))
	}

	if summary := req.InputSummary(); summary != "" && summary != req.ToolCall {
		lines = append(lines, paintPanel(stPanelCyan.Render(truncateTo(summary, inner)), inner))
	}

	// Render a compact preview of any diff/content attached to the permission request.
	previewLines := 0
	for _, c := range req.Content {
		if previewLines >= 8 {
			break
		}
		if c.Type == "diff" {
			if c.Path != "" {
				lines = append(lines, paintPanel(stDiffHdr.Render(truncateTo(relToCwd(c.Path, m.cwd), inner)), inner))
				previewLines++
			}
			if c.OldText != nil {
				for _, l := range capLines(strings.Split(strings.TrimRight(*c.OldText, "\n"), "\n"), 3) {
					if previewLines >= 8 {
						break
					}
					lines = append(lines, paintPanel(stDiffDel.Render(truncateTo("- "+l, inner)), inner))
					previewLines++
				}
			}
			if c.NewText != nil {
				for _, l := range capLines(strings.Split(strings.TrimRight(*c.NewText, "\n"), "\n"), 3) {
					if previewLines >= 8 {
						break
					}
					lines = append(lines, paintPanel(stDiffAdd.Render(truncateTo("+ "+l, inner)), inner))
					previewLines++
				}
			}
		}
	}

	lines = append(lines, paintPanel("", inner))
	for i, o := range req.Options {
		label := o.Name
		if label == "" {
			label = o.OptionID
		}
		num := stPanelAccent.Render(fmt.Sprintf("%d. ", i+1))
		lines = append(lines, paintPanel(num+stChoice.Render(truncateTo(label, max(inner-4, 6))), inner))
	}
	lines = append(lines, paintPanel("", inner))
	lines = append(lines, paintPanel(stModalHint.Render("y allow once · a always · n deny"), inner))
	return stModalBox.Render(strings.Join(lines, "\n"))
}

func (m *model) View() tea.View {
	if m.width == 0 {
		v := tea.NewView("starting…")
		v.BackgroundColor = colBg
		return v
	}
	body := m.bodyLines()
	modal := ""
	switch {
	case len(m.perms) > 0:
		modal = m.permView()
	case m.optPick.open:
		modal = m.optPickView()
	case m.cfgModal.open:
		modal = m.cfgModalView()
	case m.usageModal.open:
		modal = m.usageModalView()
	case m.tasksModal.open:
		modal = m.tasksModalView()
	case m.helpModal.open:
		modal = m.helpModalView()
	case m.pick.open:
		modal = m.pickerView()
	}
	if modal != "" {
		body = m.overlay(body, modal)
		if len(m.perms) == 0 {
			if m.optPick.open {
				// Header (2) + overlayTop + box border/pad (2) + dialog header/search/rule (3)
				m.optPick.listTop = m.bodyTop + m.overlayTop + 5
			} else if m.cfgModal.open {
				// Header (2) + overlayTop + box border/pad (2) + dialog header/subtitle/rule (3)
				m.cfgModal.listTop = m.bodyTop + m.overlayTop + 5
			} else if m.tasksModal.open {
				// Header (2) + overlayTop + box border/pad (2) + dialog header/subtitle/rule (3)
				m.tasksModal.listTop = m.bodyTop + m.overlayTop + 5
			} else if m.pick.open {
				// Header (2) + overlayTop + box border/pad (2) + dialog header/scope/search/rule (4)
				m.pick.listTop = m.bodyTop + m.overlayTop + 6
			}
		}
	}
	v := tea.NewView(m.headerView() + "\n" + body + "\n" + m.composerView() + "\n" + m.footerView())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	// Keep the window/tab title cleanly equal to the session title (without an
	// "agytui · " prefix) so terminal workspaces like Herdr's atuin-threads mod
	// can match the pane directly to its captured Atuin thread and name the tab.
	winTitle := "agytui"
	if t := sanitizeOSCValue(m.title, 192); t != "" {
		winTitle = t
	}
	if m.busy || m.hasActiveBackground() {
		winTitle = "● " + winTitle
	}
	v.WindowTitle = winTitle
	v.BackgroundColor = colBg
	v.ForegroundColor = colText
	return v
}

func (m *model) bodyLines() string {
	bh := m.bodyHeight()
	ls := m.build(m.contentWidth())
	m.focusKeys = ls.focus
	lines := ls.lines
	if len(lines) == 0 {
		lines = m.splash(m.contentWidth(), bh)
	}
	m.lastLines = lines
	m.lineCount = len(lines)

	maxScroll := len(lines) - bh
	if maxScroll < 0 {
		maxScroll = 0
	}
	if m.follow {
		m.scroll = maxScroll
	}
	if m.scroll > maxScroll {
		m.scroll = maxScroll
	}
	if m.scroll < 0 {
		m.scroll = 0
	}
	start := m.scroll
	end := start + bh
	if end > len(lines) {
		end = len(lines)
	}
	shown := make([]string, 0, bh)
	for i, l := range lines[start:end] {
		painted := paintCanvas(l, m.width)
		if m.sel.hasRange() {
			painted = m.sel.highlightLine(start+i, painted, m.width)
		}
		shown = append(shown, painted)
	}

	// record the row under each visible line so a click can find it
	m.screenKeys = m.screenKeys[:0]
	if s := m.scroll; s < len(ls.keys) {
		m.screenKeys = append(m.screenKeys, ls.keys[s:min(s+bh, len(ls.keys))]...)
	}
	for len(shown) < bh {
		shown = append(shown, paintCanvas("", m.width))
		m.screenKeys = append(m.screenKeys, "")
	}

	return strings.Join(shown, "\n")
}

func (m *model) overlay(body, modal string) string {
	bh := m.bodyHeight()
	bl := strings.Split(body, "\n")
	for i := range bl {
		bl[i] = dimBackdropLine(bl[i], m.width)
	}

	ml := strings.Split(modal, "\n")
	mw := 0
	for _, l := range ml {
		if w := ansi.StringWidth(l); w > mw {
			mw = w
		}
	}
	top := (bh - len(ml)) / 2
	if top < 0 {
		top = 0
	}
	m.overlayTop = top
	left := (m.width - mw) / 2
	if left < 0 {
		left = 0
	}
	leftPad := strings.Repeat(" ", left)
	for i, l := range ml {
		row := top + i
		if row >= len(bl) {
			break
		}
		rightPad := max(0, m.width-left-ansi.StringWidth(l))
		bl[row] = canvasBgSeq + leftPad + l + canvasBgSeq + strings.Repeat(" ", rightPad) + "\x1b[0m"
	}
	return strings.Join(bl, "\n")
}

// ---------- helpers ----------

func spread(left, right string, width int) string {
	lw := ansi.StringWidth(left)
	rw := ansi.StringWidth(right)
	pad := width - lw - rw
	if pad < 1 {
		pad = 1
	}
	return left + strings.Repeat(" ", pad) + right
}

func fmtTokens(n int) string {
	if n >= 1_000_000 {
		return fmt.Sprintf("%.1fm", float64(n)/1_000_000)
	}
	if n >= 1_000 {
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	}
	return fmt.Sprintf("%d", n)
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

const helpText = `built-in commands
  /btw [question]  side question with follow-ups (works while busy)
  /usage           account quota progress bars & session token usage
  /context         context window progress bar & session metadata
  /tasks           live subagents & background shells
  /config          configure all ACP options & display settings
  /resume [id]     list or open a past session
  /fork [id]       branch a session into a new one
  /send [prompt]   send next queued prompt now without stopping subagents (or ctrl+enter)
  /model [name]    switch model
  /mode [name]     default · accept-edits · auto · plan
  /effort [level]  low · medium · high · xhigh
  /image [path]    attach an image file or clipboard screenshot (or /image clear)
  /thinking        toggle expanded thinking traces (or ctrl+t)
  /copy            copy last assistant response (or ctrl+y)
  /editor          compose prompt in $EDITOR (or ctrl+g)
  /new             start a fresh session
  /clear           clear the screen
  /help            this list
  /exit, /quit     exit agytui

inline shortcuts
  @file            fuzzy-pick a workspace file into your prompt
  !command         run a local shell command without spending quota
  queueing         press enter while the agent works to queue a follow-up (ctrl+enter sends now, ↑ pops to edit)

anything else starting with / is sent to the agent,
so agy's own commands work: /plan /goal /compact /swarm …

keys & mouse
  enter send/queue · ctrl+enter send now (keeps subagents running) · shift+enter / alt+enter / ctrl+j / \+enter newline
  esc stop/clear (2× when subagents running) · ctrl+c interrupt agent (press twice to exit)
  tab walk tool/thinking rows · enter expand · ctrl+o toggle all · ctrl+t thinking
  ctrl+y / cmd+c copy selection or last answer · cmd+x / ctrl+x cut · ctrl+v / cmd+v paste image or text · cmd+a select all
  drag & drop image files into the terminal to attach them · backspace on empty input removes last image
  ctrl+g open $EDITOR · ↑↓ history / multiline / scroll · pgup/pgdn · mouse wheel
  mouse drag in chat selects & auto-copies · double-click word · triple-click line · right-click copy/paste
  mouse click/drag in input box places cursor & selects text · click tool/thinking row to expand`
