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

func TestParseTranscriptBackgroundManageSubagentsKillListAndCanceledLog(t *testing.T) {
	dir := t.TempDir()
	parentID := "b6971072-08e5-429d-a88b-d48d1f6a95d7"
	subKilledID := "24bec5da-767c-482b-9271-efa4b26deec8"
	subGoneID := "44444444-4444-4444-4444-444444444444"
	subCanceledLogID := "55555555-5555-5555-5555-555555555555"
	subStillRunningID := "66666666-6666-6666-6666-666666666666"

	// Subagent whose own transcript ended with status=CANCELED (without parent kill notice).
	subCanceledLogDir := filepath.Join(dir, subCanceledLogID, ".system_generated", "logs")
	if err := os.MkdirAll(subCanceledLogDir, 0o755); err != nil {
		t.Fatal(err)
	}
	subCanceledLog := filepath.Join(subCanceledLogDir, "transcript.jsonl")
	if err := os.WriteFile(subCanceledLog, []byte("{\"step_index\":1,\"status\":\"DONE\"}\n{\"step_index\":2,\"type\":\"PLANNER_RESPONSE\",\"status\":\"CANCELED\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	parentLog := filepath.Join(dir, "transcript.jsonl")
	lines := []string{
		// 1. Subagent spawned (with Role captured from PLANNER_RESPONSE even if roleHints is nil), then killed via manage_subagents.
		`{"step_index":7,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-30T02:14:40Z","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"CampusCore Harness Auditor\"","TypeName":"\"research\""}}]}`,
		`{"step_index":8,"type":"GENERIC","status":"DONE","created_at":"2026-12-30T02:14:45Z","content":"Created the following subagent:\n{\n  \"conversationId\":  \"` + subKilledID + `\"\n}"}`,
		`{"step_index":75,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-30T02:18:12Z","tool_calls":[{"name":"manage_subagents","args":{"Action":"\"kill\"","ConversationIds":"[\"` + subKilledID + `\"]"}}]}`,
		`{"step_index":76,"type":"GENERIC","status":"DONE","created_at":"2026-12-30T02:18:18Z","content":"Successfully killed 1 subagent(s) and their descendants.\nKilled roles: CampusCore Harness Auditor"}`,

		// 2. Two subagents spawned; manage_subagents(list) reports only subStillRunningID active (with its role).
		`{"step_index":80,"type":"GENERIC","status":"DONE","created_at":"2026-12-30T02:20:00Z","content":"Created the following subagent:\n{\n  \"conversationId\": \"` + subGoneID + `\"\n}"}`,
		`{"step_index":81,"type":"GENERIC","status":"DONE","created_at":"2026-12-30T02:20:05Z","content":"Created the following subagent:\n{\n  \"conversationId\": \"` + subStillRunningID + `\"\n}"}`,
		`{"step_index":82,"type":"GENERIC","status":"DONE","created_at":"2026-12-30T02:21:00Z","content":"You have 1 active subagent(s):\n[{\"role\":\"Live Worker\",\"type\":\"self\",\"conversationId\":\"` + subStillRunningID + `\",\"state\":\"running\"}]"}`,

		// 3. Subagent spawned later whose own transcript ends in CANCELED.
		`{"step_index":85,"type":"GENERIC","status":"DONE","created_at":"2026-12-30T02:22:00Z","content":"Created the following subagent:\n{\n  \"conversationId\": \"` + subCanceledLogID + `\",\n  \"logAbsoluteUri\": \"file://` + subCanceledLog + `\"\n}"}`,
	}
	if err := os.WriteFile(parentLog, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	tasks := parseTranscriptBackground(parentLog, parentID, nil)
	byID := map[string]bgTask{}
	for _, tk := range tasks {
		byID[tk.id] = tk
	}

	if got := byID[subKilledID]; got.status != "cancelled" || got.label != "CampusCore Harness Auditor" || got.ended.IsZero() {
		t.Fatalf("killed subagent should be cancelled with role & ended timestamp, got %+v", got)
	}
	if got := byID[subGoneID]; got.status != "done" || got.ended.IsZero() {
		t.Fatalf("subagent absent from manage_subagents(list) should be marked done, got %+v", got)
	}
	if got := byID[subStillRunningID]; got.status != "running" || got.label != "Live Worker" {
		t.Fatalf("active subagent from list should stay running and backfill role, got %+v", got)
	}
	if got := byID[subCanceledLogID]; got.status != "cancelled" || got.steps != 2 {
		t.Fatalf("subagent with CANCELED last log step should be cancelled, got %+v", got)
	}

	// Empty list (`You have 0 active subagent(s):\n[]`) clears any remaining running subagents.
	lines = append(lines, `{"step_index":90,"type":"GENERIC","status":"DONE","created_at":"2026-12-30T02:25:00Z","content":"You have 0 active subagent(s):\n[]"}`)
	if err := os.WriteFile(parentLog, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tasks = parseTranscriptBackground(parentLog, parentID, nil)
	for _, tk := range tasks {
		if tk.status == "running" {
			t.Fatalf("expected 0 running subagents after empty list, found %+v", tk)
		}
	}
}

func TestParseTranscriptBackgroundSystemMessagePreviewAndFileReadSafety(t *testing.T) {
	dir := t.TempDir()
	parentID := "5a65edec-eefd-40e1-947c-06a27ab24dae"
	parentLog := filepath.Join(dir, "transcript.jsonl")

	lines := []string{
		// Background shell started (with Created At header like real Antigravity transcripts).
		`{"step_index":9,"type":"GENERIC","status":"RUNNING","created_at":"2026-12-30T03:41:03Z","content":"Created At: 2026-12-29T22:41:03-05:00\nTool is running as a background task with task id: ` + parentID + `/task-9\nTask Description: inspect other transcript"}`,
		// Completion SYSTEM_MESSAGE whose stdout preview contains "Created the following subagent:" from another session.
		// Must STILL mark task-9 done instead of short-circuiting in the subagent spawn handler!
		`{"step_index":14,"type":"SYSTEM_MESSAGE","status":"DONE","created_at":"2026-12-30T03:41:14Z","content":"The following is a <SYSTEM_MESSAGE> not actually sent by the user.\n\n<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-30T03:41:14Z sender=` + parentID + `/task-9 priority=MESSAGE_PRIORITY_HIGH content=Task id \"` + parentID + `/task-9\" finished with result:\nCommand output:\nCreated the following subagent:\n{\"conversationId\":\"99999999-9999-9999-9999-999999999999\"}"}`,
		// read_file output containing test fixture strings must NOT spawn ghost tasks or subagents.
		`{"step_index":18,"type":"GENERIC","status":"DONE","created_at":"2026-12-30T03:41:46Z","content":"Created At: 2026-12-29T22:41:46-05:00\nCompleted At: 2026-12-29T22:41:47-05:00\nShowing lines 1-50 of 50\nTool is running as a background task with task id: fake/task-1\nCreated the following subagent:\n{\"conversationId\":\"88888888-8888-8888-8888-888888888888\"}"}`,
	}
	if err := os.WriteFile(parentLog, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	tasks := parseTranscriptBackground(parentLog, parentID, nil)
	if len(tasks) != 1 {
		t.Fatalf("expected exactly 1 task (no ghosts from preview/read_file), got %+v", tasks)
	}
	if tasks[0].id != parentID+"/task-9" || tasks[0].status != "done" {
		t.Fatalf("expected task-9 done, got %+v", tasks[0])
	}
}

func TestParseTranscriptBackgroundSubagentRevivalAndListState(t *testing.T) {
	dir := t.TempDir()
	parentID := "80957630-dec5-44bd-9e01-684588cc469f"
	subRevivedID := "389e33f9-fb07-4aeb-8f05-57ce201a8e2e"
	subDoneID := "8a61f0f8-adda-4547-8a51-a8ed542ab17a"

	// Subagent 1 sent a progress update earlier, then got revived by parent and kept working.
	sub1Dir := filepath.Join(dir, subRevivedID, ".system_generated", "logs")
	if err := os.MkdirAll(sub1Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	sub1Log := filepath.Join(sub1Dir, "transcript.jsonl")
	sub1Lines := []string{
		`{"step_index":1,"type":"GENERIC","status":"DONE","content":"Message sent to \"` + parentID + `\"."}`,
		`{"step_index":2,"type":"PLANNER_RESPONSE","status":"DONE","content":"Waiting on parent."}`,
		`{"step_index":3,"type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE> sender=` + parentID + ` content=Resume Round 2"}`,
		`{"step_index":4,"type":"PLANNER_RESPONSE","status":"DONE","content":"Running browser-verifier again."}`,
	}
	if err := os.WriteFile(sub1Log, []byte(strings.Join(sub1Lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Subagent 2 sent final update to parent + closing PLANNER_RESPONSE with no tool calls -> done.
	sub2Dir := filepath.Join(dir, subDoneID, ".system_generated", "logs")
	if err := os.MkdirAll(sub2Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	sub2Log := filepath.Join(sub2Dir, "transcript.jsonl")
	sub2Lines := []string{
		`{"step_index":1,"type":"GENERIC","status":"DONE","content":"Message sent to \"` + parentID + `\"."}`,
		`{"step_index":2,"type":"PLANNER_RESPONSE","status":"DONE","content":"Sent READY_FOR_STACK_POST_R1 to parent."}`,
	}
	if err := os.WriteFile(sub2Log, []byte(strings.Join(sub2Lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	parentLog := filepath.Join(dir, "transcript.jsonl")
	lines := []string{
		`{"step_index":1,"type":"GENERIC","status":"DONE","created_at":"2026-12-30T13:08:22Z","content":"Created the following subagent:\n{\n  \"conversationId\": \"` + subRevivedID + `\",\n  \"logAbsoluteUri\": \"file://` + sub1Log + `\"\n}"}`,
		`{"step_index":2,"type":"GENERIC","status":"DONE","created_at":"2026-12-30T13:08:51Z","content":"Created the following subagent:\n{\n  \"conversationId\": \"` + subDoneID + `\",\n  \"logAbsoluteUri\": \"file://` + sub2Log + `\"\n}"}`,
		// Both report progress to parent -> marked done initially.
		`{"step_index":3,"type":"SYSTEM_MESSAGE","status":"DONE","created_at":"2026-12-30T13:20:00Z","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-30T13:20:00Z sender=` + subRevivedID + ` priority=MESSAGE_PRIORITY_HIGH content=Round 1 done"}`,
		`{"step_index":4,"type":"SYSTEM_MESSAGE","status":"DONE","created_at":"2026-12-30T13:21:49Z","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-30T13:21:49Z sender=` + subDoneID + ` priority=MESSAGE_PRIORITY_HIGH content=READY_FOR_STACK_POST_R1"}`,
		// Parent revives subRevivedID via send_message!
		`{"step_index":5,"type":"GENERIC","status":"DONE","created_at":"2026-12-30T15:36:31Z","content":"Created At: 2026-12-30T10:36:31-05:00\nCompleted At: 2026-12-30T10:36:33-05:00\nMessage sent to \"` + subRevivedID + `\"."}`,
	}
	if err := os.WriteFile(parentLog, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	tasks := parseTranscriptBackground(parentLog, parentID, []string{"PR 3 Chat Narration", "PR 6 Agent Hints"})
	byID := map[string]bgTask{}
	for _, tk := range tasks {
		byID[tk.id] = tk
	}
	if got := byID[subRevivedID]; got.status != "running" || !got.ended.IsZero() || got.steps != 4 {
		t.Fatalf("revived subagent should stay running with cleared ended and 4 steps, got %+v", got)
	}
	if got := byID[subDoneID]; got.status != "done" {
		t.Fatalf("finished subagent should remain done, got %+v", got)
	}
}
