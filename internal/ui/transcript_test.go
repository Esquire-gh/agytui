package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestRowsFoldRunsOfTools(t *testing.T) {
	m := newFakeModel()
	m.blocks = []*block{
		{kind: bkUser, text: "do it"},
		{kind: bkText, text: "working on it"},
		{kind: bkTool, id: "1", toolKind: "read", status: "completed"},
		{kind: bkThought, text: "thinking about the file"},
		{kind: bkTool, id: "2", toolKind: "edit", status: "completed"},
		{kind: bkText, text: "done"},
	}
	rows := m.rows()
	got := []string{}
	for _, r := range rows {
		if r.group {
			got = append(got, "group:"+r.key)
			continue
		}
		got = append(got, r.key)
	}
	want := "b0,b1,group:g2,b5"
	if strings.Join(got, ",") != want {
		t.Fatalf("rows = %v, want %s", got, want)
	}
}

func TestGroupLabelCountsWork(t *testing.T) {
	done := time.Now()
	run := []*block{
		{kind: bkTool, toolKind: "read", status: "completed", ended: done},
		{kind: bkTool, toolKind: "read", status: "completed", ended: done},
		{kind: bkTool, toolKind: "search", status: "completed", ended: done},
	}
	label, active := groupLabel(run)
	if label != "Explored: 2 reads, 1 search" {
		t.Fatalf("label = %q", label)
	}
	if active {
		t.Fatal("finished run reported active")
	}

	run[2].status = "in_progress"
	label, active = groupLabel(run)
	if label != "Exploring: 2 reads, 1 search" || !active {
		t.Fatalf("label = %q active=%v", label, active)
	}
}

func TestGroupLabelForThoughtsOnly(t *testing.T) {
	run := []*block{
		{kind: bkThought, text: "I should read the file first. Then decide."},
		{kind: bkThought, text: "Second thought."},
	}
	label, _ := groupLabel(run)
	if !strings.HasPrefix(label, "Thought: I should read the file first.") {
		t.Fatalf("label = %q", label)
	}
	if !strings.Contains(label, "2 steps") {
		t.Fatalf("label missing step count: %q", label)
	}
}

func TestClickTogglesTheRowUnderIt(t *testing.T) {
	m := newFakeModel()
	m.blocks = []*block{
		{kind: bkUser, text: "go"},
		{kind: bkTool, id: "1", title: "Read a.go", toolKind: "read", status: "completed",
			started: time.Now(), ended: time.Now(),
			detail: []detailLine{{kind: "code", text: "line"}}},
	}
	m.width, m.height = 80, 24
	m.layout()
	m.bodyLines()

	// find the screen row of the tool card
	target := -1
	for i, k := range m.screenKeys {
		if k == "b1" {
			target = i
			break
		}
	}
	if target < 0 {
		t.Fatal("tool row not found on screen")
	}
	m.handleClick(m.bodyTop + target)
	if !m.blocks[1].expanded {
		t.Fatal("click did not expand the card")
	}
	m.handleClick(m.bodyTop + target)
	if m.blocks[1].expanded {
		t.Fatal("second click did not collapse the card")
	}
}

func TestFocusWalksRowsAndToggles(t *testing.T) {
	m := newFakeModel()
	m.blocks = []*block{
		{kind: bkTool, id: "1", title: "Read a.go", toolKind: "read", status: "completed",
			detail: []detailLine{{kind: "code", text: "line"}}},
		{kind: bkText, text: "then"},
		{kind: bkTool, id: "2", title: "Read b.go", toolKind: "read", status: "completed",
			detail: []detailLine{{kind: "code", text: "line"}}},
	}
	m.width, m.height = 80, 24
	m.layout()
	m.bodyLines()

	if len(m.focusable()) != 2 {
		t.Fatalf("focusable = %v", m.focusable())
	}
	m.focusKey = m.focusable()[0]
	m.moveFocus(1)
	if m.focusKey != m.focusable()[1] {
		t.Fatalf("focus did not move: %q", m.focusKey)
	}
}

