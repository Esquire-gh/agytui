package ui

import (
	"fmt"
	"strconv"
	"strings"

	ansi "github.com/charmbracelet/x/ansi"
)

// A row is one addressable line group in the transcript: a single block, or a
// run of tool and thinking blocks folded into one summary, as OpenCode does at
// low verbosity.
type row struct {
	key    string
	kind   blockKind
	blocks []*block
	group  bool
}

type built struct {
	lines []string
	keys  []string
	focus []string
}

// rows folds consecutive tool and thinking blocks into one summarisable row.
func (m *model) rows() []row {
	var out []row
	for i := 0; i < len(m.blocks); {
		b := m.blocks[i]
		if !b.collapsible() {
			out = append(out, row{key: "b" + strconv.Itoa(i), kind: b.kind, blocks: []*block{b}})
			i++
			continue
		}
		j := i
		var run []*block
		for j < len(m.blocks) && m.blocks[j].collapsible() {
			run = append(run, m.blocks[j])
			j++
		}
		if len(run) == 1 {
			out = append(out, row{key: "b" + strconv.Itoa(i), kind: b.kind, blocks: run})
		} else {
			out = append(out, row{key: "g" + strconv.Itoa(i), kind: b.kind, blocks: run, group: true})
		}
		i = j
	}
	return out
}

func (m *model) expanded(key string, r row) bool {
	if r.group {
		return m.groups[key]
	}
	if len(r.blocks) == 1 {
		return r.blocks[0].expanded
	}
	return false
}

func (m *model) toggle(key string) {
	if key == "" {
		return
	}
	switch key[0] {
	case 'g':
		m.groups[key] = !m.groups[key]
	case 'b':
		i, err := strconv.Atoi(key[1:])
		if err != nil || i < 0 || i >= len(m.blocks) {
			return
		}
		m.blocks[i].expanded = !m.blocks[i].expanded
	}
}

func (m *model) toggleAll() {
	anyOpen := false
	for _, r := range m.rows() {
		if r.group {
			if m.groups[r.key] {
				anyOpen = true
			}
			continue
		}
		if r.blocks[0].expanded {
			anyOpen = true
		}
	}
	for _, r := range m.rows() {
		if r.group {
			m.groups[r.key] = !anyOpen
		} else {
			r.blocks[0].expanded = !anyOpen
		}
	}
}

// build turns the blocks into screen lines, recording which line belongs to
// which row so a click can toggle it, and which rows can take focus.
func (m *model) build(width int) built {
	var out built
	appendLines := func(key string, lines []string) {
		out.lines = append(out.lines, lines...)
		for range lines {
			out.keys = append(out.keys, key)
		}
	}

	first := true
	for _, r := range m.rows() {
		if !first {
			out.lines = append(out.lines, "")
			out.keys = append(out.keys, "")
		}
		first = false

		b := r.blocks[0]
		switch {
		case b.kind == bkUser:
			appendLines(r.key, b.renderUser(m.width))

		case b.kind == bkText:
			appendLines(r.key, b.renderText(width))

		case r.group:
			if b.collapsible() {
				out.focus = append(out.focus, r.key)
			}
			expanded := m.groups[r.key]
			lines := []string{m.gutter(r.key) + m.groupHead(r, width-2)}
			if expanded {
				for _, child := range r.blocks {
					key := m.childKey(child)
					out.focus = append(out.focus, key)
					cl := withGutter(m.collapsedRowLines(child, width-4, m.editing(key)), m.gutter(key)+"  ")
					lines = append(lines, cl...)
				}
			}
			appendLines(r.key, lines)

		case b.kind == bkTool:
			if b.hasBody() {
				out.focus = append(out.focus, r.key)
			}
			appendLines(r.key, withGutter(b.renderTool(width-2, b.expanded, m.editing(r.key)), m.gutter(r.key)))

		case b.kind == bkThought:
			out.focus = append(out.focus, r.key)
			appendLines(r.key, withGutter(b.renderThought(width-2, b.expanded, m.editing(r.key)), m.gutter(r.key)))

		case b.kind == bkPlan:
			appendLines(r.key, indentLines(b.renderPlan(width-2)))

		case b.kind == bkTurn:
			appendLines(r.key, indentLines(b.renderTurn(width-2)))

		case b.kind == bkError:
			appendLines(r.key, indentLines(b.renderError(width-2)))

		default:
			appendLines(r.key, indentLines(b.renderNotice(width-2)))
		}
	}
	return out
}

