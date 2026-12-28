package ui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Esquire-gh/agytui/internal/acp"
)

func TestInlineActivityIndicatorDirectlyUnderLatestItemAndNotInHeader(t *testing.T) {
	m := newFakeModel()
	m.width, m.height = 100, 30
	m.title = "Refactor parser"
	m.branch = "feat/parser"
	m.used, m.size = 12000, 1000000
	m.busy = true
	m.turnStart = time.Now().Add(-3 * time.Second)

	// 1. Header must NOT show top-right "working" or "ready" indicator.
	hdr := ansi.Strip(m.headerView())
	if strings.Contains(hdr, "working") || strings.Contains(hdr, "ready") {
		t.Fatalf("header must not display working/ready status, got:\n%s", hdr)
	}
	if !strings.Contains(hdr, "feat/parser") {
		t.Fatalf("header missing git branch badge, got:\n%s", hdr)
	}

	// 2. Right after user sends a prompt (no response yet): activity sits below user message.
	m.blocks = []*block{
		{kind: bkUser, text: "Explain the parser"},
	}
	plain := ansi.Strip(m.bodyLines())
	userIdx := strings.Index(plain, "Explain the parser")
	workIdx := strings.Index(plain, "Thinking")
	if userIdx < 0 || workIdx < 0 || workIdx <= userIdx {
		t.Fatalf("expected inline 'Thinking' directly after user prompt, got:\n%s", plain)
	}

	// 3. While streaming a thought: activity sits directly below the thought block.
	m.blocks = append(m.blocks, &block{
		kind:      bkThought,
		text:      "Inspecting AST nodes in parser.go",
		streaming: true,
		started:   time.Now().Add(-1 * time.Second),
	})
	plain = ansi.Strip(m.bodyLines())
	thoughtIdx := strings.Index(plain, "Inspecting AST nodes")
	thinkIdx := strings.LastIndex(plain, "Thinking")
	if thoughtIdx < 0 || thinkIdx < 0 || thinkIdx <= thoughtIdx {
		t.Fatalf("expected inline 'Thinking' directly below thought block, got:\n%s", plain)
	}

	// 4. While running a tool: activity shows tool verb below the tool step.
	m.blocks[len(m.blocks)-1].streaming = false
	m.blocks = append(m.blocks, &block{
		kind:     bkTool,
		id:       "t1",
		title:    "go test ./...",
		toolKind: "execute",
		status:   "in_progress",
		started:  time.Now(),
	})
	plain = ansi.Strip(m.bodyLines())
	if !strings.Contains(plain, "Running") || !strings.Contains(plain, "go test ./...") {
		t.Fatalf("expected inline 'Running' indicator for active tool, got:\n%s", plain)
	}

	// 5. Mid-response assistant text: activity sits directly below the partial text as 'Responding'.
	m.blocks[len(m.blocks)-1].status = "completed"
	m.blocks = append(m.blocks, &block{
		kind:      bkText,
		text:      "The parser uses a Pratt loop for expressions.",
		streaming: true,
	})
	plain = ansi.Strip(m.bodyLines())
	respIdx := strings.Index(plain, "Pratt loop")
	writeIdx := strings.Index(plain, "Responding")
	if respIdx < 0 || writeIdx < 0 || writeIdx <= respIdx {
		t.Fatalf("expected inline 'Responding' directly below mid-response text, got:\n%s", plain)
	}

	// 6. After turn finishes, inline activity disappears and turn receipt renders.
	m.blocks[len(m.blocks)-1].streaming = false
	m.busy = false
	m.blocks = append(m.blocks, &block{
		kind:      bkTurn,
		text:      "Gemini 3 Pro",
		started:   time.Now().Add(-4 * time.Second),
		ended:     time.Now(),
		toolCount: 2,
		usage:     &acp.TurnUsage{InputTokens: 1500, OutputTokens: 320, ThoughtTokens: 110},
	})
	plain = ansi.Strip(m.bodyLines())
	if strings.Contains(plain, "Responding") || strings.Contains(plain, "esc to stop") {
		t.Fatalf("inline activity should disappear when idle, got:\n%s", plain)
	}
	if !strings.Contains(plain, "2 steps") || !strings.Contains(plain, "↑1.5k ↓320") || !strings.Contains(plain, "✻110") {
		t.Fatalf("expected turn receipt with step count and token usage, got:\n%s", plain)
	}
}

