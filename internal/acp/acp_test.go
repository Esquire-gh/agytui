package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// pipeHarness wires a Client to in-memory io.Pipes so tests can act as the ACP agent.
type pipeHarness struct {
	client   *Client
	agentIn  *bufio.Reader // reads JSON-RPC messages written by Client
	agentOut *io.PipeWriter
	closeIn  *io.PipeReader
}

func newHarness(h Handlers) *pipeHarness {
	c2aR, c2aW := io.Pipe() // client writes -> agent reads
	a2cR, a2cW := io.Pipe() // agent writes -> client reads
	c := newStreamClient(a2cR, c2aW, h)
	return &pipeHarness{
		client:   c,
		agentIn:  bufio.NewReader(c2aR),
		agentOut: a2cW,
		closeIn:  c2aR,
	}
}

func (p *pipeHarness) send(t *testing.T, msg any) {
	t.Helper()
	b, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if _, err := p.agentOut.Write(append(b, '\n')); err != nil {
		t.Fatalf("write to client: %v", err)
	}
}

func (p *pipeHarness) recv(t *testing.T) envelope {
	t.Helper()
	line, err := p.agentIn.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read from client: %v", err)
	}
	var env envelope
	if err := json.Unmarshal(line, &env); err != nil {
		t.Fatalf("unmarshal envelope %q: %v", string(line), err)
	}
	return env
}

func (p *pipeHarness) cleanup() {
	p.client.Close()
	_ = p.agentOut.Close()
	_ = p.closeIn.Close()
}

func TestClientOpsReadWriteTextFile(t *testing.T) {
	h := newHarness(Handlers{})
	defer h.cleanup()

	dir := t.TempDir()
	target := filepath.Join(dir, "sub", "note.txt")

	// 1. Write file (creating parent directories)
	h.send(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "fs/write_text_file",
		"params": map[string]any{
			"path":    target,
			"content": "line1\nline2\nline3\nline4\n",
		},
	})
	resp := h.recv(t)
	if resp.Error != nil {
		t.Fatalf("write_text_file failed: %+v", resp.Error)
	}
	raw, err := os.ReadFile(target)
	if err != nil || string(raw) != "line1\nline2\nline3\nline4\n" {
		t.Fatalf("unexpected written file: err=%v content=%q", err, string(raw))
	}

	// 2. Read slice with 1-based line=2, limit=2
	h.send(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "fs/read_text_file",
		"params": map[string]any{
			"path":  target,
			"line":  2,
			"limit": 2,
		},
	})
	resp = h.recv(t)
	if resp.Error != nil {
		t.Fatalf("read_text_file failed: %+v", resp.Error)
	}
	var readOut struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(resp.Result, &readOut); err != nil {
		t.Fatalf("decode read result: %v", err)
	}
	if readOut.Content != "line2\nline3" {
		t.Fatalf("expected sliced content %q, got %q", "line2\nline3", readOut.Content)
	}

	// 3. Missing file returns JSON-RPC error
	h.send(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "fs/read_text_file",
		"params":  map[string]any{"path": filepath.Join(dir, "nope.txt")},
	})
	resp = h.recv(t)
	if resp.Error == nil {
		t.Fatalf("expected error for missing file, got result %s", string(resp.Result))
	}
}

