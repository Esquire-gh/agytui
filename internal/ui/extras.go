package ui

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Esquire-gh/agytui/internal/acp"

	tea "charm.land/bubbletea/v2"
	ansi "github.com/charmbracelet/x/ansi"
)

// ---------- async messages ----------

type gitBranchMsg struct {
	branch string
}

type fileIndexMsg struct {
	files []string
}

type shellDoneMsg struct {
	id       string
	command  string
	output   string
	exitCode int
	err      error
	ended    time.Time
}

type editorDoneMsg struct {
	text string
	err  error
}

// ---------- git branch detection ----------

func gitBranchCmd(cwd string) tea.Cmd {
	if cwd == "" {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "git", "rev-parse", "--abbrev-ref", "HEAD")
		cmd.Dir = cwd
		out, err := cmd.Output()
		if err != nil {
			return gitBranchMsg{}
		}
		b := strings.TrimSpace(string(out))
		if b == "HEAD" {
			// Detached HEAD: show short SHA.
			shaCmd := exec.CommandContext(ctx, "git", "rev-parse", "--short", "HEAD")
			shaCmd.Dir = cwd
			sha, err2 := shaCmd.Output()
			if err2 == nil {
				b = strings.TrimSpace(string(sha))
			}
		}
		return gitBranchMsg{branch: b}
	}
}

// ---------- workspace @file mention index & popup ----------

var skipDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"vendor":       true,
	"dist":         true,
	"build":        true,
	".venv":        true,
	"venv":         true,
	"__pycache__":  true,
	".next":        true,
	".cache":       true,
	"target":       true,
	".idea":        true,
	".vscode":      true,
}

func indexFilesCmd(cwd string) tea.Cmd {
	if cwd == "" {
		return nil
	}
	return func() tea.Msg {
		const maxFiles = 1500
		var files []string
		_ = filepath.WalkDir(cwd, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if path != cwd && skipDirs[d.Name()] {
					return filepath.SkipDir
				}
				return nil
			}
			rel, err := filepath.Rel(cwd, path)
			if err != nil || rel == "." {
				return nil
			}
			files = append(files, filepath.ToSlash(rel))
			if len(files) >= maxFiles {
				return filepath.SkipAll
			}
			return nil
		})
		sort.Strings(files)
		return fileIndexMsg{files: files}
	}
}

// extractAtQuery finds an active @mention token immediately at the end of the
// composer text (only when it starts at position 0 or follows whitespace).
func extractAtQuery(v string) (query string, start int, ok bool) {
	if v == "" || strings.HasPrefix(v, "/") {
		return "", 0, false
	}
	// Find the last '@' on the last line.
	lastNL := strings.LastIndexByte(v, '\n')
	at := strings.LastIndexByte(v, '@')
	if at < 0 || at <= lastNL {
		return "", 0, false
	}
	if at > 0 {
		prev := v[at-1]
		if prev != ' ' && prev != '\t' && prev != '\n' {
			return "", 0, false
		}
	}
	tail := v[at+1:]
	if strings.ContainsAny(tail, " \t\n") {
		return "", 0, false
	}
	return tail, at, true
}

func (m *model) updateMentions() {
	q, start, ok := extractAtQuery(m.input.Value())
	if !ok {
		m.mentions = nil
		m.msel = 0
		m.mstart = 0
		return
	}
	m.mstart = start
	ql := strings.ToLower(q)

	var prefix, base, contains []string
	for _, f := range m.files {
		fl := strings.ToLower(f)
		bl := strings.ToLower(filepath.Base(f))
		switch {
		case ql == "":
			prefix = append(prefix, f)
		case strings.HasPrefix(bl, ql):
			base = append(base, f)
		case strings.HasPrefix(fl, ql):
			prefix = append(prefix, f)
		case strings.Contains(fl, ql) || fuzzySubseq(fl, ql):
			contains = append(contains, f)
		}
	}
	var all []string
	all = append(all, base...)
	all = append(all, prefix...)
	all = append(all, contains...)
	if len(all) > 8 {
		all = all[:8]
	}
	m.mentions = all
	if m.msel >= len(m.mentions) {
		m.msel = 0
	}
}

