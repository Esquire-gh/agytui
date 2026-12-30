package ui

import (
	"strings"
	"testing"

	"github.com/Esquire-gh/agytui/internal/acp"

	tea "charm.land/bubbletea/v2"
	ansi "github.com/charmbracelet/x/ansi"
)

func newModelWithConfigs() *model {
	m := newFakeModel()
	m.cfg = []acp.ConfigOption{
		{
			ID:           "model",
			Name:         "Model",
			CurrentValue: "gemini-4-neon",
			Options: []acp.ConfigChoice{
				{Value: "gemini-4-neon", Name: "Gemini Neon"},
				{Value: "gemini-4-carbon", Name: "Gemini Carbon"},
				{Value: "claude-opus-5-5", Name: "Claude Opus 5.5"},
				{Value: "claude-sonnet-5-5", Name: "Claude Sonnet 5.5"},
			},
		},
		{
			ID:           "thought_level",
			Name:         "Thinking Level",
			CurrentValue: "high",
			Options: []acp.ConfigChoice{
				{Value: "low", Name: "Low"},
				{Value: "medium", Name: "Medium"},
				{Value: "high", Name: "High"},
				{Value: "xhigh", Name: "Extra"},
			},
		},
		{
			ID:           "mode",
			Name:         "Mode",
			CurrentValue: "default",
			Options: []acp.ConfigChoice{
				{Value: "default", Name: "Default", Description: "Ask before edits and commands."},
				{Value: "accept-edits", Name: "Accept edits", Description: "Approve file edits without asking."},
				{Value: "auto", Name: "Auto", Description: "Approve edits and safe commands."},
				{Value: "plan", Name: "Plan", Description: "Plan carefully before executing."},
			},
		},
	}
	m.refreshConfigValues()
	return m
}