func TestClientOpsTerminalLifecycle(t *testing.T) {
	h := newHarness(Handlers{})
	defer h.cleanup()

	// Create a short command that prints text and exits with code 3
	h.send(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      10,
		"method":  "terminal/create",
		"params": map[string]any{
			"command":         "/bin/sh",
			"args":            []string{"-c", "printf 'hello-acp-term'; exit 3"},
			"outputByteLimit": 1024,
		},
	})
	resp := h.recv(t)
	if resp.Error != nil {
		t.Fatalf("terminal/create error: %+v", resp.Error)
	}
	var created struct {
		TerminalID string `json:"terminalId"`
	}
	if err := json.Unmarshal(resp.Result, &created); err != nil || created.TerminalID == "" {
		t.Fatalf("unexpected create result: %s", string(resp.Result))
	}

	// Wait for exit
	h.send(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      11,
		"method":  "terminal/wait_for_exit",
		"params":  map[string]any{"terminalId": created.TerminalID},
	})
	resp = h.recv(t)
	if resp.Error != nil {
		t.Fatalf("terminal/wait_for_exit error: %+v", resp.Error)
	}
	var waited struct {
		ExitCode *int `json:"exitCode"`
	}
	if err := json.Unmarshal(resp.Result, &waited); err != nil || waited.ExitCode == nil || *waited.ExitCode != 3 {
		t.Fatalf("expected exitCode 3, got %s", string(resp.Result))
	}

	// Fetch output
	h.send(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      12,
		"method":  "terminal/output",
		"params":  map[string]any{"terminalId": created.TerminalID},
	})
	resp = h.recv(t)
	if resp.Error != nil {
		t.Fatalf("terminal/output error: %+v", resp.Error)
	}
	var out struct {
		Output    string `json:"output"`
		Truncated bool   `json:"truncated"`
	}
	if err := json.Unmarshal(resp.Result, &out); err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if !strings.Contains(out.Output, "hello-acp-term") || out.Truncated {
		t.Fatalf("unexpected terminal output: %+v", out)
	}

	// Release terminal and verify subsequent output fails
	h.send(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      13,
		"method":  "terminal/release",
		"params":  map[string]any{"terminalId": created.TerminalID},
	})
	resp = h.recv(t)
	if resp.Error != nil {
		t.Fatalf("terminal/release error: %+v", resp.Error)
	}
	h.send(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      14,
		"method":  "terminal/output",
		"params":  map[string]any{"terminalId": created.TerminalID},
	})
	resp = h.recv(t)
	if resp.Error == nil {
		t.Fatalf("expected error after release, got result %s", string(resp.Result))
	}
}

func TestPermissionRequestAndResolve(t *testing.T) {
	permCh := make(chan PermissionRequest, 1)
	h := newHarness(Handlers{
		Permission: func(req PermissionRequest) {
			permCh <- req
		},
	})
	defer h.cleanup()

	oldText := "old line\n"
	newText := "new line\n"
	h.send(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      42,
		"method":  "session/request_permission",
		"params": map[string]any{
			"sessionId": "s1",
			"toolCall": map[string]any{
				"toolCallId": "tc1",
				"title":      "run_command",
				"kind":       "execute",
				"rawInput":   map[string]any{"command": "go test ./..."},
				"locations":  []map[string]any{{"path": "/tmp/a.go", "line": 12}},
				"content": []map[string]any{
					{"type": "diff", "path": "/tmp/a.go", "oldText": oldText, "newText": newText},
				},
			},
			"options": []map[string]any{
				{"optionId": "allow_once", "name": "Allow once", "kind": "allow_once"},
				{"optionId": "reject_once", "name": "Deny", "kind": "reject_once"},
			},
		},
	})

	var req PermissionRequest
	select {
	case req = <-permCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Permission callback")
	}

	if req.ID != 42 || req.ToolCall != "run_command" || req.Kind != "execute" {
		t.Fatalf("unexpected permission request: %+v", req)
	}
	if got := req.InputSummary(); got != "go test ./..." {
		t.Fatalf("expected InputSummary %q, got %q", "go test ./...", got)
	}
	if len(req.Locations) != 1 || req.Locations[0].Path != "/tmp/a.go" || req.Locations[0].Line != 12 {
		t.Fatalf("unexpected locations: %+v", req.Locations)
	}
	if len(req.Content) != 1 || req.Content[0].Type != "diff" {
		t.Fatalf("expected diff content, got %+v", req.Content)
	}

	h.client.ResolvePermission(req.ID, "allow_once")
	resp := h.recv(t)
	if resp.Error != nil {
		t.Fatalf("unexpected error reply: %+v", resp.Error)
	}
	if !strings.Contains(string(resp.Result), `"optionId":"allow_once"`) {
		t.Fatalf("expected selected allow_once outcome, got %s", string(resp.Result))
	}
}