func fuzzySubseq(s, sub string) bool {
	if sub == "" {
		return true
	}
	j := 0
	for i := 0; i < len(s) && j < len(sub); i++ {
		if s[i] == sub[j] {
			j++
		}
	}
	return j == len(sub)
}

func (m *model) applyMention(addSpace bool) {
	if len(m.mentions) == 0 || m.msel < 0 || m.msel >= len(m.mentions) {
		return
	}
	picked := m.mentions[m.msel]
	v := m.input.Value()
	if m.mstart < 0 || m.mstart > len(v) {
		return
	}
	suffix := ""
	if addSpace {
		suffix = " "
	}
	m.input.SetValue(v[:m.mstart] + "@" + picked + suffix)
	m.input.MoveToEnd()
	m.mentions = nil
	m.msel = 0
}

func (m *model) mentionView(outerPad, cardW int) []string {
	if len(m.mentions) == 0 {
		return nil
	}
	w := m.width
	margin := strings.Repeat(" ", outerPad)
	rail := stRailDim.Render("┃")
	bodyW := max(cardW-1, 10)

	lo := 0
	maxShow := 6
	if m.msel >= maxShow {
		lo = m.msel - maxShow + 1
	}
	var out []string
	for i := lo; i < len(m.mentions) && len(out) < maxShow; i++ {
		path := m.mentions[i]
		if i == m.msel {
			left := " ❯ @" + truncateTo(path, max(bodyW-5, 8))
			row := left + strings.Repeat(" ", max(0, bodyW-ansi.StringWidth(left)))
			out = append(out, paintCanvas(margin+rail+stSelected.Render(truncateTo(row, bodyW)), w))
		} else {
			left := "   " + stPanelAccent.Render("@") + stPanelText.Render(truncateTo(path, max(bodyW-5, 8)))
			out = append(out, paintCanvas(margin+rail+paintPanel(left, bodyW), w))
		}
	}
	out = append(out, paintCanvas(margin+rail+paintPanel(stPanelRule.Render(strings.Repeat("─", bodyW)), bodyW), w))
	return out
}

// ---------- pinned live plan strip & prompt queue strip ----------

func (m *model) latestActivePlan() (done, total int, current string, ok bool) {
	for i := len(m.blocks) - 1; i >= 0; i-- {
		if m.blocks[i].kind != bkPlan {
			continue
		}
		entries := m.blocks[i].entries
		if len(entries) == 0 {
			return 0, 0, "", false
		}
		total = len(entries)
		var firstPending string
		for _, e := range entries {
			switch e.status {
			case "completed":
				done++
			case "in_progress":
				if current == "" {
					current = e.content
				}
			default:
				if firstPending == "" {
					firstPending = e.content
				}
			}
		}
		if done == total {
			return done, total, "", false
		}
		if current == "" {
			current = firstPending
		}
		return done, total, current, true
	}
	return 0, 0, "", false
}

// planStripView renders a compact 1-line pinned plan progress bar right above
// the composer while the agent has an active incomplete plan.
func (m *model) planStripView(outerPad, cardW int) []string {
	done, total, current, ok := m.latestActivePlan()
	if !ok {
		return nil
	}
	w := m.width
	margin := strings.Repeat(" ", outerPad)
	rail := stSecondary.Render("┃")
	bodyW := max(cardW-1, 10)

	badge := stPanelCyan.Bold(true).Render(fmt.Sprintf(" ☰ Plan %d/%d", done, total))
	step := ""
	if current != "" {
		room := max(bodyW-ansi.StringWidth(badge)-6, 8)
		step = stPanelFaint.Render(" · ") + stPanelAccent.Render(spin()+" ") + stPanelText.Render(truncateTo(current, room))
	}
	return []string{paintCanvas(margin+rail+paintPanel(badge+step, bodyW), w)}
}

