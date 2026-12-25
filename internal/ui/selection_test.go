package ui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func withMockClipboard(t *testing.T, initial string) *string {
	t.Helper()
	clip := initial
	origWrite := clipboardWrite
	origRead := clipboardRead
	clipboardWrite = func(s string) bool {
		clip = s
		return true
	}
	clipboardRead = func() (string, error) {
		return clip, nil
	}
	t.Cleanup(func() {
		clipboardWrite = origWrite
		clipboardRead = origRead
	})
	return &clip
}

func TestNonQuestionSectionsIndentedTwoSpacesInsideQuestionRail(t *testing.T) {
	m := newFakeModel()
	m.width, m.height = 100, 32
	m.busy = true
	m.turnStart = time.Now().Add(-2 * time.Second)
	m.blocks = []*block{
		{kind: bkUser, text: "What does main do?"},
		{kind: bkThought, text: "Checking main.go entrypoint", started: time.Now(), ended: time.Now()},
		{kind: bkTool, id: "t1", title: "Read main.go", toolKind: "read", status: "completed", started: time.Now(), ended: time.Now()},
		{kind: bkText, text: "Main initializes the ACP client and launches Bubble Tea."},
		{kind: bkTurn, agent: "antigravity", model: "Gemini Neon", started: time.Now().Add(-2 * time.Second), ended: time.Now()},
	}

	plain := ansi.Strip(m.bodyLines())
	var userCol, groupCol, answerCol, receiptCol, activityCol = -1, -1, -1, -1, -1
	for _, line := range strings.Split(plain, "\n") {
		if idx := strings.Index(line, "┃"); idx >= 0 && userCol < 0 {
			userCol = idx
		}
		if idx := strings.Index(line, "▸"); idx >= 0 && groupCol < 0 {
			groupCol = idx
		}
		if idx := strings.Index(line, "Main initializes"); idx >= 0 && answerCol < 0 {
			answerCol = idx
		}
		if idx := strings.Index(line, "▣"); idx >= 0 && receiptCol < 0 {
			receiptCol = idx
		}
		if idx := strings.Index(line, "Thinking"); idx >= 0 && strings.Contains(line, "esc to stop") && activityCol < 0 {
			activityCol = idx
		}
	}

	if userCol != 2 {
		t.Fatalf("expected user rail at col 2, got %d\n%s", userCol, plain)
	}
	for name, col := range map[string]int{
		"tool/thought group": groupCol,
		"answer text":        answerCol,
		"turn receipt":       receiptCol,
		"inline activity":    activityCol,
	} {
		if col < userCol+2 {
			t.Fatalf("expected %s to be indented at least 2 spaces past user rail (col >= %d), got col %d\n%s", name, userCol+2, col, plain)
		}
	}
}

func TestTranscriptDragSelectAutoCopiesAndHighlights(t *testing.T) {
	clip := withMockClipboard(t, "")
	m := newFakeModel()
	m.width, m.height = 100, 28
	m.blocks = []*block{
		{kind: bkUser, text: "Say hello"},
		{kind: bkText, text: "Hello from Night Owl terminal UI."},
	}
	m.layout()
	m.bodyLines()

	// Find the response line and column of "Night Owl"
	targetLine := -1
	startCol := -1
	for i, l := range m.lastLines {
		p := ansi.Strip(l)
		if idx := strings.Index(p, "Night Owl"); idx >= 0 {
			targetLine = i
			startCol = idx
			break
		}
	}
	if targetLine < 0 {
		t.Fatal("could not find response line in transcript")
	}
	screenY := m.bodyTop + (targetLine - m.scroll)
	endCol := startCol + len("Night Owl") - 1

	// Press -> drag -> release
	m.Update(tea.MouseClickMsg{X: startCol, Y: screenY, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: endCol, Y: screenY, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: endCol, Y: screenY, Button: tea.MouseLeft})

	if *clip != "Night Owl" {
		t.Fatalf("expected clipboard %q, got %q", "Night Owl", *clip)
	}
	if !strings.Contains(m.toast, "copied") {
		t.Fatalf("expected copy toast, got %q", m.toast)
	}
	// Highlighted body should contain Night Owl selection bg #234E70 (35;78;112)
	body := m.bodyLines()
	if !strings.Contains(body, "48;2;35;78;112") {
		t.Fatalf("expected selection background escape in rendered body")
	}

	// ctrl+c while selection is active should copy (not quit)
	*clip = ""
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if *clip != "Night Owl" {
		t.Fatalf("expected ctrl+c to copy active selection, got %q", *clip)
	}
	if cmd == nil {
		t.Fatal("expected toast/clipboard cmd from ctrl+c copy")
	}

	// esc clears selection
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.sel.hasRange() {
		t.Fatal("expected esc to clear transcript selection")
	}
}

