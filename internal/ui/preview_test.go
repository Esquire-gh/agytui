package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Esquire-gh/agytui/internal/acp"

	ansi "github.com/charmbracelet/x/ansi"
)

func fakeModel(t *testing.T) *model {
	t.Helper()
	m := newFakeModel()
	return m
}

func newFakeModel() *model {
	ev := make(chan Event, 16)
	sess := acp.SessionResult{
		SessionID: "a8bc1ccf-1234-5678-9abc-def012345678",
		Modes: &acp.Modes{
			CurrentModeID:  "default",
			AvailableModes: []acp.Mode{{ID: "default", Name: "Default"}},
		},
		ConfigOptions: []acp.ConfigOption{
			{ID: "model", Name: "Model", Category: "model", CurrentValue: "gemini-4-neon",
				Options: []acp.ConfigChoice{{Value: "gemini-4-neon", Name: "Gemini Neon"}}},
			{ID: "mode", Name: "Mode", Category: "mode", CurrentValue: "default",
				Options: []acp.ConfigChoice{{Value: "default", Name: "Default"}}},
			{ID: "thought_level", Name: "Thought level", Category: "thought_level", CurrentValue: "high",
				Options: []acp.ConfigChoice{{Value: "high", Name: "High"}}},
		},
	}
	m := New(nil, ev, sess, "/work/agytui")
	m.width, m.height = 100, 32
	m.layout()
	return m
}

// streamingFixture is a mid-turn screen: text, finished and running tools, a plan.
func streamingFixture() *model {
	m := newFakeModel()
	m.blocks = append(m.blocks, &block{kind: bkUser, text: "Read acp.go and tell me what the handshake does"})
	m.blocks = append(m.blocks, &block{kind: bkText, text: "The handshake is **three frames**:\n\n1. `initialize` swaps capabilities\n2. `session/new` opens a session\n3. `session/prompt` starts a turn\n\n```go\nclient.Call(ctx, \"initialize\", caps, &out)\n```\n"})
	m.blocks = append(m.blocks, &block{kind: bkTool, id: "1", title: "Read internal/acp/acp.go", toolKind: "read", status: "completed",
		started: time.Now().Add(-1200 * time.Millisecond), ended: time.Now(),
		detail: []detailLine{{kind: "code", text: "package acp"}, {kind: "code", text: "func Start(...)"}}})
	m.blocks = append(m.blocks, &block{kind: bkTool, id: "2", title: "Edit internal/acp/acp.go", toolKind: "edit", status: "in_progress",
		started: time.Now().Add(-300 * time.Millisecond),
		detail:  []detailLine{{kind: "hdr", text: "internal/acp/acp.go"}, {kind: "del", text: "- old line"}, {kind: "add", text: "+ new line"}}})
	m.blocks = append(m.blocks, &block{kind: bkPlan, entries: []*planEntry{
		{content: "Wire the client", status: "completed"},
		{content: "Render tool cards", status: "in_progress"},
		{content: "Sessions", status: "pending"},
	}})
	m.busy = true
	m.used, m.size = 12400, 200000
	return m
}

func TestPreviewStreamingTurn(t *testing.T) {
	m := streamingFixture()
	view := m.View().Content
	fmt.Println("-----")
	fmt.Println(view)
	fmt.Println("-----")
	assertWidth(t, view, m.width)
}

// TestFitsEveryWidth guards the layout at the sizes people actually use,
// including a narrow split pane.
func TestFitsEveryWidth(t *testing.T) {
	for _, w := range []int{28, 40, 60, 80, 100, 140} {
		for _, h := range []int{20, 32, 50} {
			m := streamingFixture()
			m.width, m.height = w, h
			m.layout()
			assertWidth(t, m.View().Content, w)
		}
	}
}

func assertWidth(t *testing.T, view string, w int) {
	t.Helper()
	for i, l := range strings.Split(view, "\n") {
		if got := ansi.StringWidth(l); got > w {
			t.Errorf("line %d is %d cells wide, want <= %d: %q", i, got, w, ansi.Strip(l))
		}
	}
}

func TestPreviewPermission(t *testing.T) {
	m := fakeModel(t)
	m.blocks = append(m.blocks, &block{kind: bkUser, text: "delete the temp folder"})
	m.blocks = append(m.blocks, &block{kind: bkText, text: "I can do that."})
	m.perms = []acp.PermissionRequest{{
		ID: 7, SessionID: m.sessionID, ToolCall: "Delete /tmp/scratch", Kind: "delete",
		Options: []acp.PermissionOption{
			{OptionID: "allow-once", Name: "Allow once", Kind: "allow_once"},
			{OptionID: "allow-always", Name: "Always allow", Kind: "allow_always"},
			{OptionID: "reject", Name: "Deny", Kind: "reject_once"},
		},
	}}
	fmt.Println(m.View().Content)
	assertWidth(t, m.View().Content, m.width)
}

func TestPreviewSplash(t *testing.T) {
	m := fakeModel(t)
	fmt.Println("---")
	fmt.Println(m.View().Content)
	assertWidth(t, m.View().Content, m.width)
}