// queueStripView renders queued follow-up prompts waiting for the active turn
// to finish (universal 2025-2026 coding agent pattern).
func (m *model) queueStripView(outerPad, cardW int) []string {
	if len(m.queue) == 0 {
		return nil
	}
	w := m.width
	margin := strings.Repeat(" ", outerPad)
	rail := stPurple.Render("┃")
	if m.forceSendQueued {
		rail = stYellow.Render("┃")
	}
	bodyW := max(cardW-1, 10)

	first := strings.ReplaceAll(strings.TrimSpace(m.queue[0].text), "\n", " ")
	if n := len(m.queue[0].images); n > 0 {
		imgTag := fmt.Sprintf("[🖼 %d]", n)
		if first == "" {
			first = imgTag
		} else {
			first = imgTag + " " + first
		}
	}
	tag := fmt.Sprintf(" ↳ Queued (%d): ", len(m.queue))
	tagStyle := stPanelPurple.Bold(true)
	hint := ""
	hintStyle := stPanelFaint
	if m.forceSendQueued {
		tag = fmt.Sprintf(" ↳ Sending next (%d): ", len(m.queue))
		tagStyle = stPanelYellow.Bold(true)
		if bodyW >= 44 {
			hint = " interrupting… "
			hintStyle = stPanelYellow
		}
	} else {
		switch {
		case bodyW >= 62:
			hint = " ^↵ send now · ↑ edit "
		case bodyW >= 46:
			hint = " ^↵ send · ↑ edit "
		}
	}
	room := max(bodyW-ansi.StringWidth(tag)-ansi.StringWidth(hint)-2, 8)
	left := tagStyle.Render(tag) + stPanelText.Render(truncateTo(first, room))
	var row string
	if hint != "" {
		row = spread(left, hintStyle.Render(hint), bodyW)
	} else {
		row = truncateTo(left, bodyW)
	}
	return []string{paintCanvas(margin+rail+paintPanel(row, bodyW), w)}
}

// ---------- inline !command local shell ----------

func (m *model) runLocalShell(cmdline string) tea.Cmd {
	cmdline = strings.TrimSpace(cmdline)
	if cmdline == "" {
		return nil
	}
	id := fmt.Sprintf("shell-%d", time.Now().UnixNano())
	b := &block{
		kind:        bkTool,
		id:          id,
		title:       "$ " + cmdline,
		toolName:    "shell",
		toolKind:    "execute",
		argsSummary: cmdline,
		status:      "in_progress",
		started:     time.Now(),
		expanded:    true,
	}
	m.blocks = append(m.blocks, b)
	m.follow = true
	cwd := m.cwd
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "/bin/sh", "-c", cmdline)
		cmd.Dir = cwd
		var buf bytes.Buffer
		cmd.Stdout = &buf
		cmd.Stderr = &buf
		err := cmd.Run()
		code := 0
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			} else {
				code = 1
			}
		}
		return shellDoneMsg{
			id:       id,
			command:  cmdline,
			output:   buf.String(),
			exitCode: code,
			err:      err,
			ended:    time.Now(),
		}
	}
}

func (m *model) applyShellDone(msg shellDoneMsg) {
	var b *block
	for i := len(m.blocks) - 1; i >= 0; i-- {
		if m.blocks[i].kind == bkTool && m.blocks[i].id == msg.id {
			b = m.blocks[i]
			break
		}
	}
	if b == nil {
		return
	}
	b.ended = msg.ended
	if msg.exitCode == 0 && msg.err == nil {
		b.status = "completed"
	} else {
		b.status = "failed"
		b.title = fmt.Sprintf("$ %s (exit %d)", msg.command, msg.exitCode)
	}
	out := strings.TrimRight(msg.output, "\n")
	if out != "" {
		lines := capLines(strings.Split(out, "\n"), 30)
		for _, l := range lines {
			b.detail = append(b.detail, detailLine{kind: "code", text: l})
		}
		if len(lines) > 12 && b.status == "completed" {
			b.expanded = false
		}
	} else if msg.err != nil {
		b.detail = append(b.detail, detailLine{kind: "code", text: msg.err.Error()})
	}
	m.follow = true
}

// ---------- external $EDITOR ----------

