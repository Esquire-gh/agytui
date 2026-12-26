package ui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Esquire-gh/agytui/internal/acp"

	tea "charm.land/bubbletea/v2"
	ansi "github.com/charmbracelet/x/ansi"
)

func textUpdate(kind, text string) acp.Update {
	b, _ := json.Marshal(map[string]string{"type": "text", "text": text})
	return acp.Update{SessionUpdate: kind, Content: b}
}

func TestAttachBuildsTranscriptFromReplay(t *testing.T) {
	m := newFakeModel()
	m.pick = picker{open: true}
	m.beginAttach("11111111-2222-3333-4444-555555555555", false)
	m.handleEvent(Event{Update: ptr(textUpdate("user_message_chunk", "read note.txt"))})
	m.handleEvent(Event{Update: ptr(textUpdate("agent_message_chunk", "It says alpha."))})
	m.handleEvent(Event{Update: &acp.Update{
		SessionUpdate: "tool_call", ToolCallID: "t1", Title: "Read note.txt", Kind: "read", Status: "completed",
	}})
	m.handleEvent(Event{Update: &acp.Update{SessionUpdate: "usage_update", Used: 900, Size: 1000}})

	if len(m.blocks) != 0 {
		t.Fatalf("replay leaked into the live transcript: %d blocks", len(m.blocks))
	}
	if len(m.replay) != 4 {
		t.Fatalf("captured %d updates, want 4", len(m.replay))
	}

	res := acp.SessionResult{SessionID: "11111111-2222-3333-4444-555555555555"}
	m.attachRes = &res
	m.finishAttach()

	if m.sessionID != res.SessionID {
		t.Fatalf("sessionID = %q", m.sessionID)
	}
	if m.attaching != "" || len(m.replay) != 0 {
		t.Fatal("attach state was not cleared")
	}
	kinds := []blockKind{}
	for _, b := range m.blocks {
		kinds = append(kinds, b.kind)
	}
	want := fmt.Sprint([]blockKind{bkUser, bkText, bkTool, bkNotice})
	if fmt.Sprint(kinds) != want {
		t.Fatalf("blocks = %v, want %v", kinds, want)
	}
	if m.used != 900 || m.size != 1000 {
		t.Fatalf("usage = %d/%d", m.used, m.size)
	}
	if m.blocks[1].streaming {
		t.Fatal("replayed text stayed in its streaming state")
	}
	if m.blocks[2].status != "completed" {
		t.Fatal("replayed tool was not finalized")
	}
}

func TestSettleNeedsTheLoadResultFirst(t *testing.T) {
	m := newFakeModel()
	m.attaching = "x"
	m.attachSeq = 3
	// a settle that arrives before session/load answered must not clear state
	if _, cmd := m.Update(attachSettledMsg{seq: 3}); cmd != nil {
		t.Fatal("settle before the result did something")
	}
	if m.attaching != "x" {
		t.Fatal("settle before the result cleared the attach")
	}
	// a stale settle must not fire either
	m.attachRes = &acp.SessionResult{SessionID: "x"}
	m.attachSeq = 5
	m.Update(attachSettledMsg{seq: 4})
	if m.attaching != "x" {
		t.Fatal("stale settle fired")
	}
}

func TestPickerFiltersAndMoves(t *testing.T) {
	m := newFakeModel()
	m.pick = picker{open: true}
	m.pick.all = []acp.SessionSummary{
		{SessionID: "aaaa1111-0000-0000-0000-000000000000", Cwd: m.cwd, Title: "Read note.txt", UpdatedAt: time.Now()},
		{SessionID: "bbbb2222-0000-0000-0000-000000000000", Cwd: m.cwd, Title: "List files", UpdatedAt: time.Now().Add(-3 * time.Hour)},
		{SessionID: "cccc3333-0000-0000-0000-000000000000", Cwd: "/elsewhere", Title: "Other project", UpdatedAt: time.Now()},
	}
	m.pickRefresh()
	if len(m.pick.shown) != 2 {
		t.Fatalf("shown = %d, want 2 in this folder", len(m.pick.shown))
	}
	m.pickMove(1)
	if m.pick.sel != 1 {
		t.Fatalf("sel = %d", m.pick.sel)
	}
	m.pick.filter = "note"
	m.pickRefresh()
	if len(m.pick.shown) != 1 || m.pick.shown[0].Title != "Read note.txt" {
		t.Fatalf("filter result = %v", m.pick.shown)
	}
	m.pick.allCwds = true
	m.pick.filter = ""
	m.pickRefresh()
	if len(m.pick.shown) != 3 {
		t.Fatalf("shown = %d, want 3 with all folders", len(m.pick.shown))
	}
}

