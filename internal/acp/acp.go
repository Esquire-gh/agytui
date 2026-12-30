// Package acp is a full Agent Client Protocol v1 client over stdio.
// It spawns an agent (such as `agy acp`), speaks newline-delimited JSON-RPC,
// serves client-side fs and terminal requests, and surfaces session updates,
// permission requests, and process lifecycle events to the caller.
package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ---------- wire types ----------

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

type envelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// InitializeResult is returned by the ACP initialize handshake.
type InitializeResult struct {
	ProtocolVersion   int               `json:"protocolVersion"`
	AgentCapabilities AgentCapabilities `json:"agentCapabilities"`
	AgentInfo         AgentInfo         `json:"agentInfo"`
	AuthMethods       []AuthMethod      `json:"authMethods,omitempty"`
	Meta              SessionMeta       `json:"_meta,omitempty"`
}

// Tier returns any account tier reported during initialize.
func (r InitializeResult) Tier() string { return r.Meta.Antigravity.Tier.Name }

type AgentInfo struct {
	Name    string `json:"name,omitempty"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version,omitempty"`
}

type AuthMethod struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type PromptCapabilities struct {
	Image           bool `json:"image,omitempty"`
	Audio           bool `json:"audio,omitempty"`
	EmbeddedContext bool `json:"embeddedContext,omitempty"`
}

type SessionCapabilities struct {
	Resume                map[string]any `json:"resume,omitempty"`
	Close                 map[string]any `json:"close,omitempty"`
	Load                  map[string]any `json:"load,omitempty"`
	List                  map[string]any `json:"list,omitempty"`
	Fork                  map[string]any `json:"fork,omitempty"`
	AdditionalDirectories map[string]any `json:"additionalDirectories,omitempty"`
}

type AgentCapabilities struct {
	LoadSession         bool                `json:"loadSession,omitempty"`
	PromptCapabilities  PromptCapabilities  `json:"promptCapabilities,omitempty"`
	SessionCapabilities SessionCapabilities `json:"sessionCapabilities,omitempty"`
}

func (a AgentCapabilities) SupportsClose() bool { return a.SessionCapabilities.Close != nil }

// Content is a text/resource/image content block on a message chunk.
type Content struct {
	Type     string    `json:"type"`
	Text     string    `json:"text,omitempty"`
	URI      string    `json:"uri,omitempty"`
	MimeType string    `json:"mimeType,omitempty"`
	Data     string    `json:"data,omitempty"`
	Resource *Resource `json:"resource,omitempty"`
}

// Resource is an embedded file/resource attached to a prompt or tool output.
type Resource struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text,omitempty"`
}

// ToolLocation is a file/line location touched by a tool call.
type ToolLocation struct {
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
}

// ToolContent is one entry of a tool call's content array.
type ToolContent struct {
	Type       string   `json:"type"`
	Content    *Content `json:"content,omitempty"`
	Path       string   `json:"path,omitempty"`
	OldText    *string  `json:"oldText,omitempty"`
	NewText    *string  `json:"newText,omitempty"`
	TerminalID string   `json:"terminalId,omitempty"`
}

// PlanEntry is one step of an agent plan.
type PlanEntry struct {
	Content  string `json:"content"`
	Status   string `json:"status"`
	Priority string `json:"priority,omitempty"`
}

// Cost is the session cost reported by usage updates.
type Cost struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
}

// TurnUsage holds token counts reported in usage_update _meta or session/prompt results.
type TurnUsage struct {
	InputTokens       int `json:"inputTokens,omitempty"`
	OutputTokens      int `json:"outputTokens,omitempty"`
	CachedReadTokens  int `json:"cachedReadTokens,omitempty"`
	CachedWriteTokens int `json:"cachedWriteTokens,omitempty"`
	ThoughtTokens     int `json:"thoughtTokens,omitempty"`
	TotalTokens       int `json:"totalTokens,omitempty"`
}

// Empty reports whether all token counts are zero.
func (u *TurnUsage) Empty() bool {
	if u == nil {
		return true
	}
	return u.InputTokens == 0 && u.OutputTokens == 0 && u.ThoughtTokens == 0 && u.CachedReadTokens == 0 && u.TotalTokens == 0
}

// UpdateMeta holds vendor-specific metadata on a session/update (such as agy turnUsage).
type UpdateMeta struct {
	Antigravity struct {
		TurnUsage *TurnUsage `json:"turnUsage,omitempty"`
	} `json:"antigravity,omitempty"`
}