func (m *model) openExternalEditor() tea.Cmd {
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		editor = "vi"
	}
	tmp, err := os.CreateTemp("", "agytui-prompt-*.md")
	if err != nil {
		m.notice("cannot open editor: " + err.Error())
		return nil
	}
	path := tmp.Name()
	_, _ = tmp.WriteString(m.input.Value())
	_ = tmp.Close()

	parts := strings.Fields(editor)
	parts = append(parts, path)
	cmd := exec.Command(parts[0], parts[1:]...)
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		defer os.Remove(path)
		if err != nil {
			return editorDoneMsg{err: err}
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			return editorDoneMsg{err: rerr}
		}
		return editorDoneMsg{text: strings.TrimRight(string(b), "\n")}
	})
}

// ---------- clipboard copy (/copy, ctrl+y) ----------

func (m *model) copyLastResponse() tea.Cmd {
	var text string
	for i := len(m.blocks) - 1; i >= 0; i-- {
		if m.blocks[i].kind == bkText && strings.TrimSpace(m.blocks[i].text) != "" {
			text = strings.TrimSpace(m.blocks[i].text)
			break
		}
	}
	if text == "" {
		return m.showToast("no assistant response to copy yet")
	}
	return m.copyWithToast(text, "copied")
}

func copyToClipboard(text string) bool {
	// Try platform clipboard utilities first (macOS pbcopy, Linux wl-copy/xclip).
	for _, spec := range [][]string{
		{"pbcopy"},
		{"wl-copy"},
		{"xclip", "-selection", "clipboard"},
		{"xsel", "--clipboard", "--input"},
	} {
		if p, err := exec.LookPath(spec[0]); err == nil {
			cmd := exec.Command(p, spec[1:]...)
			cmd.Stdin = strings.NewReader(text)
			if err := cmd.Run(); err == nil {
				return true
			}
		}
	}
	// Fallback: OSC 52 escape sequence directly to /dev/tty if available.
	if tty, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0); err == nil {
		enc := base64.StdEncoding.EncodeToString([]byte(text))
		_, _ = fmt.Fprintf(tty, "\x1b]52;c;%s\x07", enc)
		_ = tty.Close()
		return true
	}
	return false
}

// ---------- tool argument & location formatting ----------

func summarizeToolArgs(u acp.Update, cwd string) string {
	m := u.InputMap()
	if len(m) == 0 {
		return ""
	}
	// Priority keys commonly sent by agy acp / Claude / Codex / ACP tools.
	for _, k := range []string{"command", "CommandLine", "cmd"} {
		if s := strVal(m[k]); s != "" {
			return singleLine(s, 96)
		}
	}
	for _, k := range []string{"path", "file_path", "filePath", "AbsolutePath", "TargetFile", "directory", "SearchPath", "DirectoryPath"} {
		if s := strVal(m[k]); s != "" {
			rel := relToCwd(s, cwd)
			if q := strVal(m["query"]); q != "" {
				return fmt.Sprintf("%q in %s", singleLine(q, 40), rel)
			}
			if q := strVal(m["Query"]); q != "" {
				return fmt.Sprintf("%q in %s", singleLine(q, 40), rel)
			}
			if p := strVal(m["pattern"]); p != "" {
				return fmt.Sprintf("%q in %s", singleLine(p, 40), rel)
			}
			return rel
		}
	}
	for _, k := range []string{"query", "Query", "pattern", "Pattern", "url", "Url"} {
		if s := strVal(m[k]); s != "" {
			return singleLine(s, 72)
		}
	}
	return ""
}

func shortLocations(locs []acp.ToolLocation, cwd string) []string {
	if len(locs) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, l := range locs {
		if l.Path == "" {
			continue
		}
		p := relToCwd(l.Path, cwd)
		if l.Line > 0 {
			p = fmt.Sprintf("%s:%d", p, l.Line)
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

func relToCwd(path, cwd string) string {
	if cwd != "" && filepath.IsAbs(path) {
		if rel, err := filepath.Rel(cwd, path); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(path)
}

func strVal(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func singleLine(s string, maxLen int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len([]rune(s)) > maxLen {
		return string([]rune(s)[:maxLen-1]) + "…"
	}
	return s
}