func TestThinkingToggleExpandsThoughts(t *testing.T) {
	m := newFakeModel()
	m.width, m.height = 100, 30
	m.blocks = []*block{
		{kind: bkUser, text: "Check build"},
		{
			kind:    bkThought,
			text:    "First I will check go.mod.\nThen I will inspect main.go for flags.",
			started: time.Now().Add(-2 * time.Second),
			ended:   time.Now(),
		},
		{kind: bkText, text: "Build looks fine."},
	}
	collapsed := ansi.Strip(m.bodyLines())
	if strings.Contains(collapsed, "Then I will inspect main.go") {
		t.Fatalf("thought body should start collapsed, got:\n%s", collapsed)
	}

	// Toggle thinking visibility with ctrl+t
	m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	expanded := ansi.Strip(m.bodyLines())
	if !strings.Contains(expanded, "Then I will inspect main.go") {
		t.Fatalf("expected ctrl+t to expand thinking trace, got:\n%s", expanded)
	}
}

func TestPinnedPlanStripAndAutoHide(t *testing.T) {
	m := newFakeModel()
	m.width, m.height = 100, 30

	// Incomplete plan -> pinned strip appears above composer
	m.applyUpdate(acp.Update{
		SessionUpdate: "plan",
		Entries: []acp.PlanEntry{
			{Content: "Read files", Status: "completed"},
			{Content: "Write tests", Status: "in_progress"},
			{Content: "Run suite", Status: "pending"},
		},
	})
	comp := ansi.Strip(m.composerView())
	if !strings.Contains(comp, "Plan 1/3") || !strings.Contains(comp, "Write tests") {
		t.Fatalf("expected pinned plan strip above composer, got:\n%s", comp)
	}

	// Complete all entries -> pinned strip disappears
	m.applyUpdate(acp.Update{
		SessionUpdate: "plan",
		Entries: []acp.PlanEntry{
			{Content: "Read files", Status: "completed"},
			{Content: "Write tests", Status: "completed"},
			{Content: "Run suite", Status: "completed"},
		},
	})
	comp = ansi.Strip(m.composerView())
	if strings.Contains(comp, "Plan 3/3") {
		t.Fatalf("completed plan should not stay pinned above composer, got:\n%s", comp)
	}
}

func TestPromptQueueWhileBusyAndUpArrowPop(t *testing.T) {
	m := newFakeModel()
	m.width, m.height = 100, 30
	m.busy = true
	m.turnStart = time.Now()

	// Typing and pressing Enter while busy enqueues instead of dropping.
	m.input.SetValue("follow up task")
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})

	if len(m.queue) != 1 || m.queue[0].text != "follow up task" {
		t.Fatalf("expected queued prompt, got %+v", m.queue)
	}
	if m.input.Value() != "" {
		t.Fatalf("composer should be cleared after queueing, got %q", m.input.Value())
	}

	comp := ansi.Strip(m.composerView())
	if !strings.Contains(comp, "Queued (1)") || !strings.Contains(comp, "follow up task") {
		t.Fatalf("expected queue strip above composer, got:\n%s", comp)
	}

	// Pressing Up on an empty composer pops the queued prompt back for editing.
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyUp})
	if len(m.queue) != 0 {
		t.Fatalf("expected queue to be popped, still has %+v", m.queue)
	}
	if m.input.Value() != "follow up task" {
		t.Fatalf("expected popped prompt in composer, got %q", m.input.Value())
	}
}

func TestFileMentionPickerInsertsPath(t *testing.T) {
	m := newFakeModel()
	m.width, m.height = 100, 30
	m.files = []string{
		"main.go",
		"internal/acp/acp.go",
		"internal/ui/model.go",
		"internal/ui/extras.go",
	}

	m.input.SetValue("check @ext")
	m.updateMentions()
	if len(m.mentions) == 0 || m.mentions[0] != "internal/ui/extras.go" {
		t.Fatalf("expected mention match for internal/ui/extras.go, got %+v", m.mentions)
	}

	comp := ansi.Strip(m.composerView())
	if !strings.Contains(comp, "@internal/ui/extras.go") {
		t.Fatalf("expected mention popup in composerView, got:\n%s", comp)
	}

	// Pressing Enter inserts the selected file mention
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := m.input.Value(); got != "check @internal/ui/extras.go " {
		t.Fatalf("expected inserted mention, got %q", got)
	}
	if len(m.mentions) != 0 {
		t.Fatalf("mentions popup should close after selection")
	}
}

func TestLocalShellCommandRunsWithoutAgent(t *testing.T) {
	m := newFakeModel()
	m.width, m.height = 100, 30

	cmd := m.submit("!printf 'local-shell-ok'")
	if cmd == nil {
		t.Fatal("expected shell command tea.Cmd")
	}
	// Run the returned cmd and feed its message back into Update
	msg := cmd()
	m.Update(msg)

	if m.busy {
		t.Fatal("local !cmd should not put agent into busy state")
	}
	plain := ansi.Strip(m.bodyLines())
	if !strings.Contains(plain, "local-shell-ok") {
		t.Fatalf("expected local shell output in transcript, got:\n%s", plain)
	}
}

