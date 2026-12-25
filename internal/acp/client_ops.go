package acp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// ---------- fs/read_text_file & fs/write_text_file ----------

func (c *Client) handleReadTextFile(id json.RawMessage, raw json.RawMessage) {
	var p struct {
		Path  string `json:"path"`
		Line  *int   `json:"line,omitempty"`
		Limit *int   `json:"limit,omitempty"`
	}
	if err := json.Unmarshal(raw, &p); err != nil || strings.TrimSpace(p.Path) == "" {
		c.replyError(id, -32602, "invalid fs/read_text_file params")
		return
	}
	data, err := os.ReadFile(p.Path)
	if err != nil {
		c.replyError(id, -32000, err.Error())
		return
	}
	content := string(data)
	if p.Line != nil || p.Limit != nil {
		lines := strings.Split(content, "\n")
		start := 0
		if p.Line != nil && *p.Line > 1 {
			start = *p.Line - 1
		}
		if start > len(lines) {
			start = len(lines)
		}
		end := len(lines)
		if p.Limit != nil && *p.Limit >= 0 && start+*p.Limit < end {
			end = start + *p.Limit
		}
		content = strings.Join(lines[start:end], "\n")
	}
	c.reply(id, map[string]any{"content": content})
}

func (c *Client) handleWriteTextFile(id json.RawMessage, raw json.RawMessage) {
	var p struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(raw, &p); err != nil || strings.TrimSpace(p.Path) == "" {
		c.replyError(id, -32602, "invalid fs/write_text_file params")
		return
	}
	if dir := filepath.Dir(p.Path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			c.replyError(id, -32000, err.Error())
			return
		}
	}
	if err := os.WriteFile(p.Path, []byte(p.Content), 0o644); err != nil {
		c.replyError(id, -32000, err.Error())
		return
	}
	c.reply(id, map[string]any{})
}

// ---------- terminal/* client manager ----------

type termExitStatus struct {
	ExitCode *int    `json:"exitCode,omitempty"`
	Signal   *string `json:"signal,omitempty"`
}

// TerminalInfo describes a running client-managed ACP terminal command.
type TerminalInfo struct {
	ID      string
	Command string
	Started time.Time
}

type managedTerm struct {
	id      string
	command string
	started time.Time
	cmd     *exec.Cmd

	mu        sync.Mutex
	buf       bytes.Buffer
	byteLimit int
	truncated bool
	exit      *termExitStatus
	done      chan struct{}
}

func (t *managedTerm) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf.Write(p)
	if t.byteLimit > 0 && t.buf.Len() > t.byteLimit {
		drop := t.buf.Len() - t.byteLimit
		_ = t.buf.Next(drop)
		t.truncated = true
	}
	return len(p), nil
}

func (t *managedTerm) snapshot() (output string, truncated bool, exit *termExitStatus) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.buf.String(), t.truncated, t.exit
}

func (t *managedTerm) kill() {
	if t.cmd != nil && t.cmd.Process != nil {
		_ = t.cmd.Process.Kill()
	}
}

type termManager struct {
	next  atomic.Int64
	mu    sync.Mutex
	terms map[string]*managedTerm
}

func newTermManager() *termManager {
	return &termManager{terms: make(map[string]*managedTerm)}
}

func (tm *termManager) get(id string) *managedTerm {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	return tm.terms[id]
}

// ActiveTerminals returns currently running client-managed terminal commands.
func (c *Client) ActiveTerminals() []TerminalInfo {
	if c == nil || c.terms == nil {
		return nil
	}
	c.terms.mu.Lock()
	defer c.terms.mu.Unlock()
	var out []TerminalInfo
	for _, t := range c.terms.terms {
		t.mu.Lock()
		running := t.exit == nil
		t.mu.Unlock()
		if running {
			out = append(out, TerminalInfo{
				ID:      t.id,
				Command: t.command,
				Started: t.started,
			})
		}
	}
	return out
}

func (tm *termManager) closeAll() {
	tm.mu.Lock()
	list := make([]*managedTerm, 0, len(tm.terms))
	for _, t := range tm.terms {
		list = append(list, t)
	}
	tm.terms = make(map[string]*managedTerm)
	tm.mu.Unlock()
	for _, t := range list {
		t.kill()
	}
}

