package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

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
		return m.blockExpanded(r.blocks[0])
	}
	return false
}

func (m *model) blockExpanded(b *block) bool {
	if b.kind == bkThought && m.showThinking {
		return !b.expanded // when showThinking is on, clicking toggles off
	}
	return b.expanded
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
	addGap := func() {
		if !first {
			out.lines = append(out.lines, "")
			out.keys = append(out.keys, "")
		}
		first = false
	}

	// Indent all non-question sections (thoughts, tools, answers, plans, receipts,
	// and inline activity) by 2 extra spaces so they sit cleanly inside the user
	// prompt rail and create clear visual hierarchy between questions and replies.
	replyPad := "  "
	replyShift := 2
	if m.width > 0 && m.width < 40 {
		replyPad = ""
		replyShift = 0
	}
	replyW := max(width-replyShift, 16)

	for _, r := range m.rows() {
		b := r.blocks[0]
		switch {
		case b.kind == bkUser:
			addGap()
			appendLines(r.key, b.renderUser(m.width))

		case b.kind == bkText:
			// Do not paint an empty streaming placeholder; the inline activity
			// indicator sits directly under the user's message or previous step
			// until real assistant text arrives.
			if strings.TrimSpace(b.text) == "" {
				continue
			}
			addGap()
			appendLines(r.key, padLines(b.renderText(replyW), replyPad))

		case r.group:
			addGap()
			if b.collapsible() {
				out.focus = append(out.focus, r.key)
			}
			expanded := m.groups[r.key]
			lines := []string{replyPad + m.gutter(r.key) + m.groupHead(r, max(replyW-2, 12))}
			if expanded {
				for _, child := range r.blocks {
					key := m.childKey(child)
					out.focus = append(out.focus, key)
					cl := withGutter(m.collapsedRowLines(child, max(replyW-4, 12), m.editing(key)), replyPad+m.gutter(key)+"  ")
					lines = append(lines, cl...)
				}
			} else if preview := groupActivePreview(r.blocks, max(replyW-4, 12)); len(preview) > 0 {
				lines = append(lines, padLines(preview, replyPad)...)
			}
			appendLines(r.key, lines)

		case b.kind == bkTool:
			addGap()
			if b.hasBody() {
				out.focus = append(out.focus, r.key)
			}
			appendLines(r.key, withGutter(b.renderTool(max(replyW-2, 12), b.expanded, m.editing(r.key)), replyPad+m.gutter(r.key)))

		case b.kind == bkThought:
			rendered := b.renderThought(max(replyW-2, 12), m.blockExpanded(b), m.editing(r.key))
			if len(rendered) == 0 {
				continue
			}
			addGap()
			out.focus = append(out.focus, r.key)
			appendLines(r.key, withGutter(rendered, replyPad+m.gutter(r.key)))

		case b.kind == bkPlan:
			rendered := b.renderPlan(max(replyW-2, 12))
			if len(rendered) == 0 {
				continue
			}
			addGap()
			appendLines(r.key, padLines(indentLines(rendered), replyPad))

		case b.kind == bkTurn:
			addGap()
			appendLines(r.key, padLines(indentLines(b.renderTurn(max(replyW-2, 12))), replyPad))

		case b.kind == bkError:
			addGap()
			appendLines(r.key, padLines(indentLines(b.renderError(max(replyW-2, 12))), replyPad))

		default:
			addGap()
			appendLines(r.key, padLines(indentLines(b.renderNotice(max(replyW-2, 12))), replyPad))
		}
	}

	// Inline working / thinking / background-task indicator directly beneath the
	// last visible item in the chat stream (user message, thought, tool step, or
	// mid-response text), including while waiting on background subagents/shells.
	if m.busy || m.attaching != "" || m.hasActiveBackground() {
		if len(out.lines) > 0 {
			out.lines = append(out.lines, "")
			out.keys = append(out.keys, "")
		}
		appendLines("", []string{replyPad + "  " + m.activityLine(max(replyW-2, 16))})
	}

	return out
}

// activePhase inspects the current session state and trailing transcript blocks
// to produce a clear, human-readable status for the inline indicator and window title.
func (m *model) activePhase() (phase, detail string, purple bool) {
	if m.attaching != "" {
		return "Opening session", shortID(m.attaching), false
	}
	if m.cancelling {
		return "Interrupting", "", false
	}
	activeBg := m.activeBackground()
	streamQuiet := len(activeBg) > 0 && !m.lastStreamAt.IsZero() && m.now().Sub(m.lastStreamAt) >= 2*time.Second
	// Walk backwards from the newest block in the current turn.
	if m.busy {
		for i := len(m.blocks) - 1; i >= 0; i-- {
			b := m.blocks[i]
			if b.kind == bkUser || b.kind == bkTurn {
				break
			}
			switch b.kind {
			case bkTool:
				if b.status == "in_progress" || b.status == "pending" {
					if streamQuiet && (strings.EqualFold(b.toolName, "schedule") || strings.EqualFold(b.toolName, "invoke_subagent")) {
						continue
					}
					verb := toolActiveVerb(b.toolKind)
					return verb, b.displayTitle(), false
				}
			case bkThought:
				if b.streaming && !streamQuiet {
					return "Thinking", thoughtTitle(b.text), true
				}
			case bkText:
				if b.streaming && strings.TrimSpace(b.text) != "" && !streamQuiet {
					return "Responding", "", false
				}
			}
		}
	}
	if len(activeBg) > 0 {
		subs, _ := bgCounts(activeBg)
		return "Waiting on " + formatBgSummary(activeBg), activeBg[0].label, subs > 0
	}
	return "Thinking", "", true
}

