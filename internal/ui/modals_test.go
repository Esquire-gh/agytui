package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Esquire-gh/agytui/internal/acp"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const sampleAgyUsageJSON = `{
  "conversation_id": "",
  "status": "SUCCESS",
  "response": "Gemini Models\tWeekly Limit Remaining\t44%\t2026-12-31T12:18:55Z\n",
  "command": {
    "name": "usage",
    "data": {
      "description": "Within each group, models share a weekly limit and a 5-hour limit.",
      "groups": [
        {
          "name": "Gemini Models",
          "description": "Models within this group: Gemini Neon, Gemini Carbon, Gemini Helium",
          "buckets": [
            {
              "id": "gemini-weekly",
              "name": "Weekly Limit Remaining",
              "window": "weekly",
              "remaining_fraction": 0.4445,
              "reset_time": "2026-12-31T12:18:55Z"
            },
            {
              "id": "gemini-5h",
              "name": "Five Hour Limit Remaining",
              "window": "5h",
              "remaining_fraction": 0.9214,
              "reset_time": "2026-12-28T04:49:31Z"
            }
          ]
        },
        {
          "name": "Claude and GPT models",
          "description": "Models within this group: Claude Opus 5.5, Claude Sonnet 5.5",
          "buckets": [
            {
              "id": "3p-weekly",
              "name": "Weekly Limit Remaining",
              "window": "weekly",
              "remaining_fraction": 0.00999,
              "reset_time": "2026-12-29T09:09:44Z"
            },
            {
              "id": "3p-5h",
              "name": "Five Hour Limit Remaining",
              "window": "5h",
              "remaining_fraction": 1
            }
          ]
        }
      ]
    }
  }
}`

func TestParseAgyUsageOutputAndFallback(t *testing.T) {
	data, err := parseAgyUsageOutput([]byte(sampleAgyUsageJSON))
	if err != nil {
		t.Fatalf("parseAgyUsageOutput error: %v", err)
	}
	if len(data.Groups) != 2 {
		t.Fatalf("got %d groups, want 2", len(data.Groups))
	}
	if data.Groups[0].Name != "Gemini Models" || len(data.Groups[0].Buckets) != 2 {
		t.Fatalf("unexpected group 0: %+v", data.Groups[0])
	}
	if data.Groups[1].Buckets[0].RemainingFraction < 0.009 || data.Groups[1].Buckets[1].RemainingFraction != 1 {
		t.Fatalf("unexpected group 1 buckets: %+v", data.Groups[1].Buckets)
	}

	// Fallback to tab-separated `response` when structured command.data is missing.
	tabJSON := `{"status":"SUCCESS","response":"Gemini Models\tWeekly Limit Remaining\t44%\t2026-12-31T12:18:55Z\nGemini Models\tFive Hour Limit Remaining\t100%\t\n"}`
	fb, err := parseAgyUsageOutput([]byte(tabJSON))
	if err != nil {
		t.Fatalf("fallback parse error: %v", err)
	}
	if len(fb.Groups) != 1 || len(fb.Groups[0].Buckets) != 2 {
		t.Fatalf("unexpected fallback parse: %+v", fb)
	}
	if fb.Groups[0].Buckets[0].RemainingFraction != 0.44 || fb.Groups[0].Buckets[1].RemainingFraction != 1 {
		t.Fatalf("unexpected fallback fractions: %+v", fb.Groups[0].Buckets)
	}
}

func TestParseACPUsageMarkdownAndLocalResetTime(t *testing.T) {
	md := `### Session
- Context: 0 / 1048576 tokens (0%)
- Total tokens: 0

### Quota
- **Gemini Models**
  - Weekly Limit Remaining: 83% (resets 2026-12-31 07:18 EST)
  - Five Hour Limit Remaining: 85% (resets 2026-12-29 23:41 EST)
- **Claude and GPT models**
  - Weekly Limit Remaining: 100%
  - Five Hour Limit Remaining: 100%