func TestTranscriptDoubleClickWordAndTripleClickLine(t *testing.T) {
	clip := withMockClipboard(t, "")
	m := newFakeModel()
	m.width, m.height = 100, 28
	m.blocks = []*block{
		{kind: bkUser, text: "Check"},
		{kind: bkText, text: "Alpha beta_gamma delta."},
	}
	m.layout()
	m.bodyLines()

	targetLine := -1
	wordCol := -1
	for i, l := range m.lastLines {
		p := ansi.Strip(l)
		if idx := strings.Index(p, "beta_gamma"); idx >= 0 {
			targetLine = i
			wordCol = idx + 3
			break
		}
	}
	if targetLine < 0 {
		t.Fatal("could not find response line")
	}
	screenY := m.bodyTop + (targetLine - m.scroll)

	// 1st click + release (no drag)
	m.Update(tea.MouseClickMsg{X: wordCol, Y: screenY, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: wordCol, Y: screenY, Button: tea.MouseLeft})
	// 2nd click -> double-click word select
	m.Update(tea.MouseClickMsg{X: wordCol, Y: screenY, Button: tea.MouseLeft})
	if *clip != "beta_gamma" {
		t.Fatalf("double-click expected %q, got %q", "beta_gamma", *clip)
	}
	// 3rd click -> triple-click line select
	m.Update(tea.MouseClickMsg{X: wordCol, Y: screenY, Button: tea.MouseLeft})
	if *clip != "Alpha beta_gamma delta." {
		t.Fatalf("triple-click expected %q, got %q", "Alpha beta_gamma delta.", *clip)
	}
}

func TestTranscriptSingleClickStillTogglesCollapsibleToolRow(t *testing.T) {
	m := newFakeModel()
	m.width, m.height = 80, 24
	m.blocks = []*block{
		{kind: bkUser, text: "go"},
		{kind: bkTool, id: "1", title: "Read a.go", toolKind: "read", status: "completed",
			started: time.Now(), ended: time.Now(),
			detail: []detailLine{{kind: "code", text: "line"}}},
	}
	m.layout()
	m.bodyLines()

	target := -1
	for i, k := range m.screenKeys {
		if k == "b1" {
			target = i
			break
		}
	}
	if target < 0 {
		t.Fatal("tool row not found")
	}
	y := m.bodyTop + target
	m.Update(tea.MouseClickMsg{X: 8, Y: y, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: 8, Y: y, Button: tea.MouseLeft})
	if !m.blocks[1].expanded {
		t.Fatal("single click press+release did not expand tool card")
	}
}

func TestInputBoxClickDragSelectCopyCutPaste(t *testing.T) {
	clip := withMockClipboard(t, "PASTED")
	m := newFakeModel()
	m.width, m.height = 100, 28
	m.layout()
	m.input.SetValue("hello world here")
	m.bodyLines()

	left, top, _, _ := m.composerBoxBounds()
	// Prompt is "❯ " (2 cells), so "hello" is at x = left+2..left+6, "world" at left+8..left+12
	worldStartX := left + 2 + len("hello ")
	worldEndX := worldStartX + len("world")

	// 1. Drag-select "world" in the input box
	m.Update(tea.MouseClickMsg{X: worldStartX, Y: top, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: worldEndX, Y: top, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: worldEndX, Y: top, Button: tea.MouseLeft})

	if !m.input.HasSelection() || m.input.SelectedText() != "world" {
		t.Fatalf("expected input selection %q, got has=%v text=%q", "world", m.input.HasSelection(), m.input.SelectedText())
	}

	// 2. ctrl+c copies input selection without quitting
	m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if *clip != "world" {
		t.Fatalf("expected ctrl+c to copy %q, got %q", "world", *clip)
	}

	// 3. Paste replaces the selected text in the input box
	m.Update(tea.PasteMsg{Content: "cosmos"})
	if got := m.input.Value(); got != "hello cosmos here" {
		t.Fatalf("expected paste to replace selection -> %q, got %q", "hello cosmos here", got)
	}

	// 4. Double-click on "cosmos" selects it, then ctrl+x cuts it
	m.Update(tea.MouseClickMsg{X: worldStartX + 2, Y: top, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: worldStartX + 2, Y: top, Button: tea.MouseLeft})
	m.Update(tea.MouseClickMsg{X: worldStartX + 2, Y: top, Button: tea.MouseLeft})
	if m.input.SelectedText() != "cosmos" {
		t.Fatalf("expected double-click in composer to select %q, got %q", "cosmos", m.input.SelectedText())
	}
	m.Update(tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
	if *clip != "cosmos" {
		t.Fatalf("expected ctrl+x to cut %q, got %q", "cosmos", *clip)
	}
	if got := m.input.Value(); got != "hello  here" {
		t.Fatalf("expected composer after cut to be %q, got %q", "hello  here", got)
	}

	// 5. Right-click in composer with no selection pastes from clipboard
	m.Update(tea.MouseClickMsg{X: worldStartX, Y: top, Button: tea.MouseRight})
	if !strings.Contains(m.input.Value(), "cosmos") {
		t.Fatalf("expected right-click paste to insert %q, got %q", "cosmos", m.input.Value())
	}
}