// Command is an agent-advertised slash command.
type Command struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// PromptResult is returned by session/prompt.
type PromptResult struct {
	StopReason string     `json:"stopReason,omitempty"`
	Usage      *TurnUsage `json:"usage,omitempty"`
}

// Update is a session/update payload. Only the fields each variant uses are set.
type Update struct {
	SessionID     string          `json:"-"` // populated from outer params.sessionId
	SessionUpdate string          `json:"sessionUpdate"`
	MessageID     string          `json:"messageId,omitempty"`
	Content       json.RawMessage `json:"content,omitempty"`
	ToolCallID    string          `json:"toolCallId,omitempty"`
	Name          string          `json:"name,omitempty"`
	Title         string          `json:"title,omitempty"`
	Kind          string          `json:"kind,omitempty"`
	Status        string          `json:"status,omitempty"`
	Locations     []ToolLocation  `json:"locations,omitempty"`
	Args          json.RawMessage `json:"args,omitempty"`
	RawInput      json.RawMessage `json:"rawInput,omitempty"`
	RawOutput     json.RawMessage `json:"rawOutput,omitempty"`
	Entries       []PlanEntry     `json:"entries,omitempty"`
	Used          int             `json:"used,omitempty"`
	Size          int             `json:"size,omitempty"`
	Cost          *Cost           `json:"cost,omitempty"`
	Meta          *UpdateMeta     `json:"_meta,omitempty"`
	Commands      []Command       `json:"availableCommands,omitempty"`
	ModeID        string          `json:"currentModeId,omitempty"`
	ConfigOptions []ConfigOption  `json:"configOptions,omitempty"`
}

// Text returns the text of a message or thought chunk.
func (u Update) Text() string {
	if len(u.Content) == 0 {
		return ""
	}
	var c Content
	if err := json.Unmarshal(u.Content, &c); err != nil {
		return ""
	}
	return c.Text
}

// ToolContents returns the content array of a tool call update, if any.
func (u Update) ToolContents() []ToolContent {
	if len(u.Content) == 0 || u.ToolCallID == "" {
		return nil
	}
	var cs []ToolContent
	if err := json.Unmarshal(u.Content, &cs); err != nil {
		return nil
	}
	return cs
}

// TurnUsage extracts per-turn token counts from _meta if present.
func (u Update) TurnUsage() *TurnUsage {
	if u.Meta == nil {
		return nil
	}
	return u.Meta.Antigravity.TurnUsage
}

// InputMap decodes rawInput (falling back to args) as a JSON object when present.
func (u Update) InputMap() map[string]any {
	raw := u.RawInput
	if len(raw) == 0 {
		raw = u.Args
	}
	if len(raw) == 0 {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	return m
}

// OutputText decodes rawOutput into readable text whether it's a JSON string,
// an object with common output fields, or arbitrary JSON.
func (u Update) OutputText() string {
	return decodeRawText(u.RawOutput)
}

func decodeRawText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err == nil {
		for _, k := range []string{"output", "stdout", "content", "text", "result", "error", "message"} {
			if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
				return v
			}
		}
		if b, err := json.MarshalIndent(m, "", "  "); err == nil {
			return string(b)
		}
	}
	return strings.TrimSpace(string(raw))
}

// ---------- session shapes ----------

type Mode struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type Modes struct {
	CurrentModeID  string `json:"currentModeId"`
	AvailableModes []Mode `json:"availableModes"`
}