func TestPickerFitsEveryWidth(t *testing.T) {
	for _, w := range []int{28, 40, 60, 80, 100, 140} {
		for _, h := range []int{20, 32, 50} {
			m := newFakeModel()
			m.width, m.height = w, h
			m.layout()
			m.pick = picker{open: true, all: sampleSessions(m.cwd)}
			m.pickRefresh()
			assertWidth(t, m.View().Content, w)
		}
	}
}

func sampleSessions(cwd string) []acp.SessionSummary {
	now := time.Now()
	return []acp.SessionSummary{
		{SessionID: "e69f09aa-c306-469b-b52d-1ed085066c19", Cwd: cwd, Title: "Explain directory purpose", UpdatedAt: now.Add(-2 * time.Hour)},
		{SessionID: "59661226-6f93-49f3-bb1a-bc67743484e4", Cwd: cwd, Title: "List directory files", UpdatedAt: now.Add(-3 * time.Hour)},
		{SessionID: "dedea9e6-fd8b-4650-a38d-bf7391bb3384", Cwd: cwd, Title: "Read note.txt contents and size", UpdatedAt: now.Add(-3*time.Hour - 20*time.Minute)},
		{SessionID: "1e91ddfe-0c91-42e3-82b6-e4f87ba717dc", Cwd: cwd, Title: "List workspace files", UpdatedAt: now.Add(-24 * time.Hour)},
		{SessionID: "2fe8e883-d09c-4118-8fa1-cd867c23b98b", Cwd: cwd, Title: "Read note.txt contents", UpdatedAt: now.Add(-48 * time.Hour)},
		{SessionID: "c4e8fae7-f79d-4d9f-a3be-05f5f472c871", Cwd: "/work/other-project", Title: "Say agytui is alive", UpdatedAt: now.Add(-72 * time.Hour)},
	}
}

func TestPickerClickOpensTheRowUnderThePointer(t *testing.T) {
	m := newFakeModel()
	m.width, m.height = 100, 34
	m.layout()
	m.pick = picker{open: true, all: sampleSessions(m.cwd)}
	m.pickRefresh()
	m.View() // lays out the dialog and records where the rows start

	if m.pick.listTop == 0 {
		t.Fatal("dialog did not record its row offset")
	}
	if !m.pickClick(m.pick.listTop + 1) {
		t.Fatal("click on the second row did not land")
	}
	if m.pick.sel != 1 {
		t.Fatalf("sel = %d, want 1", m.pick.sel)
	}
	if s := m.pickSel(); s == nil || s.Title != "List directory files" {
		t.Fatalf("selected %v", s)
	}
	if m.pickClick(m.pick.listTop - 1) {
		t.Fatal("click above the rows landed")
	}
}

func TestPickerLettersFilterInsteadOfRunningShortcuts(t *testing.T) {
	m := newFakeModel()
	m.width, m.height = 100, 34
	m.layout()
	m.pick = picker{open: true, all: sampleSessions(m.cwd)}
	m.pickRefresh()

	for _, ch := range []string{"n", "f", "q"} {
		m.handlePickKey(tea.KeyPressMsg{Text: ch, Code: rune(ch[0])})
	}
	if m.pick.filter != "nfq" {
		t.Fatalf("filter = %q, want nfq", m.pick.filter)
	}
	if !m.pick.open {
		t.Fatal("typing a letter closed the picker")
	}
	if m.pick.all[0].SessionID == "" || m.attaching != "" {
		t.Fatal("typing a letter started an attach")
	}
}

