package ui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"agytui/internal/acp"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	ansi "github.com/charmbracelet/x/ansi"
)

const (
	defaultPlaceholder = "Ask anything…  (shift+enter newline · / for commands)"
	maxComposerRows    = 8
)

// animOff turns off the spinner and shimmer for people who want a still screen.
var animOff = os.Getenv("AGYTUI_NO_ANIM") != ""

// Event is one asynchronous thing the ACP agent did.
type Event struct {
	Update *acp.Update
	Perm   *acp.PermissionRequest
	Log    string
}

type turnDoneMsg struct {
	started time.Time
	err     error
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

	// screen mapping for clicks
	screenKeys []string
	bodyTop    int
	lineCount  int
	overlayTop int

	input  textarea.Model
	prompt []string
	psel   int

	// session
	sessionID string
	title     string
	modes     []acp.Mode
	mode      string
	cfg       []acp.ConfigOption
	commands  []acp.Command
	tier      string

	// sessions & option dialogs
	pick    picker
	optPick optionPicker
	scache  sessionCache

	// attaching captures the history the agent replays during session/load
	attaching  string
	attachSeq  int
	attachRes  *acp.SessionResult
	attachFork bool
	replay     []acp.Update

	// telemetry
	used, size int
	cost       string

	busy      bool
	turnStart time.Time

	perms []acp.PermissionRequest
}