type ModelInfo struct {
	ModelID     string `json:"modelId"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type Models struct {
	CurrentModelID  string      `json:"currentModelId,omitempty"`
	AvailableModels []ModelInfo `json:"availableModels,omitempty"`
}

type ConfigChoice struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type ConfigOption struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Category     string         `json:"category,omitempty"`
	Type         string         `json:"type,omitempty"`
	Description  string         `json:"description,omitempty"`
	CurrentValue string         `json:"currentValue"`
	Options      []ConfigChoice `json:"options"`
}

// SessionResult is what session/new, session/load, session/resume and
// session/fork all return.
type SessionResult struct {
	SessionID     string         `json:"sessionId"`
	Modes         *Modes         `json:"modes,omitempty"`
	Models        *Models        `json:"models,omitempty"`
	ConfigOptions []ConfigOption `json:"configOptions,omitempty"`
	Meta          SessionMeta    `json:"_meta,omitempty"`
}

// SessionMeta is the agent's own annotation on a session. agy puts the
// account tier here.
type SessionMeta struct {
	Antigravity struct {
		Tier struct {
			Name       string `json:"name"`
			ID         string `json:"id"`
			UpgradeURI string `json:"upgradeUri"`
		} `json:"tier"`
	} `json:"antigravity"`
}

// Tier returns the account tier name, such as "Google AI Ultra".
func (r SessionResult) Tier() string { return r.Meta.Antigravity.Tier.Name }

// SessionSummary is one entry of session/list.
type SessionSummary struct {
	SessionID string    `json:"sessionId"`
	Cwd       string    `json:"cwd"`
	Title     string    `json:"title,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ListSessionsResult is the result of session/list.
type ListSessionsResult struct {
	Sessions   []SessionSummary `json:"sessions"`
	NextCursor string           `json:"nextCursor,omitempty"`
}

// PermissionOption is one choice in a permission request.
type PermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

// PermissionRequest is an agent request for approval of a tool call.
type PermissionRequest struct {
	ID         int64
	SessionID  string
	ToolCallID string
	ToolCall   string
	Kind       string
	RawInput   json.RawMessage
	Locations  []ToolLocation
	Content    []ToolContent
	Options    []PermissionOption
}

// InputSummary returns a short human-readable preview of the permission request's
// command or file target extracted from rawInput or locations.
func (p PermissionRequest) InputSummary() string {
	if len(p.RawInput) > 0 {
		var m map[string]any
		if json.Unmarshal(p.RawInput, &m) == nil {
			for _, k := range []string{"CommandLine", "command", "cmd", "Path", "path", "TargetFile", "file_path", "url", "Url"} {
				if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
					return strings.TrimSpace(v)
				}
			}
		}
	}
	if len(p.Locations) > 0 && p.Locations[0].Path != "" {
		if p.Locations[0].Line > 0 {
			return fmt.Sprintf("%s:%d", p.Locations[0].Path, p.Locations[0].Line)
		}
		return p.Locations[0].Path
	}
	return ""
}

// Handlers receive asynchronous agent activity.
type Handlers struct {
	Update     func(Update)
	Permission func(PermissionRequest)
	Log        func(string)
	Exit       func(error)
}

// ---------- client ----------

// Client is one running ACP agent process.
type Client struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	writeMu sync.Mutex

	next    int64
	mu      sync.Mutex
	pending map[int64]chan *envelope

	permsMu sync.Mutex
	perms   map[int64]chan string

	capMu    sync.Mutex
	captures map[string]*strings.Builder

	terms *termManager
	h     Handlers

	closed atomic.Bool
}

// Start spawns argv and begins reading its JSON-RPC stream.
func Start(ctx context.Context, argv []string, h Handlers) (*Client, error) {
	if len(argv) == 0 {
		return nil, errors.New("acp: empty agent command")
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("acp: start %s: %w", argv[0], err)
	}
	c := &Client{
		cmd:      cmd,
		stdin:    stdin,
		pending:  make(map[int64]chan *envelope),
		perms:    make(map[int64]chan string),
		captures: make(map[string]*strings.Builder),
		terms:    newTermManager(),
		h:        h,
	}
	go c.readLoop(stdout)
	go c.drainStderr(stderr)
	return c, nil
}

func (c *Client) drainStderr(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		if c.h.Log != nil {
			c.h.Log(sc.Text())
		}
	}
}

func (c *Client) readLoop(r io.Reader) {
	br := bufio.NewReaderSize(r, 1<<16)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			c.dispatch(line)
		}
		if err != nil {
			cerr := fmt.Errorf("acp: agent stream closed: %w", err)
			c.fail(cerr)
			if !c.closed.Load() && c.h.Exit != nil {
				c.h.Exit(cerr)
			}
			return
		}
	}
}

// newStreamClient creates an ACP client attached to an arbitrary reader/writer
// pair (used by unit tests to drive the full JSON-RPC loop in-process).
func newStreamClient(r io.Reader, w io.WriteCloser, h Handlers) *Client {
	c := &Client{
		stdin:    w,
		pending:  make(map[int64]chan *envelope),
		perms:    make(map[int64]chan string),
		captures: make(map[string]*strings.Builder),
		terms:    newTermManager(),
		h:        h,
	}
	go c.readLoop(r)
	return c
}