func (c *Client) handleTermCreate(id json.RawMessage, raw json.RawMessage) {
	var p struct {
		Command         string   `json:"command"`
		Args            []string `json:"args,omitempty"`
		Cwd             string   `json:"cwd,omitempty"`
		OutputByteLimit int      `json:"outputByteLimit,omitempty"`
		Env             []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"env,omitempty"`
	}
	if err := json.Unmarshal(raw, &p); err != nil || strings.TrimSpace(p.Command) == "" {
		c.replyError(id, -32602, "invalid terminal/create params")
		return
	}
	limit := p.OutputByteLimit
	if limit <= 0 {
		limit = 256 * 1024
	}
	cmd := exec.Command(p.Command, p.Args...)
	if p.Cwd != "" {
		cmd.Dir = p.Cwd
	}
	if len(p.Env) > 0 {
		env := os.Environ()
		for _, kv := range p.Env {
			env = append(env, kv.Name+"="+kv.Value)
		}
		cmd.Env = env
	}

	tid := fmt.Sprintf("term_%d", c.terms.next.Add(1))
	cmdLabel := p.Command
	if len(p.Args) > 0 {
		cmdLabel += " " + strings.Join(p.Args, " ")
	}
	mt := &managedTerm{
		id:        tid,
		command:   cmdLabel,
		started:   time.Now(),
		cmd:       cmd,
		byteLimit: limit,
		done:      make(chan struct{}),
	}
	cmd.Stdout = mt
	cmd.Stderr = mt
	if err := cmd.Start(); err != nil {
		c.replyError(id, -32000, err.Error())
		return
	}

	c.terms.mu.Lock()
	c.terms.terms[tid] = mt
	c.terms.mu.Unlock()

	go func() {
		err := cmd.Wait()
		status := &termExitStatus{}
		if err == nil {
			code := 0
			status.ExitCode = &code
		} else {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
					sig := ws.Signal().String()
					status.Signal = &sig
				} else {
					code := ee.ExitCode()
					status.ExitCode = &code
				}
			} else {
				code := 1
				status.ExitCode = &code
			}
		}
		mt.mu.Lock()
		mt.exit = status
		mt.mu.Unlock()
		close(mt.done)
	}()

	c.reply(id, map[string]any{"terminalId": tid})
}

func (c *Client) handleTermOutput(id json.RawMessage, raw json.RawMessage) {
	var p struct {
		TerminalID string `json:"terminalId"`
	}
	if err := json.Unmarshal(raw, &p); err != nil || p.TerminalID == "" {
		c.replyError(id, -32602, "invalid terminal/output params")
		return
	}
	mt := c.terms.get(p.TerminalID)
	if mt == nil {
		c.replyError(id, -32000, "unknown terminalId: "+p.TerminalID)
		return
	}
	out, trunc, exit := mt.snapshot()
	res := map[string]any{
		"output":    out,
		"truncated": trunc,
	}
	if exit != nil {
		res["exitStatus"] = exit
	}
	c.reply(id, res)
}

func (c *Client) handleTermWait(id json.RawMessage, raw json.RawMessage) {
	var p struct {
		TerminalID string `json:"terminalId"`
	}
	if err := json.Unmarshal(raw, &p); err != nil || p.TerminalID == "" {
		c.replyError(id, -32602, "invalid terminal/wait_for_exit params")
		return
	}
	mt := c.terms.get(p.TerminalID)
	if mt == nil {
		c.replyError(id, -32000, "unknown terminalId: "+p.TerminalID)
		return
	}
	<-mt.done
	_, _, exit := mt.snapshot()
	res := map[string]any{}
	if exit != nil {
		if exit.ExitCode != nil {
			res["exitCode"] = *exit.ExitCode
		}
		if exit.Signal != nil {
			res["signal"] = *exit.Signal
		}
	}
	c.reply(id, res)
}

func (c *Client) handleTermKill(id json.RawMessage, raw json.RawMessage) {
	var p struct {
		TerminalID string `json:"terminalId"`
	}
	if err := json.Unmarshal(raw, &p); err != nil || p.TerminalID == "" {
		c.replyError(id, -32602, "invalid terminal/kill params")
		return
	}
	mt := c.terms.get(p.TerminalID)
	if mt == nil {
		c.replyError(id, -32000, "unknown terminalId: "+p.TerminalID)
		return
	}
	mt.kill()
	c.reply(id, map[string]any{})
}

func (c *Client) handleTermRelease(id json.RawMessage, raw json.RawMessage) {
	var p struct {
		TerminalID string `json:"terminalId"`
	}
	if err := json.Unmarshal(raw, &p); err != nil || p.TerminalID == "" {
		c.replyError(id, -32602, "invalid terminal/release params")
		return
	}
	c.terms.mu.Lock()
	mt := c.terms.terms[p.TerminalID]
	delete(c.terms.terms, p.TerminalID)
	c.terms.mu.Unlock()
	if mt != nil {
		mt.kill()
	}
	c.reply(id, map[string]any{})
}
