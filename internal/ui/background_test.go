package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func TestParseTranscriptBackgroundSubagentsAndShells(t *testing.T) {
	dir := t.TempDir()
	parentID := "parent-sess-1234"
	sub1ID := "11111111-1111-1111-1111-111111111111"
	sub2ID := "22222222-2222-2222-2222-222222222222"

	// Create sub1 log with 4 steps and NO completion message (still running).
	sub1LogDir := filepath.Join(dir, sub1ID, ".system_generated", "logs")
	if err := os.MkdirAll(sub1LogDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sub1Log := filepath.Join(sub1LogDir, "transcript.jsonl")
	if err := os.WriteFile(sub1Log, []byte("{\"step_index\":1}\n{\"step_index\":2}\n{\"step_index\":3}\n{\"step_index\":4}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Build parent transcript mirroring real Antigravity transcript.jsonl entries:
	// - sub1: running
	// - sub2: completed via SYSTEM_MESSAGE sender=sub2ID
	// - task-111: completed via SYSTEM_MESSAGE finished
	// - task-118: still running even after a "Background command is still running after 600s" heartbeat
	// - task-132: cancelled explicitly
	parentLog := filepath.Join(dir, "transcript.jsonl")
	lines := []string{
		`{"step_index":1,"type":"GENERIC","status":"DONE","created_at":"2026-12-25T23:40:15Z","content":"Created the following subagent:\n{\n  \"conversationId\": \"` + sub1ID + `\",\n  \"logAbsoluteUri\": \"file://` + sub1Log + `\"\n}"}`,
		`{"step_index":2,"type":"GENERIC","status":"DONE","created_at":"2026-12-25T23:40:17Z","content":"Created the following subagent:\n{\n  \"conversationId\": \"` + sub2ID + `\"\n}"}`,
		`{"step_index":3,"type":"SYSTEM_MESSAGE","status":"DONE","created_at":"2026-12-25T23:42:52Z","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-25T23:42:52Z sender=` + sub2ID + ` priority=MESSAGE_PRIORITY_HIGH content=Done"}`,
		`{"step_index":4,"type":"GENERIC","status":"RUNNING","created_at":"2026-12-25T23:43:00Z","content":"Tool is running as a background task with task id: parent-sess-1234/task-111\nTask Description: cd /repo && go test ./..."}`,
		`{"step_index":5,"type":"SYSTEM_MESSAGE","status":"DONE","created_at":"2026-12-25T23:43:30Z","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-25T23:43:30Z sender=parent-sess-1234/task-111 priority=MESSAGE_PRIORITY_HIGH content=Task id \"parent-sess-1234/task-111\" finished"}`,
		`{"step_index":6,"type":"GENERIC","status":"RUNNING","created_at":"2026-12-25T23:44:00Z","content":"Tool is running as a background task with task id: parent-sess-1234/task-118\nTask Description: cd /repo && bash scripts/gate.sh --wait"}`,
		`{"step_index":7,"type":"SYSTEM_MESSAGE","status":"DONE","created_at":"2026-12-25T23:45:00Z","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-25T23:45:00Z sender=parent-sess-1234/task-118 priority=MESSAGE_PRIORITY_HIGH content=Background command is still running after 600s: bash scripts/gate.sh --wait"}`,
		`{"step_index":8,"type":"GENERIC","status":"RUNNING","created_at":"2026-12-25T23:45:10Z","content":"Tool is running as a background task with task id: parent-sess-1234/task-132\nTask Description: sleep 999"}`,
		`{"step_index":9,"type":"GENERIC","status":"DONE","created_at":"2026-12-25T23:45:20Z","content":"Task \"parent-sess-1234/task-132\" cancelled."}`,
	}
	if err := os.WriteFile(parentLog, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	tasks := parseTranscriptBackground(parentLog, parentID, []string{"Round 1 Code Reviewer", "Round 1 Test Reviewer"})
	byID := map[string]bgTask{}
	for _, tk := range tasks {
		byID[tk.id] = tk
	}

	if got := byID[sub1ID]; got.status != "running" || got.label != "Round 1 Code Reviewer" || got.steps != 4 {
		t.Fatalf("unexpected sub1 state: %+v", got)
	}
	if got := byID[sub2ID]; got.status != "done" || got.label != "Round 1 Test Reviewer" {
		t.Fatalf("unexpected sub2 state: %+v", got)
	}
	if got := byID["parent-sess-1234/task-111"]; got.status != "done" || got.label != "go test ./..." {
		t.Fatalf("unexpected task-111 state: %+v", got)
	}
	if got := byID["parent-sess-1234/task-118"]; got.status != "running" || got.label != "bash scripts/gate.sh --wait" {
		t.Fatalf("heartbeat should NOT mark task-118 finished: %+v", got)
	}
	if got := byID["parent-sess-1234/task-132"]; got.status != "cancelled" {
		t.Fatalf("expected task-132 cancelled: %+v", got)
	}
}

func TestBackgroundStripInlineActivityAndTasksCommand(t *testing.T) {
	m := newFakeModel()
	m.width, m.height = 110, 30
	m.busy = false // parent yielded while waiting on background work!
	m.blocks = []*block{
		{kind: bkUser, text: "Run review and gate"},
		{kind: bkText, text: "Waiting for the Round 1 code review and gate to finish."},
	}
	m.bgTasks = []bgTask{
		{id: "sub1", kind: "subagent", label: "Round 1 Code Reviewer", status: "running", started: time.Now().Add(-45 * time.Second), steps: 14},
		{id: "task-213", kind: "shell", label: "bash scripts/gate.sh --wait", status: "running", started: time.Now().Add(-12 * time.Second)},
	}

	// 1. Composer shows pinned live background strip
	comp := ansi.Strip(m.composerView())
	for _, want := range []string{"1 subagent · 1 shell", "Round 1 Code Reviewer", "14 steps", "bash scripts/gate.sh", "/tasks"} {
		if !strings.Contains(comp, want) {
			t.Fatalf("composerView missing background indicator %q:\n%s", want, comp)
		}
	}

	// 2. Inline transcript activity indicator stays visible beneath the last message even when parent yielded
	body := ansi.Strip(m.bodyLines())
	if !strings.Contains(body, "Waiting on 1 subagent · 1 shell") {
		t.Fatalf("expected inline Waiting on background indicator in transcript:\n%s", body)
	}

	// 3. Window title shows busy dot while background work is active
	m.title = "Finish issue #1106"
	if got := m.View().WindowTitle; got != "● Finish issue #1106" {
		t.Fatalf("WindowTitle = %q, want %q", got, "● Finish issue #1106")
	}

	// 4. /tasks formats a clean summary
	summary := m.tasksSummary()
	if !strings.Contains(summary, "Round 1 Code Reviewer") || !strings.Contains(summary, "bash scripts/gate.sh --wait") {
		t.Fatalf("unexpected /tasks summary:\n%s", summary)
	}
}

func TestParseTranscriptBackgroundSystemStopEmptyListAndExpiredTimer(t *testing.T) {
	origNow := bgNow
	bgNow = func() time.Time { return time.Date(2026, 12, 26, 19, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { bgNow = origNow })

	dir := t.TempDir()
	parentID := "b28ec551-9b58-4e30-9050-3a650ad1e650"
	subID := "33333333-3333-3333-3333-333333333333"
	parentLog := filepath.Join(dir, "transcript.jsonl")

	lines := []string{
		// task-4 and subID start before a force-cancel / server-restart system notice.
		`{"step_index":4,"type":"GENERIC","status":"RUNNING","created_at":"2026-12-26T18:35:38Z","content":"Tool is running as a background task with task id: ` + parentID + `/task-4\nTask Description: git grep -i ai-evidence-clinic"}`,
		`{"step_index":5,"type":"GENERIC","status":"DONE","created_at":"2026-12-26T18:36:00Z","content":"Created the following subagent:\n{\n  \"conversationId\": \"` + subID + `\"\n}"}`,
		// System-wide stop notice must cancel all tasks running at that point.
		`{"step_index":21,"type":"SYSTEM_MESSAGE","status":"DONE","created_at":"2026-12-26T18:40:12Z","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-26T18:40:12Z sender=system priority=MESSAGE_PRIORITY_LOW content=[Notice] All your subagents and background tasks have been stopped due to user force cancellation."}`,
		// task-50 starts after the system notice, then manage_task(list) reports none running.
		`{"step_index":50,"type":"GENERIC","status":"RUNNING","created_at":"2026-12-26T18:50:00Z","content":"Tool is running as a background task with task id: ` + parentID + `/task-50\nTask Description: oc wait pod"}`,
		`{"step_index":60,"type":"GENERIC","status":"DONE","created_at":"2026-12-26T18:52:00Z","content":"No background tasks are currently running."}`,
		// task-70 is an early-cancelled 2m timer (started 5m ago, past 2m + 30s grace).
		`{"step_index":70,"type":"GENERIC","status":"RUNNING","created_at":"2026-12-26T18:55:00Z","content":"Tool is running as a background task with task id: ` + parentID + `/task-70\nTask Description: Timer: 2m, Prompt: Check if build finished."}`,
		// task-71 is a still-active 7m timer (started 1m ago).
		`{"step_index":71,"type":"GENERIC","status":"RUNNING","created_at":"2026-12-26T18:59:00Z","content":"Tool is running as a background task with task id: ` + parentID + `/task-71\nTask Description: Timer: 7m, Prompt: Check phase 2."}`,
		// task-72 was canceled via US spelling in SYSTEM_MESSAGE.
		`{"step_index":72,"type":"GENERIC","status":"RUNNING","created_at":"2026-12-26T18:59:10Z","content":"Tool is running as a background task with task id: ` + parentID + `/task-72\nTask Description: grep -rn DISK_MAX"}`,
		`{"step_index":73,"type":"SYSTEM_MESSAGE","status":"DONE","created_at":"2026-12-26T18:59:20Z","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-26T18:59:20Z sender=` + parentID + `/task-72 priority=MESSAGE_PRIORITY_LOW content=Task id \"` + parentID + `/task-72\" was canceled with result:"}`,
	}
	if err := os.WriteFile(parentLog, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	tasks := parseTranscriptBackground(parentLog, parentID, nil)
	byID := map[string]bgTask{}
	for _, tk := range tasks {
		byID[tk.id] = tk
	}

	if got := byID[parentID+"/task-4"]; got.status != "cancelled" {
		t.Fatalf("task-4 should be cancelled by sender=system notice, got %+v", got)
	}
	if got := byID[subID]; got.status != "cancelled" {
		t.Fatalf("subagent should be cancelled by sender=system notice, got %+v", got)
	}
	if got := byID[parentID+"/task-50"]; got.status != "done" {
		t.Fatalf("task-50 should be cleared by empty manage_task(list), got %+v", got)
	}
	if got := byID[parentID+"/task-70"]; got.status != "cancelled" {
		t.Fatalf("expired 2m timer task-70 should be auto-cancelled, got %+v", got)
	}
	if got := byID[parentID+"/task-71"]; got.status != "running" {
		t.Fatalf("active 7m timer task-71 should remain running, got %+v", got)
	}
	if got := byID[parentID+"/task-72"]; got.status != "cancelled" {
		t.Fatalf("task-72 canceled (US spelling) should be cancelled, got %+v", got)
	}
}