func TestMarkdownFileAndWebLinksRenderAsOSC8Hyperlinks(t *testing.T) {
	md := strings.Join([]string{
		"- **Rendered HTML brief:** [1290 brief.html](file:///var/folders/tmp/brief.html)",
		"- **Design source:** [design.md](file:///Users/me/repo/design.md#L10-L20)",
		"- **Pull request:** [PR #1290](https://github.com/CampusCoreAI/campuscore/pull/1290)",
		"- Bare file URL: file:///Users/me/repo/mock.html.",
		"- Inline code untouched: `file:///Users/me/ignored.html`",
		"",
		"| Doc | Link |",
		"|---|---|",
		"| Brief | [table brief.html](file:///tmp/table-brief.html) |",
	}, "\n")

	rendered := markdown(md, 96)
	for _, want := range []string{
		"file:///var/folders/tmp/brief.html",
		"file:///Users/me/repo/design.md#L10-L20",
		"https://github.com/CampusCoreAI/campuscore/pull/1290",
		"file:///Users/me/repo/mock.html",
		"file:///tmp/table-brief.html",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("rendered markdown missing OSC 8 target %q:\n%q", want, rendered)
		}
	}
	if !strings.Contains(rendered, "\x1b]8;") {
		t.Fatalf("expected OSC 8 hyperlink escapes in rendered markdown:\n%q", rendered)
	}
	// Inline code must NOT have been wrapped in <...> or turned into an OSC 8 link.
	if strings.Contains(rendered, "<file:///Users/me/ignored.html>") || strings.Contains(rendered, ";file:///Users/me/ignored.html") {
		t.Fatalf("inline code file URL should not be linkified:\n%q", rendered)
	}
	// Visible plain text keeps clean labels without raw URL noise for [label](url).
	plain := ansi.Strip(rendered)
	if !strings.Contains(plain, "1290 brief.html") || strings.Contains(plain, "file:///var/folders/tmp/brief.html") {
		t.Fatalf("expected inline link label without raw URL clutter in plain text:\n%s", plain)
	}
	// Every rendered line with an OSC 8 open must also close it on the same line.
	for i, line := range strings.Split(rendered, "\n") {
		opens := strings.Count(line, "\x1b]8;id=")
		closes := strings.Count(line, "\x1b]8;;")
		if opens != closes {
			t.Fatalf("line %d has unbalanced OSC 8 links (opens=%d closes=%d): %q", i, opens, closes, line)
		}
	}
}

func TestClickAndRightClickHyperlinksInTranscript(t *testing.T) {
	origOpen := openExternalLink
	origWrite := clipboardWrite
	t.Cleanup(func() {
		openExternalLink = origOpen
		clipboardWrite = origWrite
	})

	var opened []string
	openExternalLink = func(target string) error {
		opened = append(opened, target)
		return nil
	}
	var copied string
	clipboardWrite = func(s string) bool {
		copied = s
		return true
	}

	dir := t.TempDir()
	htmlPath := filepath.Join(dir, "1290 brief.html")
	if err := os.WriteFile(htmlPath, []byte("<h1>Brief</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	mdPath := filepath.Join(dir, "design.md")
	if err := os.WriteFile(mdPath, []byte("# Design"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := newFakeModel()
	m.cwd = dir
	m.width, m.height = 100, 30
	m.blocks = []*block{
		{kind: bkUser, text: "give me links"},
		{kind: bkText, text: "- Brief: [1290 brief.html](file://" + strings.ReplaceAll(htmlPath, " ", "%20") + ")\n- Design: [design.md](file://" + mdPath + "#L12-L20)\n- Web: [Docs](https://example.com/docs)\n- Relative: [local design](design.md)"},
	}
	m.layout()
	m.bodyLines()

	findLabelPos := func(label string) (x, y int) {
		for li, line := range m.lastLines {
			plain := ansi.Strip(line)
			if byteIdx := strings.Index(plain, label); byteIdx >= 0 {
				col := ansi.StringWidth(plain[:byteIdx])
				return col + 1, m.bodyTop + (li - m.scroll)
			}
		}
		t.Fatalf("could not find %q in rendered lines", label)
		return 0, 0
	}

	// 1. Single left-click on file:// link opens decoded local path (with spaces).
	x, y := findLabelPos("1290 brief.html")
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	_, cmd := m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	if cmd == nil {
		t.Fatal("expected click on file:// link to return open cmd")
	}
	runCmdDeep(cmd)
	if len(opened) != 1 || opened[0] != htmlPath {
		t.Fatalf("opened = %+v, want [%q]", opened, htmlPath)
	}
	if !strings.Contains(m.toast, "opened 1290 brief.html") {
		t.Fatalf("unexpected open toast: %q", m.toast)
	}

	// 2. Single left-click on file://...#L12-L20 strips line fragment cleanly.
	x, y = findLabelPos("design.md")
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	_, cmd = m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	runCmdDeep(cmd)
	if len(opened) != 2 || opened[1] != mdPath {
		t.Fatalf("opened = %+v, want second entry %q", opened, mdPath)
	}

	// 3. Drag-selecting across a link copies text and MUST NOT open the link.
	x, y = findLabelPos("Docs")
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: x + 3, Y: y})
	m.Update(tea.MouseReleaseMsg{X: x + 3, Y: y, Button: tea.MouseLeft})
	if len(opened) != 2 {
		t.Fatalf("drag-select over link must not open it: opened=%+v", opened)
	}

	// 4. Right-click on link (with no selection) copies its resolved target URL/path.
	m.sel.clear()
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseRight})
	if copied != "https://example.com/docs" {
		t.Fatalf("right-click on link copied %q, want %q", copied, "https://example.com/docs")
	}

	// 5. Unsafe schemes are rejected by resolveLinkTarget.
	if _, _, ok := resolveLinkTarget("javascript:alert(1)", dir); ok {
		t.Fatal("javascript: scheme must be rejected")
	}
	if _, _, ok := resolveLinkTarget("conversation://abc-123", dir); ok {
		t.Fatal("conversation: scheme must be rejected")
	}
}

func runCmdDeep(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, c := range batch {
				runCmdDeep(c)
			}
		}
	case <-time.After(100 * time.Millisecond):
		// Skip long-lived timer cmds such as toastClearMsg.
	}
}