func TestOptionPickerModelEffortModeNavigationAndFilter(t *testing.T) {
	m := newModelWithConfigs()

	// Typing /effort and pressing Enter opens the Thinking Level modal
	// with the current option ("high", index 2) pre-selected.
	typeText(m, "/effort")
	sendKey(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.optPick.open || m.optPick.id != "thought_level" {
		t.Fatalf("expected thought_level picker open, got open=%v id=%q", m.optPick.open, m.optPick.id)
	}
	if m.optPick.sel != 2 {
		t.Fatalf("initial sel = %d, want 2 (high)", m.optPick.sel)
	}

	// Arrow down moves to Extra (index 3), another down wraps to Low (index 0).
	sendKey(m, tea.KeyPressMsg{Code: tea.KeyDown})
	if m.optPick.sel != 3 {
		t.Fatalf("after Down: sel = %d, want 3", m.optPick.sel)
	}
	sendKey(m, tea.KeyPressMsg{Code: tea.KeyDown})
	if m.optPick.sel != 0 {
		t.Fatalf("after wrap Down: sel = %d, want 0", m.optPick.sel)
	}
	// Arrow up wraps back to index 3.
	sendKey(m, tea.KeyPressMsg{Code: tea.KeyUp})
	if m.optPick.sel != 3 {
		t.Fatalf("after wrap Up: sel = %d, want 3", m.optPick.sel)
	}

	// Render and verify width, height, and truecolor Night Owl painting.
	v := m.View()
	assertWidth(t, v.Content, m.width)
	if got := len(strings.Split(v.Content, "\n")); got != m.height {
		t.Fatalf("rendered %d lines, want %d", got, m.height)
	}
	plain := ansi.Strip(v.Content)
	if !strings.Contains(plain, "Thinking Level") || !strings.Contains(plain, "Extra") {
		t.Fatalf("modal missing expected labels:\n%s", plain)
	}

	// Esc closes without applying.
	sendKey(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.optPick.open {
		t.Fatal("Esc did not close option picker")
	}

	// Typing a slash prefix "/mo" and pressing Enter selects & opens /model immediately!
	typeText(m, "/mo")
	sendKey(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.optPick.open || m.optPick.id != "model" {
		t.Fatalf("expected /mo + Enter to open model picker, got open=%v id=%q", m.optPick.open, m.optPick.id)
	}

	// Typing filters live.
	typeText(m, "opus")
	if len(m.optPick.shown) != 1 || m.optPick.shown[0].Value != "claude-opus-5-5" {
		t.Fatalf("filtered shown = %v, want claude-opus-5-5", m.optPick.shown)
	}

	// Enter returns a non-nil command (to call session/set_config_option) and closes the modal.
	cmd := sendKey(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.optPick.open {
		t.Fatal("Enter did not close option picker")
	}
	if cmd == nil {
		t.Fatal("Enter on different option returned nil cmd")
	}
}

func TestOptionPickerModeShowsDescriptionAndClickSelects(t *testing.T) {
	m := newModelWithConfigs()
	typeText(m, "/mode")
	sendKey(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.optPick.open || m.optPick.id != "mode" {
		t.Fatalf("expected mode picker open, got open=%v id=%q", m.optPick.open, m.optPick.id)
	}

	// Move down to "Accept edits" and verify its description renders inside the modal.
	sendKey(m, tea.KeyPressMsg{Code: tea.KeyDown})
	v := m.View()
	assertWidth(t, v.Content, m.width)
	plain := ansi.Strip(v.Content)
	if !strings.Contains(plain, "Approve file edits without asking.") {
		t.Fatalf("expected mode description in modal:\n%s", plain)
	}

	// Clicking row 3 ("Plan") selects it and returns a command.
	cmd := m.handleClick(m.optPick.listTop + 3)
	if m.optPick.open {
		t.Fatal("click did not close option picker")
	}
	if cmd == nil {
		t.Fatal("clicking Plan did not return apply cmd")
	}
}

func TestConfigCommandsWorkMidTurnWhileBusy(t *testing.T) {
	m := newModelWithConfigs()
	m.busy = true

	// 1. /effort without args opens the thinking-level picker while busy.
	if handled, _ := m.slash("/effort"); !handled {
		t.Fatal("/effort was not handled while busy")
	}
	if !m.optPick.open || m.optPick.id != "thought_level" {
		t.Fatalf("expected /effort picker open while busy, got open=%v id=%q", m.optPick.open, m.optPick.id)
	}
	m.closeModals()

	// 2. /effort low dispatches session/set_config_option immediately while busy.
	handled, cmd := m.slash("/effort low")
	if !handled || cmd == nil {
		t.Fatalf("expected /effort low to dispatch setConfig while busy, handled=%v cmd=%v", handled, cmd)
	}
	if strings.Contains(m.toast, "wait for the current turn") {
		t.Fatalf("/effort low should not be blocked while busy, toast=%q", m.toast)
	}

	// 3. /model and /mode also open pickers mid-turn.
	if handled, _ := m.slash("/model"); !handled || !m.optPick.open || m.optPick.id != "model" {
		t.Fatalf("expected /model picker open while busy, got handled=%v open=%v id=%q", handled, m.optPick.open, m.optPick.id)
	}
	m.closeModals()
	if handled, _ := m.slash("/mode"); !handled || !m.optPick.open || m.optPick.id != "mode" {
		t.Fatalf("expected /mode picker open while busy, got handled=%v open=%v id=%q", handled, m.optPick.open, m.optPick.id)
	}
	m.closeModals()

	// 4. Session-switching commands like /resume still wait until idle.
	if handled, _ := m.slash("/resume"); !handled || !strings.Contains(m.toast, "wait for the current turn") {
		t.Fatalf("expected /resume to stay blocked while busy, handled=%v toast=%q", handled, m.toast)
	}
}

func TestNightOwlPaletteAndComposerBreathingRow(t *testing.T) {
	m := newModelWithConfigs()
	v := m.View()

	// Verify Night Owl canvas (#011627 -> 1;22;39), panel (#0B253A -> 11;37;58), accent (#82AAFF -> 130;170;255).
	if !strings.Contains(v.Content, "48;2;1;22;39") {
		t.Error("view missing Night Owl #011627 canvas background")
	}
	if !strings.Contains(v.Content, "48;2;11;37;58") {
		t.Error("view missing Night Owl #0B253A panel background")
	}
	if !strings.Contains(v.Content, "38;2;130;170;255") {
		t.Error("view missing Night Owl #82AAFF accent")
	}

	// Composer should have a blank canvas gap above it and a breathing row between
	// the textarea and metadata row.
	comp := strings.Split(ansi.Strip(m.composerView()), "\n")
	// Expected rows: [0] outer gap, [1] top pad, [2] prompt line, [3] breathing pad, [4] metadata line, [5] bottom cap
	if len(comp) != 6 {
		t.Fatalf("single-line composer has %d rows, want 6 (including outer gap and breathing row):\n%s", len(comp), strings.Join(comp, "\n"))
	}
	if strings.TrimSpace(comp[0]) != "" {
		t.Fatalf("row 0 above composer card is not blank gap space: %q", comp[0])
	}
	if strings.TrimSpace(strings.Trim(comp[3], " ┃")) != "" {
		t.Fatalf("row 3 between input and metadata is not blank breathing space: %q", comp[3])
	}
}

func TestOptionPickerRenderWidths(t *testing.T) {
	m := newModelWithConfigs()
	for _, w := range []int{60, 80, 100, 140} {
		m.width = w
		m.height = 30
		for _, id := range []string{"model", "thought_level", "mode"} {
			if !m.openOptions(id) {
				t.Fatalf("openOptions(%q) returned false", id)
			}
			v := m.View()
			assertWidth(t, v.Content, w)
			if got := len(strings.Split(v.Content, "\n")); got != m.height {
				t.Fatalf("width=%d id=%s: rendered %d lines, want %d", w, id, got, m.height)
			}
		}
	}
}
