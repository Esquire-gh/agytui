package ui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Esquire-gh/agytui/internal/acp"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestBtwForkStreamFollowUpsMinimizeAndCloseWhileMainBusy(t *testing.T) {
	origFork := btwForkFn
	origPrompt := btwPromptFn
	origCancel := btwCancelFn
	origClose := btwCloseFn
	t.Cleanup(func() {
		btwForkFn = origFork
		btwPromptFn = origPrompt
		btwCancelFn = origCancel
		btwCloseFn = origClose
	})

	var mu sync.Mutex
	var forks []string
	type promptCall struct{ sid, text string }
	var prompts []promptCall
	var cancelled []string
	var closed []string

	btwForkFn = func(ctx context.Context, c *acp.Client, parentID, cwd string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		forks = append(forks, parentID)
		return "btw-fork-" + string(rune('0'+len(forks))), nil
	}
	btwPromptFn = func(ctx context.Context, c *acp.Client, sessionID, text string) (acp.PromptResult, error) {
		mu.Lock()
		prompts = append(prompts, promptCall{sid: sessionID, text: text})
		mu.Unlock()
		return acp.PromptResult{StopReason: "end_turn"}, nil
	}
	btwCancelFn = func(c *acp.Client, sessionID string) {
		mu.Lock()
		cancelled = append(cancelled, sessionID)
		mu.Unlock()
	}
	btwCloseFn = func(c *acp.Client, sessionID string) {
		mu.Lock()
		closed = append(closed, sessionID)
		mu.Unlock()
	}

	m := newModelWithConfigs()
	m.width, m.height = 100, 34
	m.sessionID = "main-sess-1"
	m.busy = true // main agent is actively working!
	m.blocks = []*block{
		{kind: bkUser, text: "Refactor auth middleware"},
		{kind: bkText, text: "Working on middleware…", streaming: true},
	}
	initialMainBlocks := len(m.blocks)

	// 1. Run `/btw Where is retry logic?` WHILE main session is busy.
	cmd := m.submit("/btw Where is retry logic?")
	if cmd == nil {
		t.Fatal("expected /btw command to kick off async fork")
	}
	if !m.btw.open || !m.btw.forking {
		t.Fatalf("expected /btw modal open and forking, got open=%v forking=%v", m.btw.open, m.btw.forking)
	}
	if len(m.queue) != 0 {
		t.Fatalf("/btw must not queue onto main prompt queue, got %+v", m.queue)
	}
	if len(m.blocks) != initialMainBlocks {
		t.Fatalf("/btw must not pollute main transcript: blocks=%d want=%d", len(m.blocks), initialMainBlocks)
	}

	// Simulate fork completing -> automatically dispatches turn 1 prompt with <side_question> framing.
	sid, err := btwForkFn(context.Background(), nil, m.sessionID, m.cwd)
	if err != nil {
		t.Fatal(err)
	}
	// Reset counter so our manual invocation matches seq=0 and produces btw-fork-1.
	mu.Lock()
	forks = forks[:0]
	mu.Unlock()
	turn1Cmd := m.applyBtwForkDone(btwForkDoneMsg{seq: m.btw.seq, sessionID: sid, parentID: m.sessionID})
	if turn1Cmd == nil || m.btw.forking || !m.btw.busy || m.btw.sessionID != sid {
		t.Fatalf("expected fork ready and btw busy, got forking=%v busy=%v sid=%q", m.btw.forking, m.btw.busy, m.btw.sessionID)
	}
	// Execute turn 1 prompt cmd to verify <side_question> framing on turn 1.
	_ = turn1Cmd()
	if !m.btw.prompted {
		t.Fatal("expected prompted=true after turn 1")
	}

	// Stream tool call and answer chunks targeted at the /btw session ID.
	m.Update(Event{Update: &acp.Update{
		SessionID:     sid,
		SessionUpdate: "tool_call",
		ToolCallID:    "btw-tc-1",
		Name:          "read_file",
		Title:         "Read retry.go",
		Status:        "in_progress",
	}})
	m.Update(Event{Update: &acp.Update{
		SessionID:     sid,
		SessionUpdate: "tool_call_update",
		ToolCallID:    "btw-tc-1",
		Status:        "completed",
	}})
	m.Update(Event{Update: &acp.Update{
		SessionID:     sid,
		SessionUpdate: "agent_message_chunk",
		Content:       []byte(`{"type":"text","text":"Retry logic lives in **pkg/http/retry.go** (max 3 retries)."}`),
	}})
	// Verify zero leakage into main transcript!
	if len(m.blocks) != initialMainBlocks {
		t.Fatalf("/btw updates leaked into main transcript: blocks=%d want=%d", len(m.blocks), initialMainBlocks)
	}

	// While /btw is still busy, pressing Enter inside the modal queues a follow-up!
	m.btw.input.SetValue("What backoff multiplier does it use?")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(m.btw.queue) != 1 || m.btw.queue[0] != "What backoff multiplier does it use?" {
		t.Fatalf("expected queued /btw follow-up, got %+v", m.btw.queue)
	}

	// Finish turn 1 -> should auto-dispatch queued follow-up on the SAME forked session!
	nextCmd := m.applyBtwTurnDone(btwTurnDoneMsg{seq: m.btw.seq, started: time.Now(), res: acp.PromptResult{StopReason: "end_turn"}})
	if nextCmd == nil || !m.btw.busy || len(m.btw.queue) != 0 {
		t.Fatalf("expected queued follow-up to auto-dispatch, busy=%v queue=%+v", m.btw.busy, m.btw.queue)
	}
	if m.btw.turnCount() != 2 {
		t.Fatalf("expected 2 turns in /btw conversation, got %d", m.btw.turnCount())
	}

	// Stream follow-up answer and finish turn 2.
	m.Update(Event{Update: &acp.Update{
		SessionID:     sid,
		SessionUpdate: "agent_message_chunk",
		Content:       []byte(`{"type":"text","text":"It uses 2x exponential backoff starting at 250ms."}`),
	}})
	m.Update(btwTurnDoneMsg{seq: m.btw.seq, started: time.Now(), res: acp.PromptResult{StopReason: "end_turn"}})
	if m.btw.busy {
		t.Fatal("expected /btw idle after turn 2")
	}

	// Verify rendered docked drawer shows both questions, tool summary, and both answers.
	view := ansi.Strip(m.btwDrawerView())
	for _, want := range []string{
		"✦ /btw",
		"Side Question",
		"Where is retry logic?",
		"Called 1 tool (1 read_file)",
		"pkg/http/retry.go",
		"What backoff multiplier does it use?",
		"2x exponential backoff",
		"2 turns",
		"main agent working",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("/btw drawer missing %q:\n%s", want, view)
		}
	}
	// Verify full screen renders the live main transcript above the docked drawer
	// without showing a second duplicate main composer below it.
	full := ansi.Strip(m.View().Content)
	if !strings.Contains(full, "Working on middleware") {
		t.Fatalf("expected live main transcript to stay visible above docked /btw drawer:\n%s", full)
	}
	if strings.Contains(full, defaultPlaceholder) || strings.Contains(full, busyPlaceholder) {
		t.Fatalf("main composer should be replaced by docked /btw drawer while focused:\n%s", full)
	}

	// Verify turn 2 can be followed up AGAIN directly by typing + Enter (reusing same fork, no re-fork!).
	m.btw.input.SetValue("Is jitter enabled?")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.btw.forking || !m.btw.busy || m.btw.sessionID != sid {
		t.Fatalf("follow-up must reuse existing fork %q without re-forking, got forking=%v busy=%v sid=%q", sid, m.btw.forking, m.btw.busy, m.btw.sessionID)
	}

	// Esc while /btw is busy immediately takes you back to the main session while
	// /btw keeps running in the background on the pinned strip.
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.btw.open {
		t.Fatal("expected Esc while /btw is busy to return immediately to main session")
	}
	if !m.btw.busy {
		t.Fatal("expected /btw turn to keep running in background after Esc")
	}
	// Reopen /btw and verify Ctrl+C cancels ONLY the /btw turn (never main!).
	m.submit("/btw")
	if !m.btw.open {
		t.Fatal("expected /btw to reopen")
	}
	mainCancelCalled := false
	m.onCancel = func(string) { mainCancelCalled = true }
	m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if mainCancelCalled {
		t.Fatal("Ctrl+C in /btw must NEVER cancel the main session")
	}
	mu.Lock()
	cancelCount := len(cancelled)
	mu.Unlock()
	if cancelCount != 1 || cancelled[0] != sid {
		t.Fatalf("expected /btw cancel for %q, got %+v", sid, cancelled)
	}
	m.Update(btwTurnDoneMsg{seq: m.btw.seq, started: time.Now(), res: acp.PromptResult{StopReason: "cancelled"}})

	// Esc even with draft text in /btw returns immediately to main session (preserving draft).
	m.btw.input.SetValue("unsent draft")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.btw.open {
		t.Fatal("expected Esc with draft text to return immediately to main session")
	}
	if m.btw.input.Value() != "unsent draft" {
		t.Fatalf("expected draft text preserved across Esc, got %q", m.btw.input.Value())
	}
	comp := ansi.Strip(m.composerView())
	if !strings.Contains(comp, "/btw") || !strings.Contains(comp, "3 turns") {
		t.Fatalf("expected minimized /btw strip in composerView:\n%s", comp)
	}

	// Clicking the pinned /btw strip reopens the modal with full history intact!
	m.layout()
	row, ok := m.btwStripRow()
	if !ok {
		t.Fatal("expected btwStripRow to be visible when minimized")
	}
	m.Update(tea.MouseClickMsg{X: 10, Y: row, Button: tea.MouseLeft})
	if !m.btw.open || m.btw.turnCount() != 3 {
		t.Fatalf("clicking /btw strip should reopen modal with 3 turns, got open=%v turns=%d", m.btw.open, m.btw.turnCount())
	}

	// Ctrl+W closes and cleans up the /btw session.
	m.Update(tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl})
	if m.btw.open || m.btw.hasActivity() {
		t.Fatalf("expected ctrl+w to close /btw session completely, open=%v active=%v", m.btw.open, m.btw.hasActivity())
	}
	mu.Lock()
	gotClosed := append([]string(nil), closed...)
	mu.Unlock()
	if len(gotClosed) != 1 || gotClosed[0] != sid {
		t.Fatalf("expected session/close for %q, got %+v", sid, gotClosed)
	}
	if len(m.blocks) != initialMainBlocks {
		t.Fatalf("main transcript mutated across entire /btw lifecycle: got %d want %d", len(m.blocks), initialMainBlocks)
	}
}