func TestListAllSessionsPaginationAndExitCallback(t *testing.T) {
	exitCh := make(chan error, 1)
	h := newHarness(Handlers{
		Exit: func(err error) {
			exitCh <- err
		},
	})
	defer h.cleanup()

	// Respond to two paginated session/list calls from a mock agent goroutine.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		req1 := h.recv(t)
		h.send(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      json.RawMessage(req1.ID),
			"result": map[string]any{
				"sessions": []map[string]any{
					{"sessionId": "s1", "cwd": "/work", "title": "First"},
				},
				"nextCursor": "page2",
			},
		})
		req2 := h.recv(t)
		h.send(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      json.RawMessage(req2.ID),
			"result": map[string]any{
				"sessions": []map[string]any{
					{"sessionId": "s1", "cwd": "/work", "title": "Duplicate"},
					{"sessionId": "s2", "cwd": "/work", "title": "Second"},
				},
			},
		})
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	sessions, err := h.client.ListAllSessions(ctx, "/work")
	wg.Wait()
	if err != nil {
		t.Fatalf("ListAllSessions failed: %v", err)
	}
	if len(sessions) != 2 || sessions[0].SessionID != "s1" || sessions[1].SessionID != "s2" {
		t.Fatalf("expected 2 deduplicated sessions [s1, s2], got %+v", sessions)
	}

	// Simulate unexpected agent crash (EOF on agentOut while client is still open)
	_ = h.agentOut.Close()
	select {
	case err := <-exitCh:
		if err == nil {
			t.Fatal("expected non-nil error in Exit callback")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Exit callback")
	}
}

func TestUpdateHelpersAndTurnUsage(t *testing.T) {
	raw := `{
		"sessionUpdate": "usage_update",
		"used": 12000,
		"size": 1000000,
		"_meta": {
			"antigravity": {
				"turnUsage": {
					"inputTokens": 900,
					"outputTokens": 250,
					"thoughtTokens": 120,
					"cachedReadTokens": 400
				}
			}
		}
	}`
	var u Update
	if err := json.Unmarshal([]byte(raw), &u); err != nil {
		t.Fatalf("unmarshal usage_update: %v", err)
	}
	tu := u.Meta.Antigravity.TurnUsage
	if tu == nil || tu.Empty() {
		t.Fatalf("expected non-empty turnUsage, got %+v", tu)
	}
	if tu.InputTokens != 900 || tu.OutputTokens != 250 || tu.ThoughtTokens != 120 || tu.CachedReadTokens != 400 {
		t.Fatalf("unexpected turnUsage values: %+v", tu)
	}

	toolRaw := `{
		"sessionUpdate": "tool_call",
		"toolCallId": "t1",
		"title": "Read file",
		"kind": "read",
		"status": "completed",
		"rawInput": {"path": "/repo/main.go", "start_line": 1},
		"rawOutput": {"output": "package main\n"}
	}`
	var tu2 Update
	if err := json.Unmarshal([]byte(toolRaw), &tu2); err != nil {
		t.Fatalf("unmarshal tool_call: %v", err)
	}
	inMap := tu2.InputMap()
	if inMap["path"] != "/repo/main.go" {
		t.Fatalf("expected path in InputMap, got %+v", inMap)
	}
	if got := tu2.OutputText(); got != "package main\n" {
		t.Fatalf("expected OutputText %q, got %q", "package main\n", got)
	}
}

