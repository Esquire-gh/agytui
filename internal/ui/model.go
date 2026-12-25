package ui

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"agytui/internal/acp"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	ansi "github.com/charmbracelet/x/ansi"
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

	// sessions
	pick picker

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
	ta.Placeholder = "Ask antigravity anything…  (/ for commands)"
	ta.ShowLineNumbers = false
	ta.CharLimit = 0
	ta.SetVirtualCursor(true)
	ta.Prompt = "❯ "
	ta.Focus()

	km := textarea.DefaultKeyMap()
	km.InsertNewline = key.NewBinding(key.WithKeys("alt+enter", "ctrl+j"), key.WithHelp("alt+enter", "newline"))
	ta.KeyMap = km

	st := ta.Styles()
	st.Focused.Base = lipgloss.NewStyle()
	st.Focused.CursorLine = lipgloss.NewStyle()
	st.Focused.Prompt = stAccent
	st.Focused.Placeholder = stFaint
	st.Focused.Text = stText
	st.Blurred = st.Focused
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
	return tea.Batch(textarea.Blink, waitEvent(m.ev))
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
			m.notice(m.optionList(id))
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
	if resolved == "" {
		m.notice(fmt.Sprintf("unknown %s: %s\n%s", id, value, m.optionList(id)))
		return nil
	}

	sid := m.sessionID
	c := m.c
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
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
				mark = "* "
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
	m.prompt = nil
	m.psel = 0
	m.input.SetHeight(m.inputHeight())
	return m.submit(v)
}

func (m *model) updatePalette() {
	v := m.input.Value()
	m.prompt = nil
	m.psel = 0
	if !strings.HasPrefix(v, "/") || strings.ContainsAny(v, " \n") {
		return
	}
	q := strings.ToLower(v)
	for _, name := range m.allCommands() {
		base := "/" + name
		if strings.HasPrefix(strings.ToLower(base), q) || q == "/" {
			m.prompt = append(m.prompt, base)
			if len(m.prompt) >= 8 {
				break
			}
		}
	}
}

func (m *model) allCommands() []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range []string{"help", "sessions", "fork", "model", "mode", "effort", "context", "new", "clear", "quit"} {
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

// ---------- update ----------

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.layout()
		return m, nil

	case tickMsg:
		if m.busy {
			return m, tick()
		}
		return m, nil

	case Event:
		cmds := m.handleEvent(msg)
		cmds = append(cmds, waitEvent(m.ev))
		return m, tea.Batch(cmds...)

	case turnDoneMsg:
		m.busy = false
		m.input.Placeholder = "Ask antigravity anything…  (/ for commands)"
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
		return m, nil

	case configDoneMsg:
		if msg.err != nil {
			m.notice("config change failed: " + msg.err.Error())
			return m, nil
		}
		if len(msg.cfg) > 0 {
			m.cfg = msg.cfg
			for _, o := range m.cfg {
				if o.ID == "mode" && o.CurrentValue != "" {
					m.mode = o.CurrentValue
				}
			}
		}
		m.notice(fmt.Sprintf("%s → %s", msg.id, m.cfgName(msg.id)))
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
		m.blocks = nil
		m.groups = map[string]bool{}
		m.used, m.size = 0, 0
		m.cost = ""
		m.notice("started a new session " + shortID(m.sessionID))
		return m, nil

	case sessionsMsg:
		m.pick.loading = false
		if msg.err != nil {
			m.pick.err = msg.err.Error()
			m.pick.all = nil
			m.pick.shown = nil
			return m, nil
		}
		m.pick.err = ""
		m.pick.all = msg.sessions
		sort.SliceStable(m.pick.all, func(i, j int) bool {
			return m.pick.all[i].UpdatedAt.After(m.pick.all[j].UpdatedAt)
		})
		m.pickRefresh()
		return m, nil

	case attachMsg:
		if msg.err != nil {
			m.attaching = ""
			m.replay = nil
			m.attachRes = nil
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

	case tea.KeyPressMsg:
		return m.handleKey(msg)

	case tea.MouseWheelMsg:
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
	}
	return m, nil
}

// handleClick toggles the row under the pointer, or opens a session in the picker.
func (m *model) handleClick(y int) tea.Cmd {
	if len(m.perms) > 0 {
		return nil
	}
	if m.pick.open {
		if !m.pickClick(y) {
			return nil
		}
		if s := m.pickSel(); s != nil {
			return m.beginAttach(s.SessionID, false)
		}
		return nil
	}
	row := y - m.bodyTop
	if row < 0 || row >= len(m.screenKeys) {
		return nil
	}
	key := m.screenKeys[row]
	if key == "" {
		return nil
	}
	m.toggle(key)
	return nil
}