func TestPermissionModalShowsInputSummaryLocationsAndDiff(t *testing.T) {
	m := newFakeModel()
	m.width, m.height = 100, 30
	oldS := "x := 1\n"
	newS := "x := 2\n"
	m.perms = []acp.PermissionRequest{
		{
			ID:       7,
			ToolCall: "edit_file",
			Kind:     "edit",
			RawInput: json.RawMessage(`{"path":"/work/app.go"}`),
			Locations: []acp.ToolLocation{
				{Path: "/work/app.go", Line: 42},
			},
			Content: []acp.ToolContent{
				{Type: "diff", Path: "/work/app.go", OldText: &oldS, NewText: &newS},
			},
			Options: []acp.PermissionOption{
				{OptionID: "allow_once", Name: "Allow once", Kind: "allow_once"},
				{OptionID: "reject_once", Name: "Deny", Kind: "reject_once"},
			},
		},
	}

	modal := ansi.Strip(m.permView())
	for _, want := range []string{"edit_file", "app.go:42", "- x := 1", "+ x := 2", "Allow once"} {
		if !strings.Contains(modal, want) {
			t.Fatalf("permission modal missing %q:\n%s", want, modal)
		}
	}
}

func isQuitCmd(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		if _, ok := msg.(tea.QuitMsg); ok {
			return true
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, c := range batch {
				if isQuitCmd(c) {
					return true
				}
			}
		}
		return false
	case <-time.After(30 * time.Millisecond):
		return false
	}
}

func TestCtrlCInterruptsAgentAndRequiresDoublePressToExit(t *testing.T) {
	now := time.Date(2026, 12, 26, 13, 0, 0, 0, time.UTC)
	m := newFakeModel()
	m.width, m.height = 100, 30
	m.nowFn = func() time.Time { return now }
	cancelledSID := ""
	m.onCancel = func(sid string) { cancelledSID = sid }
	m.busy = true
	m.turnStart = now

	// 1. First ctrl+c while busy interrupts the agent instead of quitting.
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if isQuitCmd(cmd) {
		t.Fatal("first ctrl+c while busy must not quit agytui")
	}
	if !m.cancelling {
		t.Fatal("expected first ctrl+c while busy to set cancelling=true")
	}
	if cancelledSID != m.sessionID {
		t.Fatalf("expected session/cancel for %q, got %q", m.sessionID, cancelledSID)
	}
	if !strings.Contains(m.toast, "press ctrl+c again to exit") {
		t.Fatalf("expected double-press exit hint toast, got %q", m.toast)
	}

	// 2. Typing another key resets the double-press arming window.
	m.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
	_, cmd = m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if isQuitCmd(cmd) {
		t.Fatal("ctrl+c after another keypress must not quit")
	}

	// 3. Waiting past ctrlCQuitWindow also resets arming.
	now = now.Add(ctrlCQuitWindow + 100*time.Millisecond)
	m.busy = false
	m.cancelling = false
	_, cmd = m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if isQuitCmd(cmd) {
		t.Fatal("first ctrl+c while idle (after window expired) must not quit")
	}
	if !strings.Contains(m.toast, "press ctrl+c again to exit") {
		t.Fatalf("expected exit hint toast while idle, got %q", m.toast)
	}

	// 4. Second ctrl+c within the window exits agytui.
	now = now.Add(500 * time.Millisecond)
	_, cmd = m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if !isQuitCmd(cmd) {
		t.Fatal("second ctrl+c within window should quit agytui")
	}
}

func TestCtrlCInModalsClosesFirstThenExitsOnSecondPress(t *testing.T) {
	now := time.Date(2026, 12, 26, 13, 0, 0, 0, time.UTC)
	m := newFakeModel()
	m.width, m.height = 100, 30
	m.nowFn = func() time.Time { return now }
	m.cfgModal.open = true

	_, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if m.cfgModal.open {
		t.Fatal("first ctrl+c should close config modal")
	}
	if isQuitCmd(cmd) {
		t.Fatal("first ctrl+c in modal must not immediately quit")
	}

	now = now.Add(300 * time.Millisecond)
	_, cmd = m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if !isQuitCmd(cmd) {
		t.Fatal("second ctrl+c within window after closing modal should quit")
	}
}