func TestFetchUsageEphemeralSessionIsolation(t *testing.T) {
	var leaked []Update
	var leakMu sync.Mutex
	h := newHarness(Handlers{
		Update: func(u Update) {
			leakMu.Lock()
			leaked = append(leaked, u)
			leakMu.Unlock()
		},
	})
	defer h.cleanup()

	closed := make(chan string, 1)
	go func() {
		// 1. session/new
		req1 := h.recv(t)
		h.send(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      json.RawMessage(req1.ID),
			"result":  map[string]any{"sessionId": "util-sess-1"},
		})
		// 2. session/prompt "/usage"
		req2 := h.recv(t)
		h.send(t, map[string]any{
			"jsonrpc": "2.0",
			"method":  "session/update",
			"params": map[string]any{
				"sessionId": "util-sess-1",
				"update":    map[string]any{"sessionUpdate": "usage_update", "used": 0, "size": 1048576},
			},
		})
		h.send(t, map[string]any{
			"jsonrpc": "2.0",
			"method":  "session/update",
			"params": map[string]any{
				"sessionId": "util-sess-1",
				"update": map[string]any{
					"sessionUpdate": "agent_message_chunk",
					"content":       map[string]any{"type": "text", "text": "### Quota\n- **Gemini Models**\n  - Weekly Limit Remaining: 83%\n"},
				},
			},
		})
		h.send(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      json.RawMessage(req2.ID),
			"result":  map[string]any{"stopReason": "end_turn"},
		})
		// 3. session/close
		req3 := h.recv(t)
		if req3.Method == "session/close" {
			var p struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal(req3.Params, &p)
			closed <- p.SessionID
			h.send(t, map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req3.ID),
				"result":  map[string]any{},
			})
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	got, err := h.client.FetchUsage(ctx, "/repo")
	if err != nil {
		t.Fatalf("FetchUsage failed: %v", err)
	}
	if !strings.Contains(got, "Weekly Limit Remaining: 83%") {
		t.Fatalf("unexpected FetchUsage output: %q", got)
	}
	select {
	case sid := <-closed:
		if sid != "util-sess-1" {
			t.Fatalf("expected session/close for util-sess-1, got %q", sid)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ephemeral session/close")
	}
	leakMu.Lock()
	defer leakMu.Unlock()
	if len(leaked) != 0 {
		t.Fatalf("ephemeral /usage updates leaked to main handler: %+v", leaked)
	}
}

func TestConcurrentSessionPromptHandoff(t *testing.T) {
	updates := make(chan Update, 8)
	h := newHarness(Handlers{
		Update: func(u Update) {
			updates <- u
		},
	})
	defer h.cleanup()

	// Mock agent: accepts prompt #1, then while #1 is open receives prompt #2
	// (no session/cancel!), resolves #1 with end_turn, streams reply for #2,
	// and resolves #2 with end_turn.
	agentErr := make(chan string, 1)
	go func() {
		req1 := h.recv(t)
		if req1.Method != "session/prompt" {
			agentErr <- "expected first session/prompt, got " + req1.Method
			return
		}
		req2 := h.recv(t)
		if req2.Method != "session/prompt" {
			agentErr <- "expected second session/prompt without session/cancel, got " + req2.Method
			return
		}
		// Handoff: resolve #1 immediately with end_turn.
		h.send(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      json.RawMessage(req1.ID),
			"result":  map[string]any{"stopReason": "end_turn"},
		})
		// Stream response for #2 and resolve #2.
		h.send(t, map[string]any{
			"jsonrpc": "2.0",
			"method":  "session/update",
			"params": map[string]any{
				"sessionId": "s1",
				"update": map[string]any{
					"sessionUpdate": "agent_message_chunk",
					"content":       map[string]any{"type": "text", "text": "subagents still running"},
				},
			},
		})
		h.send(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      json.RawMessage(req2.ID),
			"result":  map[string]any{"stopReason": "end_turn"},
		})
		agentErr <- ""
	}()

	type callOut struct {
		res PromptResult
		err error
	}
	done1 := make(chan callOut, 1)
	done2 := make(chan callOut, 1)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	go func() {
		var res PromptResult
		err := h.client.Call(ctx, "session/prompt", map[string]any{
			"sessionId": "s1",
			"prompt":    []map[string]any{{"type": "text", "text": "start subagents"}},
		}, &res)
		done1 <- callOut{res: res, err: err}
	}()
	// Small stagger so prompt #1 is written first.
	time.Sleep(20 * time.Millisecond)
	go func() {
		var res PromptResult
		err := h.client.Call(ctx, "session/prompt", map[string]any{
			"sessionId": "s1",
			"prompt":    []map[string]any{{"type": "text", "text": "status?"}},
		}, &res)
		done2 <- callOut{res: res, err: err}
	}()

	r1 := <-done1
	r2 := <-done2
	if msg := <-agentErr; msg != "" {
		t.Fatal(msg)
	}
	if r1.err != nil || r1.res.StopReason != "end_turn" {
		t.Fatalf("unexpected prompt #1 result: %+v", r1)
	}
	if r2.err != nil || r2.res.StopReason != "end_turn" {
		t.Fatalf("unexpected prompt #2 result: %+v", r2)
	}
	select {
	case u := <-updates:
		if u.Text() != "subagents still running" {
			t.Fatalf("unexpected streamed text: %q", u.Text())
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for streamed update")
	}
}
