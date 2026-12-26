package ui

import (
	"strings"
	"testing"

	"github.com/Esquire-gh/agytui/internal/acp"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestNoticeRendersAsDistinctItalicDividerAndPanel(t *testing.T) {
	// Single-line notice (e.g. resumed banner) must be italic + muted + divider rule
	b := &block{kind: bkNotice, text: "resumed d9929939 · 29 turns · Gemini Neon"}
	lines := b.renderNotice(80)
	if len(lines) != 1 {
		t.Fatalf("expected 1 divider line, got %d", len(lines))
	}
	raw := lines[0]
	plain := ansi.Strip(raw)
	if !strings.Contains(plain, "──  resumed d9929939 · 29 turns · Gemini Neon  ──") {
		t.Fatalf("expected hairline divider around notice, got %q", plain)
	}
	// Italic SGR (3) and Night Owl muted slate #5F7E97 (95;126;151)
	if !strings.Contains(raw, "95;126;151") || (!strings.Contains(raw, ";3m") && !strings.Contains(raw, "[3;") && !strings.Contains(raw, ";3;")) {
		t.Fatalf("expected italic muted style on notice, got raw %q", raw)
	}

	// Multi-line notice (/help, /context) renders in a subtle Night Owl panel
	multi := &block{kind: bkNotice, text: "line one\nline two"}
	mlines := multi.renderNotice(60)
	if len(mlines) != 4 {
		t.Fatalf("expected 4 panel lines (top pad + 2 lines + bottom pad), got %d", len(mlines))
	}
	if !strings.Contains(mlines[1], "48;2;11;37;58") {
		t.Fatalf("expected panel bg #0B253A on multi-line notice, got %q", mlines[1])
	}
}

func TestExitCommandInAutocompleteAndQuits(t *testing.T) {
	m := newFakeModel()
	m.width, m.height = 100, 28
	m.input.SetValue("/ex")
	m.updateCompletions()

	found := false
	for _, c := range m.prompt {
		if c == "/exit" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected /exit in slash autocomplete for '/ex', got %+v", m.prompt)
	}
	if d := m.commandDesc("/exit"); d == "" {
		t.Fatal("expected description for /exit")
	}

	cmd := m.submit("/exit")
	if cmd == nil {
		t.Fatal("expected /exit to return quit cmd")
	}
}

func TestConfigModalShowsAllACPOptionsCapabilitiesAndSubPickerRoundTrip(t *testing.T) {
	m := newModelWithConfigs()
	m.width, m.height = 100, 30
	m.tier = "Google AI Ultra"
	m.agentInfo = acp.AgentInfo{Name: "Antigravity ACP Server", Version: "1.6.4"}
	m.agentCaps = acp.AgentCapabilities{
		LoadSession: true,
		PromptCapabilities: acp.PromptCapabilities{
			Image:           true,
			Audio:           true,
			EmbeddedContext: true,
		},
		SessionCapabilities: acp.SessionCapabilities{
			Resume: map[string]any{},
			Fork:   map[string]any{},
			Close:  map[string]any{},
		},
	}
	// Add a custom dynamic ACP option to verify /config surfaces everything advertised
	m.cfg = append(m.cfg, acp.ConfigOption{
		ID:           "auto_review",
		Name:         "Auto Review",
		CurrentValue: "off",
		Options: []acp.ConfigChoice{
			{Value: "off", Name: "Off"},
			{Value: "on", Name: "On"},
		},
	})

	// Open via /config
	m.submit("/config")
	if !m.cfgModal.open {
		t.Fatal("expected /config to open config modal")
	}

	view := ansi.Strip(m.cfgModalView())
	for _, want := range []string{"Configuration", "Model", "Thinking Level", "Mode", "Auto Review", "Thinking traces", "Google AI Ultra", "image, audio, context"} {
		if !strings.Contains(view, want) {
			t.Fatalf("config modal missing %q:\n%s", want, view)
		}
	}

	// Press Enter on first item (Model) -> opens option picker with returnToConfig=true
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.optPick.open || m.cfgModal.open || !m.optPick.returnToConfig {
		t.Fatalf("expected Enter to open sub-picker with returnToConfig=true, got optPick=%v cfgModal=%v ret=%v", m.optPick.open, m.cfgModal.open, m.optPick.returnToConfig)
	}

	// Press Esc in sub-picker -> returns cleanly to /config modal
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.optPick.open || !m.cfgModal.open {
		t.Fatalf("expected Esc in sub-picker to return to /config modal, got optPick=%v cfgModal=%v", m.optPick.open, m.cfgModal.open)
	}

	// Move down to "Thinking traces" (last item) and toggle with Space
	items := m.configItems()
	m.cfgModal.sel = len(items) - 1
	m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if !m.showThinking {
		t.Fatal("expected Space on Thinking traces to toggle showThinking to true")
	}

	// Esc closes /config modal
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.cfgModal.open {
		t.Fatal("expected Esc to close /config modal")
	}
}