func TestForceSendQueuedPromptInterruptsAndDispatchesOnCancel(t *testing.T) {
	m := newFakeModel()
	m.width, m.height = 100, 30
	m.busy = true
	m.turnStart = time.Now()
	cancelCount := 0
	m.onCancel = func(string) { cancelCount++ }

	// Queue two follow-up prompts while busy.
	m.input.SetValue("first urgent fix")
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.input.SetValue("second follow-up")
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(m.queue) != 2 {
		t.Fatalf("expected 2 queued prompts, got %d", len(m.queue))
	}

	comp := ansi.Strip(m.composerView())
	if !strings.Contains(comp, "^↵ send now") {
		t.Fatalf("expected force-send hint in queue strip:\n%s", comp)
	}

	// Press ctrl+enter to force-send the front queued prompt.
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModCtrl})
	if !m.forceSendQueued || !m.cancelling {
		t.Fatalf("expected forceSendQueued=true and cancelling=true, got force=%v cancelling=%v", m.forceSendQueued, m.cancelling)
	}
	if cancelCount != 1 {
		t.Fatalf("expected 1 session/cancel call, got %d", cancelCount)
	}
	comp = ansi.Strip(m.composerView())
	if !strings.Contains(comp, "Sending next (2)") || !strings.Contains(comp, "interrupting") {
		t.Fatalf("expected queue strip to show force-send state:\n%s", comp)
	}

	// When the interrupted turn completes with stopReason=cancelled, the front
	// queued prompt must dispatch immediately while the second remains queued.
	m.Update(turnDoneMsg{
		started: m.turnStart,
		res:     acp.PromptResult{StopReason: "cancelled"},
	})
	if !m.busy {
		t.Fatal("expected model to immediately enter busy state for force-sent prompt")
	}
	if m.forceSendQueued {
		t.Fatal("expected forceSendQueued to reset after dispatching")
	}
	if len(m.queue) != 1 || m.queue[0].text != "second follow-up" {
		t.Fatalf("expected second prompt to remain queued, got %+v", m.queue)
	}
	lastUser := ""
	for i := len(m.blocks) - 1; i >= 0; i-- {
		if m.blocks[i].kind == bkUser {
			lastUser = m.blocks[i].text
			break
		}
	}
	if lastUser != "first urgent fix" {
		t.Fatalf("expected force-sent user block %q, got %q", "first urgent fix", lastUser)
	}
}

func TestForceSendFromComposerWhileBusyAndViaSlashAndClick(t *testing.T) {
	// 1. ctrl+enter with empty queue and typed composer while busy enqueues & force-sends.
	m := newFakeModel()
	m.width, m.height = 100, 30
	m.busy = true
	m.turnStart = time.Now()
	m.input.SetValue("steer right now")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModCtrl})
	if len(m.queue) != 1 || m.queue[0].text != "steer right now" || !m.forceSendQueued || !m.cancelling {
		t.Fatalf("expected composer text to be force-sent, queue=%+v force=%v cancelling=%v", m.queue, m.forceSendQueued, m.cancelling)
	}

	// Pressing esc cancels force-send intent so cancelled turn leaves prompt in queue.
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.forceSendQueued {
		t.Fatal("expected esc to cancel forceSendQueued")
	}
	m.Update(turnDoneMsg{started: m.turnStart, res: acp.PromptResult{StopReason: "cancelled"}})
	if m.busy {
		t.Fatal("should stay idle after cancelled turn without force-send")
	}
	if len(m.queue) != 1 {
		t.Fatalf("expected prompt to stay in queue after plain cancel, got %+v", m.queue)
	}

	// 2. ctrl+enter while idle immediately sends the leftover queued prompt.
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModCtrl})
	if !m.busy || len(m.queue) != 0 {
		t.Fatalf("expected idle ctrl+s to dispatch queued prompt immediately, busy=%v queue=%+v", m.busy, m.queue)
	}

	// 3. /send <arg> while busy puts <arg> at front of queue and interrupts.
	m.queue = []queuedPrompt{{text: "later"}}
	m.cancelling = false
	m.submit("/send urgent override")
	if !m.forceSendQueued || !m.cancelling {
		t.Fatalf("expected /send to trigger force-send, force=%v cancelling=%v", m.forceSendQueued, m.cancelling)
	}
	if len(m.queue) != 2 || m.queue[0].text != "urgent override" {
		t.Fatalf("expected /send arg at front of queue, got %+v", m.queue)
	}

	// 4. Clicking the queue strip triggers force-send.
	m.forceSendQueued = false
	m.cancelling = false
	m.layout()
	qRow, ok := m.queueStripRow()
	if !ok {
		t.Fatal("expected queue strip row to be visible")
	}
	m.Update(tea.MouseClickMsg{X: 20, Y: qRow, Button: tea.MouseLeft})
	if !m.forceSendQueued || !m.cancelling {
		t.Fatalf("expected click on queue strip to trigger force-send, force=%v cancelling=%v", m.forceSendQueued, m.cancelling)
	}
}
