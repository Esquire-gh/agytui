package ui

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestOSC7577MatchesOfficialSpecVectors(t *testing.T) {
	const token = "dummy-token-replace-me"

	// Official spec example 1: Neovim without cwd
	got := formatOSC7577(74877, 1795543200, []string{"nvim", "-S", "/home/user/.local/state/nvim/sessions/8f2c1d.vim"}, "", token)
	want := "\x1b]7577;pid=74877:time=1795543200:argv=bnZpbQ==,LVM=,L2hvbWUvdXNlci8ubG9jYWwvc3RhdGUvbnZpbS9zZXNzaW9ucy84ZjJjMWQudmlt:mac=9dbb99bfb856749a87563839d7ce9062818d78cf25909db93f309e0cd3b1909b\x1b\\"
	if got != want {
		t.Fatalf("OSC 7577 argv mismatch:\ngot:  %q\nwant: %q", got, want)
	}

	// Official spec example 2: lazygit with cwd
	gotCwd := formatOSC7577(74877, 1795543200, []string{"lazygit"}, "/home/user/src/project", token)
	wantCwd := "\x1b]7577;pid=74877:time=1795543200:argv=bGF6eWdpdA==:cwd=L2hvbWUvdXNlci9zcmMvcHJvamVjdA==:mac=35cb909805c380336efd3689a125acc774a9dec8422a1d21492ebec06ca758e1\x1b\\"
	if gotCwd != wantCwd {
		t.Fatalf("OSC 7577 cwd mismatch:\ngot:  %q\nwant: %q", gotCwd, wantCwd)
	}

	// Official spec example 3: clear=1
	gotClr := formatOSC7577Clear(74877, 1795543200, token)
	wantClr := "\x1b]7577;pid=74877:time=1795543200:clear=1:mac=c30603369f98fef581a4098be889175b0c74f0641e49f8b25f4326cb38f97c93\x1b\\"
	if gotClr != wantClr {
		t.Fatalf("OSC 7577 clear mismatch:\ngot:  %q\nwant: %q", gotClr, wantClr)
	}
}

func TestOSC7501FormattingAndDeduplication(t *testing.T) {
	seq := formatOSC7501(termStatus{
		state: "blocked",
		kind:  "permission",
		app:   "antigravity",
		title: "Finish issue #1106 renaming work",
		msg:   "Allow running go test?",
	})
	wantTitle := "title=" + base64.StdEncoding.EncodeToString([]byte("Finish issue #1106 renaming work"))
	wantMsg := "msg=" + base64.StdEncoding.EncodeToString([]byte("Allow running go test?"))
	for _, want := range []string{"\x1b]7501;state=blocked:app=antigravity:kind=permission:", wantTitle, wantMsg, "\x07"} {
		if !strings.Contains(seq, want) {
			t.Fatalf("OSC 7501 missing %q in %q", want, seq)
		}
	}

	// Model deduplicates identical consecutive status reports.
	m := newFakeModel()
	m.title = "Finish issue #1106 renaming work"
	if cmd := m.reportStatus("working", "", ""); cmd == nil {
		t.Fatal("expected first working report to emit tea.Cmd")
	}
	if cmd := m.reportStatus("working", "", ""); cmd != nil {
		t.Fatal("expected duplicate working report to be suppressed")
	}
	if cmd := m.reportStatus("done", "", "All checks passed."); cmd == nil {
		t.Fatal("expected done transition to emit tea.Cmd")
	}
}

func TestFirstPlainLineStripsMarkdownAndCodeFences(t *testing.T) {
	md := "```go\nfmt.Println(\"hi\")\n```\n\n## **Summary** of `changes`\nSecond line."
	got := firstPlainLine(md, 120)
	if got != "Summary of changes" {
		t.Fatalf("firstPlainLine = %q, want %q", got, "Summary of changes")
	}
}

func TestWindowTitleMatchesSessionTitleWithoutAgytuiPrefix(t *testing.T) {
	m := newFakeModel()
	m.width, m.height = 100, 28
	m.title = "Finish issue #1106 renaming work"

	if got := m.View().WindowTitle; got != "Finish issue #1106 renaming work" {
		t.Fatalf("idle WindowTitle = %q, want %q", got, "Finish issue #1106 renaming work")
	}
	m.busy = true
	if got := m.View().WindowTitle; got != "● Finish issue #1106 renaming work" {
		t.Fatalf("busy WindowTitle = %q, want %q", got, "● Finish issue #1106 renaming work")
	}

	// Long titles must not be truncated with an ellipsis at 60 chars, or exact
	// title matching against Atuin Threads breaks.
	m.busy = false
	longTitle := "Investigate why long Antigravity session titles fail to match in Herdr Active Threads"
	m.title = longTitle
	if got := m.View().WindowTitle; got != longTitle {
		t.Fatalf("long WindowTitle = %q, want %q", got, longTitle)
	}
}