// Option adjusts the model at construction.
type Option func(*model)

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
		key.WithKeys("shift+enter", "alt+enter", "ctrl+j", "ctrl+enter"),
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
	st.Blurred = st.Focused
	st.Cursor.Color = colAccent
	ta.SetStyles(st)

	m := &model{
		c:         c,
		ev:        ev,
		cwd:       cwd,
		input:     ta,
		follow:    true,
		groups:    map[string]bool{},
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
	cmds := []tea.Cmd{textarea.Blink, waitEvent(m.ev)}
	if cmd := m.prefetchSessions("cwd"); cmd != nil {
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

func (m *model) submit(text string) tea.Cmd {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if m.attaching != "" {
		m.notice("still opening a session")
		return nil
	}
	if handled, cmd := m.slash(text); handled {
		return cmd
	}

	m.blocks = append(m.blocks, &block{kind: bkUser, text: text})
	m.blocks = append(m.blocks, &block{kind: bkText, streaming: true})
	m.busy = true
	m.turnStart = time.Now()
	m.input.Placeholder = ""
	m.follow = true
	m.focusMode = false
	m.focusKey = ""

	sid := m.sessionID
	c := m.c
	start := m.turnStart
	return tea.Batch(tick(), func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		debugf("prompt start sid=%s", sid)
		err := c.Call(ctx, "session/prompt", map[string]any{
			"sessionId": sid,
			"prompt":    []map[string]any{{"type": "text", "text": text}},
		}, nil)
		debugf("prompt done err=%v", err)
		return turnDoneMsg{started: start, err: err}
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
		return true, tea.Quit
	case "/clear":
		m.blocks = nil
		m.groups = map[string]bool{}
		m.follow = true
		return true, nil
	case "/help":
		m.notice(helpText)
		return true, nil
	case "/model", "/mode", "/effort":
		id := map[string]string{"/model": "model", "/mode": "mode", "/effort": "thought_level"}[cmd]
		if arg == "" {
			m.openOptions(id)
			return true, nil
		}
		return true, m.setConfig(id, arg)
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
	case "/context":
		m.notice(fmt.Sprintf("context  %s / %s", fmtTokens(m.used), fmtTokens(m.size)))
		return true, nil
	}
	return false, nil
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
		m.notice(fmt.Sprintf("unknown %s: %s\n%s", optionCmd(id), value, m.optionList(id)))
		return nil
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

func (m *model) notice(s string) {
	m.blocks = append(m.blocks, &block{kind: bkNotice, text: s})
	m.follow = true
}

// ---------- input plumbing ----------

func (m *model) submitInput() tea.Cmd {
	v := m.input.Value()
	if strings.TrimSpace(v) == "" {
		return nil
	}
	m.input.Reset()
	m.input.SetHeight(1)
	m.prompt = nil
	m.psel = 0
	return m.submit(v)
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
	for _, n := range []string{"sessions", "new", "fork", "model", "mode", "effort", "context", "clear", "help", "quit"} {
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
	case "/sessions", "/resume", "/new", "/fork", "/model", "/mode", "/effort", "/context", "/clear", "/help", "/quit", "/exit", "/q":
		return true
	}
	return false
}

func (m *model) commandDesc(cmd string) string {
	switch cmd {
	case "/sessions":
		return "resume or switch session"
	case "/new":
		return "start a fresh session"
	case "/fork":
		return "branch this session"
	case "/model":
		return "switch model"
	case "/mode":
		return "default · accept-edits · auto · plan"
	case "/effort":
		return "low · medium · high · xhigh"
	case "/context":
		return "show context token usage"
	case "/clear":
		return "clear transcript"
	case "/help":
		return "show commands and keys"
	case "/quit":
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

	case tickMsg:
		if m.busy || m.attaching != "" || m.pick.loading {
			return m, tick()
		}
		return m, nil

	case Event:
		cmds := m.handleEvent(msg)
		cmds = append(cmds, waitEvent(m.ev))
		return m, tea.Batch(cmds...)

	case turnDoneMsg:
		m.busy = false
		m.input.Placeholder = defaultPlaceholder
		m.finalizeText()
		if msg.err != nil && !strings.Contains(msg.err.Error(), "cancelled") {
			m.blocks = append(m.blocks, &block{kind: bkError, text: msg.err.Error()})
		} else {
			m.blocks = append(m.blocks, &block{
				kind:    bkTurn,
				agent:   "antigravity",
				model:   m.cfgName("model"),
				started: msg.started,
				ended:   time.Now(),
			})
		}
		m.follow = true
		return m, m.prefetchSessions("cwd")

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
		m.notice(fmt.Sprintf("%s → %s", optionCmd(msg.id), name))
		return m, nil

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
		m.notice("started a new session " + shortID(m.sessionID))
		return m, m.prefetchSessions("cwd")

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
		return m, nil

	case tea.PasteMsg:
		if len(m.perms) > 0 {
			return m, nil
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
		// Normalize CRLF / CR so bracketed pastes always produce real newlines.
		normalized := strings.ReplaceAll(msg.Content, "\r\n", "\n")
		normalized = strings.ReplaceAll(normalized, "\r", "\n")
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(tea.PasteMsg{Content: normalized})
		m.updatePalette()
		return m, cmd

	case tea.KeyPressMsg:
		return m.handleKey(msg)

	case tea.MouseWheelMsg:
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
		if msg.Button == tea.MouseLeft {
			return m, m.handleClick(msg.Y)
		}
		return m, nil

	default:
		// Forward non-key messages (e.g. cursor.BlinkMsg) to the textarea so the
		// virtual cursor blinks and stays in sync.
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

	// permission modal captures everything
	if len(m.perms) > 0 {
		return m.handlePermKey(k)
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
		case "enter", " ":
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
			return m, tea.Quit
		}
		m.focusMode = false
		m.focusKey = ""
	}

	switch k {
	case "ctrl+c":
		return m, tea.Quit
	case "esc":
		if m.busy {
			m.c.Notify("session/cancel", map[string]any{"sessionId": m.sessionID})
			m.notice("interrupt requested")
			return m, nil
		}
		if m.input.Value() != "" {
			m.input.Reset()
			m.input.SetHeight(1)
			m.prompt = nil
			m.psel = 0
			return m, nil
		}
		return m, nil
	case "enter":
		if len(m.prompt) > 0 && m.input.Value() != m.prompt[m.psel] {
			picked := m.prompt[m.psel]
			m.input.SetValue(picked)
			m.input.CursorEnd()
			m.prompt = nil
			m.psel = 0
			if !m.busy && m.attaching == "" && isBuiltInSlash(picked) {
				return m, m.submitInput()
			}
			return m, nil
		}
		if m.continueBackslash() {
			m.updatePalette()
			return m, nil
		}
		m.prompt = nil
		if m.busy || m.attaching != "" {
			return m, nil
		}
		return m, m.submitInput()
	case "tab":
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
		m.follow = false
		m.scroll--
		if m.scroll < 0 {
			m.scroll = 0
		}
		return m, nil
	case "down":
		if len(m.prompt) > 0 {
			m.psel = (m.psel + 1) % len(m.prompt)
			return m, nil
		}
		if m.inputMultiline() {
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(msg)
			return m, cmd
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
	case "ctrl+l":
		m.blocks = nil
		m.groups = map[string]bool{}
		m.follow = true
		return m, nil
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.updatePalette()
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
	return m, nil
}

func (m *model) finalizeText() {
	for _, b := range m.blocks {
		if b.kind == bkText || b.kind == bkThought || b.kind == bkUser {
			b.streaming = false
		}
		if b.kind == bkTool && (b.status == "in_progress" || b.status == "pending") {
			b.status = "completed"
			b.ended = time.Now()
		}
	}
}

// ---------- event handling ----------

func (m *model) handleEvent(e Event) []tea.Cmd {
	var cmds []tea.Cmd
	if e.Perm != nil {
		m.perms = append(m.perms, *e.Perm)
		return cmds
	}
	if e.Update == nil {
		return cmds
	}
	u := *e.Update
	debugf("update %s", u.SessionUpdate)
	if m.attaching != "" {
		// session/load replays the history as normal updates; hold them until
		// the agent stops talking, then draw them in one pass.
		m.replay = append(m.replay, u)
		m.attachSeq++
		cmds = append(cmds, settleAttach(m.attachSeq))
		return cmds
	}
	m.applyUpdate(u)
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
			b := m.textBlock(bkText)
			b.text += t
		}
	case "agent_thought_chunk":
		if t := u.Text(); t != "" {
			b := m.textBlock(bkThought)
			b.text += t
		}
	case "tool_call":
		b := m.toolBlock(u.ToolCallID)
		b.title = u.Title
		b.toolKind = u.Kind
		b.status = u.Status
		if b.status == "" {
			b.status = "pending"
		}
		if b.started.IsZero() {
			b.started = time.Now()
		}
		m.addToolContent(b, u)
	case "tool_call_update":
		b := m.toolBlock(u.ToolCallID)
		if u.Title != "" {
			b.title = u.Title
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
		m.used, m.size = u.Used, u.Size
		if u.Cost != nil {
			m.cost = fmt.Sprintf("%.2f %s", u.Cost.Amount, u.Cost.Currency)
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
	for _, c := range u.ToolContents() {
		switch c.Type {
		case "diff":
			if c.Path != "" {
				b.detail = append(b.detail, detailLine{kind: "hdr", text: c.Path})
			}
			if c.OldText != nil {
				for _, l := range capLines(strings.Split(strings.TrimRight(*c.OldText, "\n"), "\n"), 20) {
					b.detail = append(b.detail, detailLine{kind: "del", text: "- " + l})
				}
			}
			if c.NewText != nil {
				for _, l := range capLines(strings.Split(strings.TrimRight(*c.NewText, "\n"), "\n"), 20) {
					b.detail = append(b.detail, detailLine{kind: "add", text: "+ " + l})
				}
			}
		case "content":
			if c.Content != nil && c.Content.Text != "" {
				for _, l := range capLines(trimBlank(strings.Split(c.Content.Text, "\n")), 8) {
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
	cardW := min(max(w-4, 24), 60)
	inner := max(cardW-4, 16)

	var blockLines []string
	// OpenCode-inspired centered wordmark
	logo := stBoldAcc.Render("agytui") + stFaint.Render("  ·  antigravity")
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
	rows = append(rows, kv("folder", shortPath(m.cwd, max(inner-10, 6))))

	rail := stUserRail.Render("┃")
	leftPad := strings.Repeat(" ", max((m.width-cardW-1)/2, 0))
	blockLines = append(blockLines, leftPad+rail+paintPanel("", cardW))
	for _, r := range rows {
		blockLines = append(blockLines, leftPad+rail+r)
	}
	blockLines = append(blockLines, leftPad+rail+paintPanel("", cardW))
	blockLines = append(blockLines, "")

	hints := stFaint.Render("/sessions") + stDim.Render(" resume  ·  ") +
		stFaint.Render("/model") + stDim.Render(" switch  ·  ") +
		stFaint.Render("/help") + stDim.Render(" commands")
	if m.width < 52 {
		hints = stFaint.Render("/sessions · /model · /help")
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

	var status string
	switch {
	case m.attaching != "":
		status = shimmer("● opening", stPanelAccent.Render, stPanelBold.Render)
	case m.busy:
		status = shimmer("● working", stPanelAccent.Render, stPanelBold.Render)
	default:
		status = stPanelGreen.Render("● ") + stPanelFaint.Render("ready")
	}

	right1 := status
	if m.size > 0 && w >= 52 {
		pct := (m.used * 100) / m.size
		ctxTxt := stPanelFaint.Render(fmt.Sprintf("%s · %d%%", fmtTokens(m.used), pct))
		right1 = ctxTxt + stPanelFaint.Render("   ") + status
	}
	right1 += "  "

	room := max(w-ansi.StringWidth(right1)-14, 6)
	left1 := "  " + stPanelBoldAc.Render("agytui") + stPanelFaint.Render(" · ") + stPanelBold.Render(truncateTo(name, room))
	line1 := paintPanel(spread(left1, right1, w), w)

	// OpenCode-style half-block bottom edge separates the #0b253a bar cleanly
	// from the #011627 transcript canvas without wasting a full empty row.
	line2 := stPanelCap.Render(strings.Repeat("▀", max(w, 0)))

	return line1 + "\n" + line2
}

func (m *model) composerView() string {
	w := m.width
	outerPad, cardW, textW := m.composerGeometry()
	m.input.SetWidth(textW)

	bodyW := max(cardW-1, 10) // cardW minus the 1-cell left rail
	margin := strings.Repeat(" ", outerPad)
	railStyle := m.modeRailStyle()
	rail := railStyle.Render("┃")

	var rows []string

	// Floating slash autocomplete menu directly above composer when active
	if pal := m.paletteView(outerPad, cardW); len(pal) > 0 {
		rows = append(rows, pal...)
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
	} else if m.busy {
		rightMeta = stPanelAccent.Render("esc interrupt")
	} else if m.size > 0 && w < 52 {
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
	case m.optPick.open:
		hints = []string{"↑↓ move · enter select · type to filter · esc close", "↑↓ · enter select · esc"}
	case m.pick.open:
		hints = []string{"↑↓ move · enter open · ^f fork · ^n new · tab folders · esc close", "enter open · ^f fork · esc"}
	case m.attaching != "":
		hints = []string{"opening session…", "opening…"}
	case m.busy:
		hints = []string{"esc interrupt · ctrl+o tools · ↑↓ scroll", "esc stop"}
	default:
		hints = []string{"/sessions resume · /model switch · /effort level · /help", "/sessions · /model · /help", "/help"}
	}

	var leftRaw, leftStyled string
	if !m.follow && m.lineCount > m.bodyHeight() {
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
	if m.focusMode || m.pick.open || m.optPick.open {
		hintStyled = stAccent.Render(hint)
	}
	if m.attaching != "" {
		hintStyled = shimmer(hint, stAccent.Render, stBoldText.Render)
	}
	return paintCanvas(spread(left, hintStyled+pad, w), w)
}

func (m *model) permView() string {
	req := m.perms[0]
	bw := min(max(m.width-4, 24), 72)
	inner := max(bw-stModalBox.GetHorizontalFrameSize(), 16)

	var lines []string
	lines = append(lines, paintPanel(spread(stModalTitle.Render("Permission required"), stModalHint.Render("esc deny"), inner), inner))
	lines = append(lines, paintPanel(stPanelRule.Render(strings.Repeat("─", inner)), inner))
	lines = append(lines, paintPanel(stPanelBold.Render(truncateTo(req.ToolCall, inner)), inner))
	if req.Kind != "" {
		lines = append(lines, paintPanel(stPanelFaint.Render(truncateTo(req.Kind, inner)), inner))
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
	case m.pick.open:
		modal = m.pickerView()
	}
	if modal != "" {
		body = m.overlay(body, modal)
		if len(m.perms) == 0 {
			if m.optPick.open {
				// Header (2) + overlayTop + box border/pad (2) + dialog header/search/rule (3)
				m.optPick.listTop = m.bodyTop + m.overlayTop + 5
			} else if m.pick.open {
				// Header (2) + overlayTop + box border/pad (2) + dialog header/scope/search/rule (4)
				m.pick.listTop = m.bodyTop + m.overlayTop + 6
			}
		}
	}
	v := tea.NewView(m.headerView() + "\n" + body + "\n" + m.composerView() + "\n" + m.footerView())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "agytui"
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
	for _, l := range lines[start:end] {
		shown = append(shown, paintCanvas(l, m.width))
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
  /sessions        list past sessions in this folder
  /resume [id]     open a session (picker when no id)
  /fork [id]       branch a session into a new one
  /model [name]    switch model
  /mode [name]     default · accept-edits · auto · plan
  /effort [level]  low · medium · high
  /context         show context usage
  /new             start a fresh session
  /clear           clear the screen
  /help            this list
  /quit            exit

anything else starting with / is sent to the agent,
so agy's own commands work: /plan /goal /compact /swarm /usage …
keys
  enter send · shift+enter / alt+enter / ctrl+j / \+enter newline · esc interrupt
  tab walk tool rows · enter expand · ctrl+o all
  up/down (multiline cursor or scroll) · pgup/pgdn · wheel scroll
sessions
  ↑↓ move · enter open · ^f fork · ^n new · ^r refresh
  tab include other folders · type to filter · esc close`
