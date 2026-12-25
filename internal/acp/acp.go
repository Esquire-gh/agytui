// Package acp is a small Agent Client Protocol v1 client over stdio.
// It spawns an agent (agy acp), speaks newline-delimited JSON-RPC, and
// surfaces session updates and permission requests to the caller.
package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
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

// Content is a text content block on a message chunk.
type Content struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

// ToolContent is one entry of a tool call's content array.
type ToolContent struct {
	Type    string   `json:"type"`
	Content *Content `json:"content,omitempty"`
	Path    string   `json:"path,omitempty"`
	OldText *string  `json:"oldText,omitempty"`
	NewText *string  `json:"newText,omitempty"`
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

// Command is an agent-advertised slash command.
type Command struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// Update is a session/update payload. Only the fields each variant uses are set.
type Update struct {
	SessionUpdate string          `json:"sessionUpdate"`
	Content       json.RawMessage `json:"content,omitempty"`
	ToolCallID    string          `json:"toolCallId,omitempty"`
	Title         string          `json:"title,omitempty"`
	Kind          string          `json:"kind,omitempty"`
	Status        string          `json:"status,omitempty"`
	Entries       []PlanEntry     `json:"entries,omitempty"`
	Used          int             `json:"used,omitempty"`
	Size          int             `json:"size,omitempty"`
	Cost          *Cost           `json:"cost,omitempty"`
	Commands      []Command       `json:"availableCommands,omitempty"`
	ModeID        string          `json:"currentModeId,omitempty"`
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

type ConfigChoice struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type ConfigOption struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Category     string         `json:"category"`
	CurrentValue string         `json:"currentValue"`
	Options      []ConfigChoice `json:"options"`
}

// SessionResult is what session/new, session/load, session/resume and
// session/fork all return.
type SessionResult struct {
	SessionID     string         `json:"sessionId"`
	Modes         *Modes         `json:"modes,omitempty"`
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
	ID        int64
	SessionID string
	ToolCall  string
	Kind      string
	Options   []PermissionOption
}

// Handlers receive asynchronous agent activity.
type Handlers struct {
	Update     func(Update)
	Permission func(PermissionRequest)
	Log        func(string)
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

	h Handlers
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
		cmd:     cmd,
		stdin:   stdin,
		pending: make(map[int64]chan *envelope),
		perms:   make(map[int64]chan string),
		h:       h,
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
			c.fail(fmt.Errorf("acp: agent stream closed: %w", err))
			return
		}
	}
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
			Update Update `json:"update"`
		}
		if json.Unmarshal(env.Params, &p) != nil {
			return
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
				Title  string `json:"title"`
				Kind   string `json:"kind"`
				Status string `json:"status"`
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
				ID:        id,
				SessionID: p.SessionID,
				ToolCall:  p.ToolCall.Title,
				Kind:      p.ToolCall.Kind,
				Options:   p.Options,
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

// Close ends the agent process.
func (c *Client) Close() {
	_ = c.stdin.Close()
	if c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
	_ = c.cmd.Wait()
}
