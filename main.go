// Command agytui is a fast terminal client for Antigravity's `agy acp` server.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"agytui/internal/acp"
	"agytui/internal/ui"

	tea "charm.land/bubbletea/v2"
)

func main() {
	var agent string
	var cwd string
	flag.StringVar(&agent, "agent", "agy acp", "agent command to spawn")
	flag.StringVar(&cwd, "cwd", "", "working directory for the session (default: current directory)")
	flag.Parse()

	if cwd == "" {
		wd, err := os.Getwd()
		if err != nil {
			fail("cannot read working directory: %v", err)
		}
		cwd = wd
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	events := make(chan ui.Event, 512)
	client, err := acp.Start(ctx, strings.Fields(agent), acp.Handlers{
		Update: func(u acp.Update) {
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
	})
	if err != nil {
		fail("%v", err)
	}
	defer client.Close()

	var init struct {
		ProtocolVersion   int            `json:"protocolVersion"`
		AgentCapabilities map[string]any `json:"agentCapabilities"`
	}
	if err := client.Call(ctx, "initialize", map[string]any{
		"protocolVersion": 1,
		"clientCapabilities": map[string]any{
			"fs":       map[string]any{"readTextFile": false, "writeTextFile": false},
			"terminal": false,
		},
		"clientInfo": map[string]any{"name": "agytui", "version": "0.1.0"},
	}, &init); err != nil {
		fail("initialize failed: %v", err)
	}

	var sess acp.NewSessionResult
	if err := client.Call(ctx, "session/new", map[string]any{
		"cwd": cwd, "mcpServers": []any{},
	}, &sess); err != nil {
		fail("session/new failed: %v", err)
	}

	model := ui.New(client, events, sess, cwd)
	p := tea.NewProgram(model, tea.WithContext(ctx))
	if _, err := p.Run(); err != nil {
		fail("%v", err)
	}
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "agytui: "+format+"\n", args...)
	os.Exit(1)
}