func (c *Client) fail(err error) {
	c.mu.Lock()
	for id, ch := range c.pending {
		select {
		case ch <- &envelope{Error: &rpcError{Code: -32000, Message: err.Error()}}:
		default:
		}
		delete(c.pending, id)
	}
	c.mu.Unlock()

	c.permsMu.Lock()
	for id, ch := range c.perms {
		select {
		case ch <- "":
		default:
		}
		delete(c.perms, id)
	}
	c.permsMu.Unlock()
}

func (c *Client) dispatch(line []byte) {
	var env envelope
	if err := json.Unmarshal(line, &env); err != nil {
		return
	}
	hasID := len(env.ID) > 0 && string(env.ID) != "null"

	switch {
	case env.Method == "" && hasID:
		var id int64
		if json.Unmarshal(env.ID, &id) != nil {
			return
		}
		c.mu.Lock()
		ch := c.pending[id]
		delete(c.pending, id)
		c.mu.Unlock()
		if ch != nil {
			ch <- &env
		}
	case env.Method != "" && !hasID:
		if env.Method != "session/update" {
			return
		}
		var p struct {
			SessionID string `json:"sessionId"`
			Update    Update `json:"update"`
		}
		if json.Unmarshal(env.Params, &p) != nil {
			return
		}
		p.Update.SessionID = p.SessionID
		if p.SessionID != "" {
			c.capMu.Lock()
			buf, captured := c.captures[p.SessionID]
			if captured && p.Update.SessionUpdate == "agent_message_chunk" {
				buf.WriteString(p.Update.Text())
			}
			c.capMu.Unlock()
			if captured {
				return
			}
		}
		if c.h.Update != nil {
			c.h.Update(p.Update)
		}
	case env.Method != "" && hasID:
		go c.handleAgentRequest(&env)
	}
}

func (c *Client) handleAgentRequest(env *envelope) {
	switch env.Method {
	case "session/request_permission":
		var p struct {
			SessionID string `json:"sessionId"`
			ToolCall  struct {
				ToolCallID string          `json:"toolCallId"`
				Title      string          `json:"title"`
				Kind       string          `json:"kind"`
				Status     string          `json:"status"`
				RawInput   json.RawMessage `json:"rawInput"`
				Locations  []ToolLocation  `json:"locations"`
				Content    []ToolContent   `json:"content"`
			} `json:"toolCall"`
			Options []PermissionOption `json:"options"`
		}
		if json.Unmarshal(env.Params, &p) != nil {
			c.replyError(env.ID, -32602, "invalid permission params")
			return
		}
		var id int64
		_ = json.Unmarshal(env.ID, &id)

		ch := make(chan string, 1)
		c.permsMu.Lock()
		c.perms[id] = ch
		c.permsMu.Unlock()

		if c.h.Permission != nil {
			c.h.Permission(PermissionRequest{
				ID:         id,
				SessionID:  p.SessionID,
				ToolCallID: p.ToolCall.ToolCallID,
				ToolCall:   p.ToolCall.Title,
				Kind:       p.ToolCall.Kind,
				RawInput:   p.ToolCall.RawInput,
				Locations:  p.ToolCall.Locations,
				Content:    p.ToolCall.Content,
				Options:    p.Options,
			})
		}

		var selected string
		select {
		case selected = <-ch:
		case <-time.After(10 * time.Minute):
			selected = ""
		}
		c.permsMu.Lock()
		delete(c.perms, id)
		c.permsMu.Unlock()

		var outcome any
		if selected == "" {
			outcome = map[string]any{"outcome": "cancelled"}
		} else {
			outcome = map[string]any{"outcome": "selected", "optionId": selected}
		}
		c.reply(env.ID, map[string]any{"outcome": outcome})

	case "fs/read_text_file":
		c.handleReadTextFile(env.ID, env.Params)
	case "fs/write_text_file":
		c.handleWriteTextFile(env.ID, env.Params)
	case "terminal/create":
		c.handleTermCreate(env.ID, env.Params)
	case "terminal/output":
		c.handleTermOutput(env.ID, env.Params)
	case "terminal/wait_for_exit":
		c.handleTermWait(env.ID, env.Params)
	case "terminal/kill":
		c.handleTermKill(env.ID, env.Params)
	case "terminal/release":
		c.handleTermRelease(env.ID, env.Params)
	default:
		c.replyError(env.ID, -32601, "method not supported by this client: "+env.Method)
	}
}