// editing reports whether a row currently owns focus.
func (m *model) editing(key string) bool { return m.focusKey != "" && m.focusKey == key }

func (m *model) gutter(key string) string {
	if m.editing(key) {
		return stFocus.Render("▌") + " "
	}
	return "  "
}

func (m *model) childKey(b *block) string {
	for i, cand := range m.blocks {
		if cand == b {
			return "b" + strconv.Itoa(i)
		}
	}
	return ""
}

// collapsedRowLines renders one child of an expanded group.
func (m *model) collapsedRowLines(b *block, width int, focused bool) []string {
	switch b.kind {
	case bkTool:
		return b.renderTool(width, b.expanded, focused)
	case bkThought:
		return b.renderThought(width, b.expanded, focused)
	}
	return nil
}

// withGutter puts the row gutter on the first line and a blank gutter on the rest.
func withGutter(lines []string, gutter string) []string {
	out := make([]string, len(lines))
	pad := strings.Repeat(" ", ansi.StringWidth(gutter))
	for i, l := range lines {
		if i == 0 {
			out[i] = gutter + l
			continue
		}
		out[i] = pad + l
	}
	return out
}

// groupHead summarises a run of tools and thoughts: a sentence about what
// happened, not a list of calls.
func (m *model) groupHead(r row, width int) string {
	expanded := m.groups[r.key]
	marker := "▸"
	if expanded {
		marker = "▾"
	}
	label, active := groupLabel(r.blocks)
	style := stDim
	if active {
		style = stText
	}
	if m.editing(r.key) {
		style = stBoldText
	}
	markStyle := stDisclose
	if active {
		markStyle = stAccent
	}
	head := markStyle.Render(marker) + " " + style.Render(label)
	if active {
		head += stAccent.Render("  " + spin())
	}
	return ansi.Truncate(head, width, "…")
}

// groupLabel counts the run by what it did, and says whether it is still going.
func groupLabel(run []*block) (string, bool) {
	counts := map[string]int{}
	thoughts := 0
	active := false
	var firstThought string
	for _, b := range run {
		if b.kind == bkThought {
			thoughts++
			if firstThought == "" {
				firstThought = thoughtTitle(b.text)
			}
			if b.streaming {
				active = true
			}
			continue
		}
		if b.status != "completed" && b.status != "failed" {
			active = true
		}
		counts[toolCategory(b)]++
	}
	if len(counts) == 0 {
		label := "Thought"
		if firstThought != "" {
			label += ": " + firstThought
		}
		if thoughts > 1 {
			label += fmt.Sprintf(" · %d steps", thoughts)
		}
		return label, active
	}

	var parts []string
	for _, cat := range []string{"read", "edit", "write", "command", "search", "fetch", "tool"} {
		n := counts[cat]
		if n == 0 {
			continue
		}
		name := cat
		switch cat {
		case "search":
			name = "search"
			if n > 1 {
				name = "searches"
			}
		default:
			if n > 1 {
				name = cat + "s"
			}
		}
		parts = append(parts, fmt.Sprintf("%d %s", n, name))
	}
	verb := "Explored"
	if active {
		verb = "Exploring"
	}
	return verb + ": " + strings.Join(parts, ", "), active
}

func toolCategory(b *block) string {
	switch strings.ToLower(b.toolKind) {
	case "read":
		return "read"
	case "edit":
		return "edit"
	case "write":
		return "write"
	case "execute":
		return "command"
	case "search":
		return "search"
	case "fetch":
		return "fetch"
	case "delete":
		return "delete"
	case "move":
		return "move"
	}
	return "tool"
}

func indentLines(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		if l == "" {
			out[i] = ""
			continue
		}
		out[i] = "  " + l
	}
	return out
}

// focusable returns the keys of collapsible rows, top to bottom.
func (m *model) focusable() []string { return m.focusKeys }

func (m *model) moveFocus(delta int) {
	keys := m.focusable()
	if len(keys) == 0 {
		m.focusKey = ""
		return
	}
	idx := -1
	for i, k := range keys {
		if k == m.focusKey {
			idx = i
			break
		}
	}
	if idx == -1 {
		if delta > 0 {
			idx = 0
		} else {
			idx = len(keys) - 1
		}
	} else {
		idx = (idx + delta + len(keys)) % len(keys)
	}
	m.focusKey = keys[idx]
}