func toolActiveVerb(kind string) string {
	switch strings.ToLower(kind) {
	case "read":
		return "Reading"
	case "edit", "write":
		return "Editing"
	case "execute":
		return "Running"
	case "search":
		return "Searching"
	case "fetch":
		return "Fetching"
	case "delete":
		return "Deleting"
	case "move":
		return "Moving"
	default:
		return "Working"
	}
}

func (m *model) activityLine(width int) string {
	phase, detail, purple := m.activePhase()
	var elapsed time.Duration
	if !m.turnStart.IsZero() && m.busy {
		elapsed = time.Since(m.turnStart)
	} else if active := m.activeBackground(); len(active) > 0 && !active[0].started.IsZero() {
		elapsed = time.Since(active[0].started)
	}
	return renderActivity(phase, detail, elapsed, m.turnUsage, purple, width)
}

// groupActivePreview shows a compact 1-line live peek of the currently active
// tool or thought inside a collapsed group so progress is immediately visible.
func groupActivePreview(run []*block, width int) []string {
	for i := len(run) - 1; i >= 0; i-- {
		b := run[i]
		if b.kind == bkTool && (b.status == "in_progress" || b.status == "pending") {
			title := b.displayTitle()
			if b.argsSummary != "" && !strings.Contains(strings.ToLower(title), strings.ToLower(b.argsSummary)) {
				title += " " + b.argsSummary
			}
			line := "    " + stRule.Render("└") + " " + stAccent.Render(spin()) + " " + stDim.Render(truncateTo(title, max(width-6, 10)))
			return []string{line}
		}
		if b.kind == bkThought && b.streaming {
			tail := lastNonEmptyLine(b.text)
			if tail == "" {
				continue
			}
			line := "    " + stThoughtRail.Render("└") + " " + stThoughtMuted.Render(truncateTo(tail, max(width-6, 10)))
			return []string{line}
		}
	}
	return nil
}

func lastNonEmptyLine(s string) string {
	lines := strings.Split(s, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if t := strings.TrimSpace(lines[i]); t != "" {
			return t
		}
	}
	return ""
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
		return b.renderThought(width, m.blockExpanded(b), focused)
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
	} else if d := groupDuration(r.blocks); d >= 100*time.Millisecond {
		head += stToolMeta.Render(" · " + shortDur(d))
	}
	return ansi.Truncate(head, width, "…")
}

func groupDuration(run []*block) time.Duration {
	var first time.Time
	var last time.Time
	for _, b := range run {
		if !b.started.IsZero() && (first.IsZero() || b.started.Before(first)) {
			first = b.started
		}
		if !b.ended.IsZero() && b.ended.After(last) {
			last = b.ended
		}
	}
	if first.IsZero() || last.IsZero() || !last.After(first) {
		return 0
	}
	return last.Sub(first)
}

// groupLabel counts the run by what it did, and says whether it is still going.
func groupLabel(run []*block) (string, bool) {
	counts := map[string]int{}
	thoughts := 0
	active := false
	failed := 0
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
		if b.status == "failed" {
			failed++
		}
		counts[toolCategory(b)]++
	}
	if len(counts) == 0 {
		label := "Thought"
		if active {
			label = "Thinking"
		}
		if firstThought != "" {
			label += ": " + firstThought
		}
		if thoughts > 1 {
			label += fmt.Sprintf(" · %d steps", thoughts)
		}
		return label, active
	}

	var parts []string
	for _, cat := range []string{"read", "edit", "write", "command", "search", "fetch", "delete", "move", "tool"} {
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
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", failed))
	}
	verb := "Explored"
	if counts["edit"] > 0 || counts["write"] > 0 || counts["command"] > 0 {
		verb = "Worked"
	}
	if active {
		if verb == "Worked" {
			verb = "Working"
		} else {
			verb = "Exploring"
		}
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
	return padLines(lines, "  ")
}

func padLines(lines []string, prefix string) []string {
	if prefix == "" {
		return lines
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		if l == "" {
			out[i] = ""
			continue
		}
		out[i] = prefix + l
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