func TestSessionInfoUpdateNamesTheSession(t *testing.T) {
	m := newFakeModel()
	m.applyUpdate(acp.Update{SessionUpdate: "session_info_update", Title: "List the files here"})
	if m.title != "List the files here" {
		t.Fatalf("title = %q", m.title)
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "agytui · List the files here") {
		t.Fatal("header does not show the session title")
	}
}

func TestResumedOptionInstallsHistory(t *testing.T) {
	res := acp.SessionResult{SessionID: "11111111-2222-3333-4444-555555555555"}
	replay := []acp.Update{
		textUpdate("user_message_chunk", "hello"),
		textUpdate("agent_message_chunk", "hi there"),
		{SessionUpdate: "session_info_update", Title: "hello"},
	}
	m := New(nil, make(chan Event, 1), res, "/tmp", Resumed(res, replay))
	if m.sessionID != res.SessionID {
		t.Fatalf("sessionID = %q", m.sessionID)
	}
	if m.title != "hello" {
		t.Fatalf("title = %q", m.title)
	}
	if len(m.blocks) != 3 {
		t.Fatalf("blocks = %d, want user, text and the resumed notice", len(m.blocks))
	}
	if m.blocks[0].kind != bkUser || m.blocks[0].streaming {
		t.Fatal("replayed user message missing or still streaming")
	}
	if m.attaching != "" {
		t.Fatal("model still thinks it is attaching")
	}
}

func TestPreviewSessions(t *testing.T) {
	m := newFakeModel()
	m.pick = picker{open: true, all: sampleSessions(m.cwd)}
	m.pickRefresh()
	m.pick.sel = 1
	fmt.Println(m.View().Content)
	assertWidth(t, m.View().Content, m.width)
}

func TestPreviewResumedTurn(t *testing.T) {
	m := newFakeModel()
	m.blocks = []*block{
		{kind: bkUser, text: "Read note.txt"},
		{kind: bkText, text: "It says **alpha**."},
		{kind: bkNotice, text: "resumed e69f09aa · 1 turn · Gemini Neon"},
	}
	m.follow = true
	fmt.Println(m.View().Content)
	assertWidth(t, m.View().Content, m.width)
}

func TestSessionsCacheOpensInstantly(t *testing.T) {
	m := newFakeModel()
	now := time.Now()
	cwdSessions := []acp.SessionSummary{
		{SessionID: "old-1111", Cwd: m.cwd, Title: "Older", UpdatedAt: now.Add(-2 * time.Hour)},
		{SessionID: "new-2222", Cwd: m.cwd, Title: "Newer", UpdatedAt: now.Add(-5 * time.Minute)},
	}
	m.applySessionsMsg(sessionsMsg{scope: "cwd", sessions: cwdSessions})

	// Opening /sessions with warm cache renders immediately without spinner.
	m.openSessions()
	if !m.pick.open {
		t.Fatal("picker did not open")
	}
	if m.pick.loading {
		t.Fatal("picker showed loading spinner despite warm cache")
	}
	if len(m.pick.shown) != 2 || m.pick.shown[0].Title != "Newer" {
		t.Fatalf("shown = %v, want newest session first", m.pick.shown)
	}

	// All-folders prefetch updates cache cleanly and Tab switches immediately.
	allSessions := append(cwdSessions, acp.SessionSummary{
		SessionID: "other-3333", Cwd: "/elsewhere", Title: "Other repo", UpdatedAt: now,
	})
	m.applySessionsMsg(sessionsMsg{scope: "all", sessions: allSessions})
	m.handlePickKey(tea.KeyPressMsg{Code: tea.KeyTab})
	if !m.pick.allCwds || len(m.pick.shown) != 3 || m.pick.shown[0].Title != "Other repo" {
		t.Fatalf("after Tab: allCwds=%v shown=%v", m.pick.allCwds, m.pick.shown)
	}

	// Bracketed paste inside picker filters on a single line.
	m.Update(tea.PasteMsg{Content: "Other\nrepo"})
	if m.pick.filter != "Other repo" || len(m.pick.shown) != 1 {
		t.Fatalf("after paste: filter=%q shown=%d", m.pick.filter, len(m.pick.shown))
	}
}

func ptr[T any](v T) *T { return &v }

var _ = strings.TrimSpace