func TestBtwModalFitsEveryWidth(t *testing.T) {
	for _, w := range []int{40, 60, 80, 100, 140} {
		for _, h := range []int{20, 32, 50} {
			m := streamingFixture()
			m.width, m.height = w, h
			m.btw = newBtwModal()
			m.btw.open = true
			m.btw.sessionID = "btw-12345678"
			m.btw.parentID = m.sessionID
			m.btw.blocks = []*block{
				{kind: bkUser, text: "Where is retry logic configured?"},
				{kind: bkTool, id: "t1", toolName: "read_file", title: "Read retry.go", status: "completed"},
				{kind: bkText, text: "Configured in `pkg/http/retry.go` with 3 retries and exponential backoff."},
				{kind: bkUser, text: "And what timeout does each attempt use?"},
				{kind: bkText, text: "Each attempt uses a 15s context timeout."},
			}
			m.layout()
			out := m.View().Content
			assertWidth(t, out, w)
			if lines := strings.Split(out, "\n"); len(lines) != h {
				t.Fatalf("size %dx%d: got %d lines, want %d", w, h, len(lines), h)
			}
		}
	}
}

func TestBtwEscapeRestoresMainInputFocusAndCursor(t *testing.T) {
	m := newModelWithConfigs()
	m.width, m.height = 100, 30
	m.layout()

	// 1. Opening /btw moves textarea focus from main to /btw and returns a blink cmd.
	openCmd := m.submit("/btw")
	if openCmd == nil {
		t.Fatal("expected /btw open to return cursor blink cmd")
	}
	if !m.btw.open || !m.btw.input.Focused() || m.input.Focused() {
		t.Fatalf("expected /btw focused and main blurred, open=%v btwFocus=%v mainFocus=%v",
			m.btw.open, m.btw.input.Focused(), m.input.Focused())
	}

	// Simulate window blur/refocus while /btw is open (previously left main blurred).
	m.Update(tea.BlurMsg{})
	if m.input.Focused() || m.btw.input.Focused() {
		t.Fatalf("expected both inputs blurred on tea.BlurMsg, main=%v btw=%v", m.input.Focused(), m.btw.input.Focused())
	}
	m.Update(tea.FocusMsg{})
	if !m.btw.input.Focused() || m.input.Focused() {
		t.Fatalf("expected only /btw focused on tea.FocusMsg while open, main=%v btw=%v", m.input.Focused(), m.btw.input.Focused())
	}

	// 2. Pressing Esc closes /btw, blurs /btw input, focuses main input,
	// returns a cursor blink cmd, renders the visible accent cursor (#82AAFF -> 7;38;2;130;170;255),
	// and accepts typed text immediately into the main composer.
	_, escCmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if escCmd == nil {
		t.Fatal("expected Esc from /btw to return main cursor blink cmd")
	}
	if m.btw.open || m.btw.input.Focused() || !m.input.Focused() {
		t.Fatalf("expected main focused and /btw blurred after Esc, open=%v btwFocus=%v mainFocus=%v",
			m.btw.open, m.btw.input.Focused(), m.input.Focused())
	}
	if view := m.input.View(); !strings.Contains(view, "7;38;2;130;170;255") {
		t.Fatalf("expected visible Night Owl accent virtual cursor on main input after Esc, got %q", view)
	}
	typeText(m, "back in main")
	if got := m.input.Value(); got != "back in main" {
		t.Fatalf("main input did not receive typing after Esc from /btw: got %q", got)
	}

	// 3. Ctrl+W and /hide inside /btw also restore main input focus and blink cmd.
	m.input.Reset()
	m.submit("/btw")
	_, hideCmd := m.Update(tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl})
	if hideCmd == nil || m.btw.open || m.btw.input.Focused() || !m.input.Focused() {
		t.Fatalf("expected Ctrl+W to restore main focus and blink cmd, open=%v btwFocus=%v mainFocus=%v cmd=%v",
			m.btw.open, m.btw.input.Focused(), m.input.Focused(), hideCmd != nil)
	}
	if view := m.input.View(); !strings.Contains(view, "7;38;2;130;170;255") {
		t.Fatalf("expected visible accent cursor on main input after Ctrl+W, got %q", view)
	}
}
