// Command agytui is a fast terminal client for Antigravity's `agy acp` server.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Esquire-gh/agytui/internal/acp"
	"github.com/Esquire-gh/agytui/internal/ui"

	tea "charm.land/bubbletea/v2"
)

// replayGate holds the history an agent replays during session/load, so a
// session opened at startup arrives as one transcript instead of streaming
// into the event loop before the program exists.
type replayGate struct {
	mu      sync.Mutex
	on      bool
	updates []acp.Update
}

func (g *replayGate) capture(u acp.Update) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.on {
		return false
	}
	g.updates = append(g.updates, u)
	return true
}

func (g *replayGate) start() {
	g.mu.Lock()
	g.on = true
	g.updates = nil
	g.mu.Unlock()
}

func (g *replayGate) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.updates)
}

// wait stops capturing once the agent has been quiet for settle, and returns
// everything it replayed.
func (g *replayGate) wait(limit, settle time.Duration) []acp.Update {
	deadline := time.Now().Add(limit)
	last := -1
	stable := time.Now()
	for time.Now().Before(deadline) {
		n := g.count()
		if n != last {
			last = n
			stable = time.Now()
		} else if time.Since(stable) >= settle {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.on = false
	return g.updates
}

func main() {
	var agent string
	var cwd string
	var resume string
	var conversation string
	var cont bool
	flag.StringVar(&agent, "agent", "agy acp", "agent command to spawn")
	flag.StringVar(&cwd, "cwd", "", "working directory for the session (default: current directory)")
	flag.StringVar(&resume, "resume", "", "open an existing session by id")
	flag.StringVar(&conversation, "conversation", "", "alias for -resume (matches agy --conversation)")
	flag.BoolVar(&cont, "continue", false, "open the most recent session for this folder")
	flag.Parse()
	if resume == "" && conversation != "" {
		resume = conversation
	}

	if cwd == "" {
		wd, err := os.Getwd()
		if err != nil {
			fail("cannot read working directory: %v", err)
		}
		cwd = wd
	}

	// Capture and remove OSC7577_TOKEN before spawning any child process
	// (such as `agy acp` or local shell commands) per OSC 7577 security guidance.
	resumeToken := os.Getenv("OSC7577_TOKEN")
	if resumeToken != "" {
		_ = os.Unsetenv("OSC7577_TOKEN")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	gate := &replayGate{}
	events := make(chan ui.Event, 512)
	client, err := acp.Start(ctx, strings.Fields(agent), acp.Handlers{
		Update: func(u acp.Update) {
			if gate.capture(u) {
				return
			}
			events <- ui.Event{Update: &u}
		},
		Permission: func(p acp.PermissionRequest) {
			events <- ui.Event{Perm: &p}
		},
		Log: func(line string) {
			if os.Getenv("AGYTUI_DEBUG") != "" {
				fmt.Fprintln(os.Stderr, "agent:", line)
			}
		},
		Exit: func(err error) {
			select {
			case events <- ui.Event{Exit: err}:
			default:
			}
		},
	})
	if err != nil {
		fail("%v", err)
	}
	defer client.Close()

	var initRes acp.InitializeResult
	if err := client.Call(ctx, "initialize", map[string]any{
		"protocolVersion": 1,
		"clientCapabilities": map[string]any{
			"fs":       map[string]any{"readTextFile": true, "writeTextFile": true},
			"terminal": true,
		},
		"clientInfo": map[string]any{"name": "agytui", "version": "0.2.0"},
	}, &initRes); err != nil {
		fail("initialize failed: %v", err)
	}

	if resume == "" && cont {
		resume = mostRecentSession(ctx, client, cwd)
	}

	var (
		sess   acp.SessionResult
		opts   = []ui.Option{ui.WithInit(initRes), ui.WithResumeToken(resumeToken, agent)}
		replay []acp.Update
	)
	if resume != "" {
		gate.start()
		err := client.Call(ctx, "session/load", map[string]any{
			"sessionId": resume, "cwd": cwd, "mcpServers": []any{},
		}, &sess)
		if err != nil {
			fmt.Fprintf(os.Stderr, "agytui: could not open %s: %v\n", resume, err)
			fmt.Fprintln(os.Stderr, "agytui: starting a new session instead")
			gate.wait(time.Second, 100*time.Millisecond)
			resume = ""
		} else {
			if sess.SessionID == "" {
				sess.SessionID = resume
			}
			replay = gate.wait(20*time.Second, 250*time.Millisecond)
			replay = append(replay, drain(events)...)
		}
	}

	if resume == "" {
		if err := client.Call(ctx, "session/new", map[string]any{
			"cwd": cwd, "mcpServers": []any{},
		}, &sess); err != nil {
			fail("session/new failed: %v", err)
		}
	} else {
		opts = append(opts, ui.Resumed(sess, replay))
	}

	model := ui.New(client, events, sess, cwd, opts...)
	p := tea.NewProgram(model, tea.WithContext(ctx))
	if _, err := p.Run(); err != nil {
		fail("%v", err)
	}

	// Best-effort clean session close if the agent advertises session/close.
	if sid := model.SessionID(); sid != "" {
		if initRes.AgentCapabilities.SupportsClose() {
			closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			client.CloseSession(closeCtx, sid)
			cancel()
		}
		if model.HasTurns() {
			fmt.Fprintf(os.Stderr, "agytui: resume this session with: agytui --resume %s\n", sid)
		}
	}
}

// mostRecentSession finds the newest session recorded for this folder.
func mostRecentSession(ctx context.Context, c *acp.Client, cwd string) string {
	list, err := c.ListAllSessions(ctx, cwd)
	if err != nil {
		fmt.Fprintf(os.Stderr, "agytui: could not list sessions: %v\n", err)
		return ""
	}
	var best acp.SessionSummary
	for _, s := range list {
		if s.Cwd != cwd {
			continue
		}
		if best.SessionID == "" || s.UpdatedAt.After(best.UpdatedAt) {
			best = s
		}
	}
	return best.SessionID
}

// drain empties the event channel without blocking. Updates caught here are
// history that arrived after the settle window, not new work.
func drain(ch chan ui.Event) []acp.Update {
	var out []acp.Update
	for {
		select {
		case e := <-ch:
			if e.Update != nil {
				out = append(out, *e.Update)
			}
		default:
			return out
		}
	}
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "agytui: "+format+"\n", args...)
	os.Exit(1)
}