// ResolvePermission answers a pending permission request. An empty optionID cancels it.
func (c *Client) ResolvePermission(id int64, optionID string) {
	c.permsMu.Lock()
	ch := c.perms[id]
	c.permsMu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- optionID:
	default:
	}
}

// ListAllSessions paginates through session/list using nextCursor.
func (c *Client) ListAllSessions(ctx context.Context, cwd string) ([]SessionSummary, error) {
	var all []SessionSummary
	seen := map[string]bool{}
	cursor := ""
	for page := 0; page < 20; page++ {
		params := map[string]any{}
		if cwd != "" {
			params["cwd"] = cwd
		}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var res ListSessionsResult
		if err := c.Call(ctx, "session/list", params, &res); err != nil {
			if len(all) > 0 {
				return all, nil
			}
			return nil, err
		}
		for _, s := range res.Sessions {
			if s.SessionID == "" || seen[s.SessionID] {
				continue
			}
			seen[s.SessionID] = true
			all = append(all, s)
		}
		if res.NextCursor == "" || res.NextCursor == cursor {
			break
		}
		cursor = res.NextCursor
	}
	return all, nil
}

// CloseSession sends a best-effort session/close RPC.
func (c *Client) CloseSession(ctx context.Context, sessionID string) {
	if c == nil || sessionID == "" {
		return
	}
	_ = c.Call(ctx, "session/close", map[string]any{"sessionId": sessionID}, nil)
}

// FetchUsage queries the live ACP server's built-in `/usage` slash command on
// a short-lived ephemeral session so it completes in ~100ms without cold-starting
// a separate `agy` process or touching the active conversation's transcript.
func (c *Client) FetchUsage(ctx context.Context, cwd string) (string, error) {
	if c == nil {
		return "", errors.New("acp: nil client")
	}
	var sess SessionResult
	if err := c.Call(ctx, "session/new", map[string]any{
		"cwd":        cwd,
		"mcpServers": []any{},
	}, &sess); err != nil {
		return "", err
	}
	if sess.SessionID == "" {
		return "", errors.New("acp: ephemeral session/new returned empty sessionId")
	}
	sid := sess.SessionID
	buf := &strings.Builder{}
	c.capMu.Lock()
	c.captures[sid] = buf
	c.capMu.Unlock()

	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		c.CloseSession(closeCtx, sid)
		cancel()
		c.capMu.Lock()
		delete(c.captures, sid)
		c.capMu.Unlock()
	}()

	var res PromptResult
	if err := c.Call(ctx, "session/prompt", map[string]any{
		"sessionId": sid,
		"prompt":    []map[string]any{{"type": "text", "text": "/usage"}},
	}, &res); err != nil {
		return "", err
	}

	c.capMu.Lock()
	out := buf.String()
	c.capMu.Unlock()
	return out, nil
}

func (c *Client) reply(id json.RawMessage, result any) {
	msg := map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id), "result": result}
	c.write(msg)
}

func (c *Client) replyError(id json.RawMessage, code int, message string) {
	msg := map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id), "error": map[string]any{"code": code, "message": message}}
	c.write(msg)
}

func (c *Client) write(msg any) {
	b, err := json.Marshal(msg)
	if err != nil {
		return
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.stdin == nil {
		return
	}
	_, _ = c.stdin.Write(append(b, '\n'))
}

// Call sends a request and waits for its response.
func (c *Client) Call(ctx context.Context, method string, params, out any) error {
	id := atomic.AddInt64(&c.next, 1)
	ch := make(chan *envelope, 1)
	c.mu.Lock()
	c.pending[id] = ch
	c.mu.Unlock()

	msg := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		msg["params"] = params
	}
	c.write(msg)

	select {
	case env := <-ch:
		if env.Error != nil {
			return fmt.Errorf("%s: %s", method, env.Error.Message)
		}
		if out != nil && len(env.Result) > 0 {
			return json.Unmarshal(env.Result, out)
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	}
}

// Notify sends a notification with no response.
func (c *Client) Notify(method string, params any) {
	msg := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		msg["params"] = params
	}
	c.write(msg)
}

// Close ends the agent process and cleans up any client-managed terminals.
func (c *Client) Close() {
	c.closed.Store(true)
	if c.terms != nil {
		c.terms.closeAll()
	}
	if c.stdin != nil {
		_ = c.stdin.Close()
	}
	if c.cmd != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
	if c.cmd != nil {
		_ = c.cmd.Wait()
	}
}