`
	data, err := parseACPUsageMarkdown(md)
	if err != nil {
		t.Fatalf("parseACPUsageMarkdown error: %v", err)
	}
	if len(data.Groups) != 2 {
		t.Fatalf("got %d groups, want 2", len(data.Groups))
	}
	if data.Groups[0].Name != "Gemini Models" || len(data.Groups[0].Buckets) != 2 {
		t.Fatalf("unexpected group 0: %+v", data.Groups[0])
	}
	b0 := data.Groups[0].Buckets[0]
	if b0.Name != "Weekly Limit Remaining" || b0.RemainingFraction != 0.83 || b0.ResetTime != "2026-12-31 07:18 EST" {
		t.Fatalf("unexpected bucket 0: %+v", b0)
	}
	if data.Groups[1].Name != "Claude and GPT models" || data.Groups[1].Buckets[0].RemainingFraction != 1 {
		t.Fatalf("unexpected group 1: %+v", data.Groups[1])
	}

	est := time.FixedZone("EST", -5*3600)
	now := time.Date(2026, 12, 29, 22, 40, 0, 0, est)
	formatted := formatResetTime("2026-12-29 23:41 EST", now)
	if !strings.HasPrefix(formatted, "resets in 1h 1m") {
		t.Fatalf("unexpected formatted reset time %q", formatted)
	}
}

func TestUsageModalUsesFreshCacheWithoutRefetching(t *testing.T) {
	origNow := usageNow
	fixedNow := time.Date(2026, 12, 29, 22, 40, 0, 0, time.UTC)
	usageNow = func() time.Time { return fixedNow }
	t.Cleanup(func() { usageNow = origNow })

	data, err := parseAgyUsageOutput([]byte(sampleAgyUsageJSON))
	if err != nil {
		t.Fatal(err)
	}
	m := newModelWithConfigs()
	m.usageModal.data = data
	m.usageModal.fetchedAt = fixedNow.Add(-3 * time.Second)

	// Opening /usage within usageFreshTTL should render instantly without spawning a fetch.
	if cmd := m.openUsageModal(usageTabQuota); cmd != nil {
		t.Fatalf("expected nil cmd when quota cache is fresh, got non-nil cmd")
	}
	if m.usageModal.loading || m.usageModal.refreshing {
		t.Fatalf("expected no spinner when quota cache is fresh")
	}
}

func TestRenderProgressBarVisualStates(t *testing.T) {
	// 0% -> all empty track glyphs
	bar0 := ansi.Strip(renderProgressBar(0, 20, stPanelRed))
	if bar0 != strings.Repeat("░", 20) {
		t.Fatalf("0%% bar = %q, want 20 empty cells", bar0)
	}

	// 1% -> visible sliver (not completely empty)
	bar1 := ansi.Strip(renderProgressBar(0.01, 20, stPanelRed))
	if !strings.ContainsAny(bar1, "█▌") || !strings.Contains(bar1, "░") || ansi.StringWidth(bar1) != 20 {
		t.Fatalf("1%% bar = %q (width %d), expected visible sliver + empty track", bar1, ansi.StringWidth(bar1))
	}

	// 50% -> 10 full + 10 empty
	bar50 := ansi.Strip(renderProgressBar(0.5, 20, stPanelGreen))
	if bar50 != strings.Repeat("█", 10)+strings.Repeat("░", 10) {
		t.Fatalf("50%% bar = %q, want 10 full + 10 empty", bar50)
	}

	// 100% -> 20 full blocks
	bar100 := ansi.Strip(renderProgressBar(1.0, 20, stPanelGreen))
	if bar100 != strings.Repeat("█", 20) {
		t.Fatalf("100%% bar = %q, want 20 full blocks", bar100)
	}
}

func TestSlashCommandsDoNotPolluteTranscriptAndOpenModals(t *testing.T) {
	origFetch := fetchUsageFn
	origNow := usageNow
	fixedNow := time.Date(2026, 12, 28, 3, 42, 0, 0, time.UTC)
	usageNow = func() time.Time { return fixedNow }
	fetchUsageFn = func(ctx context.Context, agentCmd string) (*quotaData, error) {
		return parseAgyUsageOutput([]byte(sampleAgyUsageJSON))
	}
	t.Cleanup(func() {
		fetchUsageFn = origFetch
		usageNow = origNow
	})

	m := newModelWithConfigs()
	m.width, m.height = 100, 34
	m.tier = "Google AI Ultra"
	m.used, m.size = 120000, 1000000
	m.turnUsage = &acp.TurnUsage{InputTokens: 14200, OutputTokens: 1800, ThoughtTokens: 3100, CachedReadTokens: 11400}
	m.blocks = []*block{
		{kind: bkUser, text: "Hello"},
		{kind: bkText, text: "Hi there!"},
	}
	m.bgTasks = []bgTask{
		{id: "sub-1", kind: "subagent", label: "Code Reviewer", status: "running", started: fixedNow.Add(-30 * time.Second), steps: 7},
		{id: "task-2", kind: "shell", label: "go test ./...", status: "done", started: fixedNow.Add(-2 * time.Minute), ended: fixedNow.Add(-90 * time.Second)},
	}
	initialBlocks := len(m.blocks)

	// 1. /usage opens modal, fetches quota, renders real progress bars, and NEVER adds a chat block.
	if !isBuiltInSlash("/usage") {
		t.Fatal("expected /usage to be recognized as built-in slash command")
	}
	cmd := m.submit("/usage")
	if !m.usageModal.open || m.usageModal.tab != usageTabQuota {
		t.Fatalf("expected /usage to open usageModal on quota tab, got open=%v tab=%v", m.usageModal.open, m.usageModal.tab)
	}
	if m.busy {
		t.Fatal("/usage must not send a prompt or mark agent busy")
	}
	if len(m.blocks) != initialBlocks {
		t.Fatalf("/usage polluted transcript: blocks=%d want=%d", len(m.blocks), initialBlocks)
	}
	// Run the fetch command directly and deliver usageFetchMsg.
	if cmd == nil {
		t.Fatal("expected /usage to return fetch cmd")
	}
	m.Update(fetchUsageCmd("")())

	view := ansi.Strip(m.usageModalView())
	for _, want := range []string{
		"Usage & Quota",
		"Gemini Models",
		"Claude and GPT models",
		"Weekly Limit Remaining",
		"Five Hour Limit Remaining",
		"44% left",
		"92% left",
		"1% left",
		"100% left",
		"resets in 3d 8h",
		"█",
		"░",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("/usage modal missing %q:\n%s", want, view)
		}
	}

	// Tab switches to Context tab showing context window progress bar & token breakdown.
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if m.usageModal.tab != usageTabContext {
		t.Fatal("expected Tab to switch to Context tab")
	}
	ctxView := ansi.Strip(m.usageModalView())
	for _, want := range []string{"Session Context", "Context Window", "12% used", "120.0k", "1.0m", "14.2k", "1.8k", "█", "░"} {
		if !strings.Contains(ctxView, want) {
			t.Fatalf("Context tab missing %q:\n%s", want, ctxView)
		}
	}

	// Esc closes usage modal cleanly back to session view.
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.usageModal.open {
		t.Fatal("expected Esc to close usage modal")
	}
	if len(m.blocks) != initialBlocks {
		t.Fatalf("blocks mutated after /usage: got %d want %d", len(m.blocks), initialBlocks)
	}

	// 2. /context opens directly on Context tab with zero transcript pollution.
	m.submit("/context")
	if !m.usageModal.open || m.usageModal.tab != usageTabContext {
		t.Fatalf("expected /context to open Context tab, got open=%v tab=%v", m.usageModal.open, m.usageModal.tab)
	}
	if len(m.blocks) != initialBlocks {
		t.Fatalf("/context polluted transcript: blocks=%d want=%d", len(m.blocks), initialBlocks)
	}
	m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if m.usageModal.open {
		t.Fatal("expected q to close context modal")
	}

	// 3. /tasks opens tasks modal with live running + recent tasks and zero transcript pollution.
	m.submit("/tasks")
	if !m.tasksModal.open {
		t.Fatal("expected /tasks to open tasks modal")
	}
	if len(m.blocks) != initialBlocks {
		t.Fatalf("/tasks polluted transcript: blocks=%d want=%d", len(m.blocks), initialBlocks)
	}
	tView := ansi.Strip(m.tasksModalView())
	for _, want := range []string{"Background Tasks", "Running", "Code Reviewer", "7 steps", "Recent", "go test ./..."} {
		if !strings.Contains(tView, want) {
			t.Fatalf("/tasks modal missing %q:\n%s", want, tView)
		}
	}
	// Down arrow moves selection to recent task.
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.tasksModal.sel != 1 {
		t.Fatalf("expected Down in /tasks modal to select index 1, got %d", m.tasksModal.sel)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.tasksModal.open {
		t.Fatal("expected Esc to close tasks modal")
	}

	// Clicking the pinned background strip above the composer also opens /tasks modal.
	m.layout()
	bRow, ok := m.bgStripRow()
	if !ok {
		t.Fatal("expected background strip row to be visible")
	}
	m.Update(tea.MouseClickMsg{X: 10, Y: bRow, Button: tea.MouseLeft})
	if !m.tasksModal.open {
		t.Fatal("expected clicking background strip to open tasks modal")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})

	// 4. /help opens scrollable help modal with zero transcript pollution.
	m.submit("/help")
	if !m.helpModal.open {
		t.Fatal("expected /help to open help modal")
	}
	if len(m.blocks) != initialBlocks {
		t.Fatalf("/help polluted transcript: blocks=%d want=%d", len(m.blocks), initialBlocks)
	}
	hView := ansi.Strip(m.helpModalView())
	for _, want := range []string{"Help & Shortcuts", "/usage", "/context", "/tasks", "/config"} {
		if !strings.Contains(hView, want) {
			t.Fatalf("/help modal missing %q:\n%s", want, hView)
		}
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.helpModal.open {
		t.Fatal("expected Esc to close help modal")
	}

	// 5. /thinking and ctrl+t use toast instead of adding transcript blocks.
	m.submit("/thinking")
	if !m.showThinking || !strings.Contains(m.toast, "thinking traces") {
		t.Fatalf("expected /thinking to toggle and show toast, showThinking=%v toast=%q", m.showThinking, m.toast)
	}
	m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	if m.showThinking {
		t.Fatal("expected ctrl+t to toggle thinking back off")
	}
	if len(m.blocks) != initialBlocks {
		t.Fatalf("toggling thinking polluted transcript: blocks=%d want=%d", len(m.blocks), initialBlocks)
	}
}

func TestModalsFitEveryWidth(t *testing.T) {
	data, err := parseAgyUsageOutput([]byte(sampleAgyUsageJSON))
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []int{40, 60, 80, 100, 140} {
		for _, h := range []int{20, 32, 50} {
			m := streamingFixture()
			m.width, m.height = w, h
			m.tier = "Google AI Ultra"
			m.turnUsage = &acp.TurnUsage{InputTokens: 14200, OutputTokens: 1800, ThoughtTokens: 3100, CachedReadTokens: 11400}
			m.bgTasks = []bgTask{
				{id: "sub-1", kind: "subagent", label: "Round 1 Code Reviewer", status: "running", started: time.Now().Add(-30 * time.Second), steps: 14},
				{id: "task-2", kind: "shell", label: "bash scripts/gate.sh --wait", status: "done", started: time.Now().Add(-2 * time.Minute), ended: time.Now().Add(-1 * time.Minute)},
			}
			m.layout()

			// Usage tab
			m.usageModal = usageModal{open: true, tab: usageTabQuota, data: data, fetchedAt: time.Now()}
			assertWidth(t, m.View().Content, w)

			// Context tab
			m.usageModal.tab = usageTabContext
			assertWidth(t, m.View().Content, w)

			// Tasks modal
			m.usageModal.open = false
			m.tasksModal = tasksModal{open: true}
			assertWidth(t, m.View().Content, w)

			// Help modal
			m.tasksModal.open = false
			m.helpModal = helpModal{open: true}
			assertWidth(t, m.View().Content, w)
		}
	}
}

