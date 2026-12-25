package ui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	ansi "github.com/charmbracelet/x/ansi"
)

func sendKey(m *model, msg tea.KeyPressMsg) tea.Cmd {
	_, cmd := m.Update(msg)
	return cmd
}

func typeText(m *model, s string) {
	for _, r := range s {
		sendKey(m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func TestComposerMultilineShortcuts(t *testing.T) {
	cases := []struct {
		name string
		key  tea.KeyPressMsg
	}{
		{"shift+enter", tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift}},
		{"alt+enter", tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModAlt}},
		{"ctrl+j", tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newFakeModel()
			typeText(m, "first line")
			sendKey(m, tc.key)
			typeText(m, "second line")

			if got := m.input.Value(); got != "first line\nsecond line" {
				t.Fatalf("value = %q, want two lines", got)
			}
			if m.input.LineCount() != 2 {
				t.Fatalf("LineCount = %d, want 2", m.input.LineCount())
			}
			if m.input.Height() < 2 {
				t.Fatalf("Height = %d, want >= 2 after newline", m.input.Height())
			}
			view := m.View().Content
			assertWidth(t, view, m.width)
			if !strings.Contains(ansi.Strip(view), "2 lines · enter send") {
				t.Fatalf("composer metadata missing multiline indicator:\n%s", ansi.Strip(view))
			}
		})
	}
}

func TestComposerBackslashContinuation(t *testing.T) {
	m := newFakeModel()
	typeText(m, `echo hello\`)
	sendKey(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	typeText(m, "world")

	if got := m.input.Value(); got != "echo hello\nworld" {
		t.Fatalf("value = %q, want backslash continuation newline", got)
	}
	if m.busy {
		t.Fatal("backslash+enter submitted instead of inserting newline")
	}
}

func TestComposerPasteMultilineAndMaxHeightCap(t *testing.T) {
	m := newFakeModel()
	lines := make([]string, 14)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %02d", i+1)
	}
	// Mix CRLF and CR to verify normalization.
	raw := strings.Join(lines[:7], "\r\n") + "\r" + strings.Join(lines[7:], "\n")
	m.Update(tea.PasteMsg{Content: raw})

	if got := m.input.LineCount(); got != 14 {
		t.Fatalf("LineCount = %d, want all 14 pasted lines retained", got)
	}
	if got := m.input.Height(); got > maxComposerRows {
		t.Fatalf("Height = %d, want capped at %d", got, maxComposerRows)
	}
	if got := m.input.Height(); got != maxComposerRows {
		t.Fatalf("Height = %d, want grown to %d", got, maxComposerRows)
	}

	view := m.View().Content
	assertWidth(t, view, m.width)
	if got := len(strings.Split(view, "\n")); got != m.height {
		t.Fatalf("total screen rows = %d, want exact terminal height %d", got, m.height)
	}

	// Clearing via Esc shrinks composer back to 1 row.
	sendKey(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.input.Value() != "" || m.input.Height() != 1 {
		t.Fatalf("after esc: value=%q height=%d, want empty and height 1", m.input.Value(), m.input.Height())
	}
}

func TestComposerMultilineUpDownMovesCursorInsteadOfScrolling(t *testing.T) {
	m := streamingFixture()
	m.height = 24
	m.layout()
	// Make transcript taller than viewport so scrolling would move m.scroll.
	for i := 0; i < 20; i++ {
		m.blocks = append(m.blocks, &block{kind: bkNotice, text: fmt.Sprintf("row %d", i)})
	}
	m.View() // compute scroll at bottom
	startScroll := m.scroll

	// Paste 3 lines; cursor sits on line 2 (0-indexed).
	m.Update(tea.PasteMsg{Content: "alpha\nbeta\ngamma"})
	if m.input.Line() != 2 {
		t.Fatalf("cursor line = %d, want 2", m.input.Line())
	}

	// Pressing Up moves cursor to line 1 without hijacking scroll.
	sendKey(m, tea.KeyPressMsg{Code: tea.KeyUp})
	if m.input.Line() != 1 {
		t.Fatalf("cursor line after Up = %d, want 1", m.input.Line())
	}
	if m.scroll != startScroll || !m.follow {
		t.Fatalf("Up in multiline input scrolled transcript: scroll=%d (was %d) follow=%v", m.scroll, startScroll, m.follow)
	}

	// Pressing Down returns to line 2.
	sendKey(m, tea.KeyPressMsg{Code: tea.KeyDown})
	if m.input.Line() != 2 {
		t.Fatalf("cursor line after Down = %d, want 2", m.input.Line())
	}
}

func TestViewFillsExactHeightAndPaintsBackground(t *testing.T) {
	for _, tc := range []struct {
		name string
		m    *model
	}{
		{"splash", newFakeModel()},
		{"streaming", streamingFixture()},
		{"sessions", func() *model {
			m := newFakeModel()
			m.pick = picker{open: true, all: sampleSessions(m.cwd)}
			m.pickRefresh()
			return m
		}()},
		{"palette", func() *model {
			m := newFakeModel()
			typeText(m, "/s")
			return m
		}()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := tc.m.View()
			if v.BackgroundColor == nil {
				t.Fatal("View.BackgroundColor not set")
			}
			lines := strings.Split(v.Content, "\n")
			if len(lines) != tc.m.height {
				t.Fatalf("rendered %d lines, want exact height %d", len(lines), tc.m.height)
			}
			assertWidth(t, v.Content, tc.m.width)
			for i, l := range lines {
				if !strings.Contains(l, "48;2;") {
					t.Errorf("line %d lacks truecolor background paint: %q", i, l)
				}
			}
		})
	}
}