func (m *model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := msg.String()

	// permission modal captures everything
	if len(m.perms) > 0 {
		return m.handlePermKey(k)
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
			m.input.SetHeight(m.inputHeight())
			return m, nil
		}
		return m, nil
	case "enter":
		if len(m.prompt) > 0 && m.input.Value() != m.prompt[m.psel] {
			m.input.SetValue(m.prompt[m.psel])
			m.prompt = nil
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
	m.input.SetHeight(m.inputHeight())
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

func capLines(lines []string, max int) []string {
	if len(lines) <= max {
		return lines
	}
	out := append([]string{}, lines[:max]...)
	out = append(out, fmt.Sprintf("… %d more lines", len(lines)-max))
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

func (m *model) layout() {
	w := m.width
	if w < 24 {
		w = 24
	}
	m.input.SetWidth(max(w-5, 10))
	m.input.SetHeight(m.inputHeight())
}

// inputHeight grows the composer with its content, up to six rows.
func (m *model) inputHeight() int {
	n := 1 + strings.Count(m.input.Value(), "\n")
	if n < 1 {
		n = 1
	}
	if n > 6 {
		n = 6
	}
	return n
}

func (m *model) headerHeight() int { return 2 }
func (m *model) footerHeight() int { return 1 }

func (m *model) bodyHeight() int {
	h := m.height - m.headerHeight() - m.footerHeight() - lipgloss.Height(m.composerView()) - 3
	if h < 4 {
		h = 4
	}
	return h
}

func (m *model) clampScrollBottom() {
	max := m.lineCount - m.bodyHeight()
	if max < 0 {
		max = 0
	}
	if m.scroll >= max {
		m.scroll = max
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

func (m *model) splash(w int) []string {
	var b strings.Builder
	b.WriteString("\n")
	b.WriteString(stBoldAcc.Render("agytui") + stFaint.Render("  ·  antigravity over ACP") + "\n\n")
	b.WriteString(stDim.Render("model   ") + stText.Render(m.cfgName("model")) + "\n")
	b.WriteString(stDim.Render("mode    ") + stText.Render(m.mode) + "\n")
	b.WriteString(stDim.Render("effort  ") + stText.Render(m.cfgValue("thought_level")) + "\n")
	if m.tier != "" {
		b.WriteString(stDim.Render("account ") + stText.Render(m.tier) + "\n")
	}
	b.WriteString("\n")
	b.WriteString(stFaint.Render("type a message · / for commands · /sessions to resume") + "\n")
	return indentLines(strings.Split(b.String(), "\n"))
}

func (m *model) headerView() string {
	w := m.width
	name := m.title
	if name == "" {
		name = shortID(m.sessionID)
	}

	status := stFaint.Render("ready")
	if m.busy {
		status = shimmer("working", stAccent.Render, stBoldText.Render)
	}
	if m.attaching != "" {
		status = shimmer("opening", stAccent.Render, stBoldText.Render)
	}
	right := status + " "

	room := max(w-ansi.StringWidth(right)-12, 6)
	left := stBoldAcc.Render("agytui") + stFaint.Render(" · ") + stText.Render(truncateTo(name, room))
	line1 := spread(left, right, w)

	cwdTxt := stFaint.Render(shortPath(m.cwd, max(w-12, 8)))
	line2 := ansi.Truncate(spread(cwdTxt, stFaint.Render(shortID(m.sessionID)), w), w, "")
	return line1 + "\n" + line2
}

func (m *model) composerView() string {
	w := m.width
	box := stComposer
	if m.busy {
		box = stComposerBusy
	}
	inner := max(w-5, 10)
	m.input.SetWidth(inner)
	out := box.Width(w).Render(m.input.View())
	if p := m.paletteView(w); p != "" {
		out = p + "\n" + out
	}
	return out
}

// paletteView is the one-line command hint shown while typing a slash command.
func (m *model) paletteView(w int) string {
	if len(m.prompt) == 0 {
		return ""
	}
	lo := 0
	if m.psel > 4 {
		lo = m.psel - 4
	}
	var chips []string
	for i := lo; i < len(m.prompt) && len(chips) < 6; i++ {
		if i == m.psel {
			chips = append(chips, stSelected.Render(" "+m.prompt[i]+" "))
		} else {
			chips = append(chips, stDim.Render(" "+m.prompt[i]+" "))
		}
	}
	line := "  " + strings.Join(chips, " ")
	if ansi.StringWidth(line) > w {
		line = ansi.Truncate(line, w, "…")
	}
	return line
}

func (m *model) footerView() string {
	w := m.width
	var parts []string
	if n := m.cfgName("model"); n != "" {
		parts = append(parts, stText.Render(n))
	}
	if m.mode != "" {
		parts = append(parts, stDim.Render(m.mode))
	}
	if e := m.cfgValue("thought_level"); e != "" {
		parts = append(parts, stFaint.Render(e))
	}
	if m.size > 0 {
		parts = append(parts, stFaint.Render("ctx "+fmtTokens(m.used)+"/"+fmtTokens(m.size)))
	}
	if m.cost != "" {
		parts = append(parts, stFaint.Render(m.cost))
	}

	hints := []string{"tab or click to expand · ctrl+o all · /sessions resume · esc stop", "tab expand · ctrl+o all · /sessions", "ctrl+o"}
	if m.focusMode {
		hints = []string{"↑↓ move · enter expand · esc done", "enter · esc"}
	} else if len(m.perms) > 0 {
		hints = []string{"1-9 choose · y allow · a always · n deny", "y allow · n deny"}
	} else if m.pick.open {
		hints = []string{"enter open · f fork · esc close", "enter · esc"}
	} else if m.attaching != "" {
		hints = []string{"opening session…", "opening…"}
	} else if m.busy {
		hints = []string{"esc to interrupt", "esc stop"}
	}
	sep := stFaint.Render(" · ")

	hint := hints[len(hints)-1]
	for _, h := range hints {
		if ansi.StringWidth(" "+strings.Join(parts, sep))+ansi.StringWidth(h)+2 <= w {
			hint = h
			break
		}
	}
	for len(parts) > 1 {
		if ansi.StringWidth(" "+strings.Join(parts, sep))+ansi.StringWidth(hint)+2 <= w {
			break
		}
		parts = parts[:len(parts)-1]
	}
	left := " " + strings.Join(parts, sep)
	if room := w - ansi.StringWidth(hint) - 2; ansi.StringWidth(left) > room {
		left = ansi.Truncate(left, max(room, 0), "…")
	}
	hintStyle := stFaint.Render(hint)
	if m.focusMode || m.pick.open {
		hintStyle = stAccent.Render(hint)
	}
	if m.attaching != "" {
		hintStyle = stAccent.Render(shimmer(hint, stAccent.Render, stBoldText.Render))
	}
	return ansi.Truncate(spread(left, hintStyle+" ", w), w, "")
}

func (m *model) permView() string {
	req := m.perms[0]
	var b strings.Builder
	b.WriteString(stModalTitle.Render("Permission required") + "\n\n")
	b.WriteString(stText.Render(req.ToolCall) + "\n")
	if req.Kind != "" {
		b.WriteString(stFaint.Render(req.Kind) + "\n")
	}
	b.WriteString("\n")
	for i, o := range req.Options {
		label := o.Name
		if label == "" {
			label = o.OptionID
		}
		b.WriteString(stChoice.Render(fmt.Sprintf("%d. %s", i+1, label)) + "\n")
	}
	b.WriteString("\n" + stModalHint.Render("y allow once · a always · n deny"))
	return stModalBox.Render(strings.TrimRight(b.String(), "\n"))
}

func (m *model) View() tea.View {
	if m.width == 0 {
		return tea.NewView("starting…")
	}
	body := m.bodyLines()
	modal := ""
	switch {
	case len(m.perms) > 0:
		modal = m.permView()
	case m.pick.open:
		modal = m.pickerView()
	}
	if modal != "" {
		body = m.overlay(body, modal)
		if m.pick.open && len(m.perms) == 0 {
			m.pick.listTop = m.overlayTop + 6
		}
	}
	v := tea.NewView(m.headerView() + "\n" + body + "\n" + m.composerView() + "\n" + m.footerView())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "agytui"
	return v
}

func (m *model) bodyLines() string {
	bh := m.bodyHeight()
	ls := m.build(m.contentWidth())
	m.focusKeys = ls.focus
	lines := ls.lines
	if len(lines) == 0 {
		lines = m.splash(m.contentWidth())
	}
	for i := range lines {
		lines[i] = ansi.Truncate(lines[i], m.width, "…")
	}
	m.lineCount = len(lines)

	max := len(lines) - bh
	if max < 0 {
		max = 0
	}
	if m.follow {
		m.scroll = max
	}
	if m.scroll > max {
		m.scroll = max
	}
	if m.scroll < 0 {
		m.scroll = 0
	}
	start := m.scroll
	end := start + bh
	if end > len(lines) {
		end = len(lines)
	}
	shown := lines[start:end]

	// record the row under each visible line so a click can find it
	m.screenKeys = m.screenKeys[:0]
	if s := m.scroll; s < len(ls.keys) {
		m.screenKeys = append(m.screenKeys, ls.keys[s:min(s+bh, len(ls.keys))]...)
	}
	for len(shown) < bh {
		shown = append(shown, "")
		m.screenKeys = append(m.screenKeys, "")
	}

	return strings.Join(shown, "\n")
}

func (m *model) overlay(body, modal string) string {
	bh := m.bodyHeight()
	bl := strings.Split(body, "\n")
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
	for i, l := range ml {
		row := top + i
		if row >= len(bl) {
			break
		}
		bl[row] = ansi.Truncate(strings.Repeat(" ", left)+l, m.width, "")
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
  enter send · alt+enter newline · esc interrupt
  tab walk tool rows · enter expand · ctrl+o all
  up/down, pgup/pgdn, wheel  scroll
sessions
  ↑↓ move · enter open · ^f fork · ^n new
  tab include other folders · type to filter · esc close`
