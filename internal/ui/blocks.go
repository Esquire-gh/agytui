package ui

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	ansi "github.com/charmbracelet/x/ansi"
)

type blockKind int

const (
	bkUser blockKind = iota
	bkText
	bkThought
	bkTool
	bkPlan
	bkNotice
	bkError
	bkTurn
)

type detailLine struct {
	kind string // "", "add", "del", "hdr", "code"
	text string
}

type block struct {
	kind blockKind

	// text blocks
	text      string
	streaming bool
	expanded  bool

	// tool blocks
	id       string
	title    string
	toolKind string
	status   string
	started  time.Time
	ended    time.Time
	detail   []detailLine

	// plan blocks
	entries []*planEntry

	// turn receipt
	agent string
	model string

	// render cache for finished text
	cache      string
	cacheWidth int
	cacheLen   int
	cacheFinal bool
}

type planEntry struct {
	content  string
	status   string
	priority string
}

func (b *block) collapsible() bool {
	return b.kind == bkTool || b.kind == bkThought
}

func (b *block) hasBody() bool {
	if b.kind == bkThought {
		return strings.TrimSpace(b.text) != ""
	}
	return len(b.detail) > 0
}

// ---------- markdown ----------

var (
	rendCache = map[int]*glamour.TermRenderer{}
	linkRe    = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)
)

// simplifyLinks keeps link text and drops the URL, except for web links that
// point somewhere else than their own label.
func simplifyLinks(md string) string {
	return linkRe.ReplaceAllStringFunc(md, func(m string) string {
		sub := linkRe.FindStringSubmatch(m)
		text, url := sub[1], sub[2]
		if strings.HasPrefix(url, "http") && text != url {
			return text + " (" + url + ")"
		}
		return text
	})
}

func markdown(s string, width int) string {
	if width < 8 {
		width = 8
	}
	r, ok := rendCache[width]
	if !ok {
		var err error
		r, err = glamour.NewTermRenderer(
			glamour.WithStandardStyle("dark"),
			glamour.WithWordWrap(width),
		)
		if err != nil {
			return ansi.Wordwrap(s, width, " ")
		}
		rendCache[width] = r
	}
	out, err := r.Render(simplifyLinks(s))
	if err != nil {
		return ansi.Wordwrap(s, width, " ")
	}
	return trimBlankLines(out)
}

// trimBlankLines drops empty lines (and the padding glamour adds) at both ends.
func trimBlankLines(s string) string {
	lines := strings.Split(strings.Trim(strings.ReplaceAll(s, "\u00a0", " "), "\n"), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	isBlank := func(l string) bool {
		return strings.TrimSpace(ansi.Strip(l)) == ""
	}
	start, end := 0, len(lines)
	for start < end && isBlank(lines[start]) {
		start++
	}
	for end > start && isBlank(lines[end-1]) {
		end--
	}
	return strings.Join(lines[start:end], "\n")
}

// wrapText wraps each source line on its own, keeping its indentation, so
// multi-line notes, help text and diffs keep their shape.
func wrapText(s string, width int) []string {
	var out []string
	for _, ln := range strings.Split(s, "\n") {
		if strings.TrimSpace(ln) == "" {
			out = append(out, "")
			continue
		}
		trimmed := strings.TrimLeft(ln, " ")
		indent := ln[:len(ln)-len(trimmed)]
		room := max(width-len(indent), 4)
		if ansi.StringWidth(trimmed) <= room {
			out = append(out, indent+trimmed)
			continue
		}
		for _, w := range strings.Split(ansi.Wordwrap(trimmed, room, " "), "\n") {
			out = append(out, indent+w)
		}
	}
	return out
}

// ---------- individual rows ----------

// renderText is the assistant's markdown. Glamour brings its own 2-cell margin,
// which is why the caller does not indent it. It renders as markdown from the
// first chunk, so the layout does not reflow when the turn completes.
func (b *block) renderText(width int) []string {
	if !b.streaming && b.cache != "" && b.cacheWidth == width && b.cacheLen == len(b.text) && b.cacheFinal {
		return strings.Split(b.cache, "\n")
	}
	out := markdown(b.text, width)
	if !b.streaming {
		b.cache, b.cacheWidth, b.cacheLen, b.cacheFinal = out, width, len(b.text), true
	}
	return strings.Split(out, "\n")
}

// renderUser is the person's message: a rail, a raised fill, and padding.
func (b *block) renderUser(width int) []string {
	w := max(width, 12)
	inner := w - 5 // rail, then two padding cells each side
	lines := wrapText(b.text, inner)
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		pad := max(0, w-3-ansi.StringWidth(l))
		body := stUserText.Render("  " + l + strings.Repeat(" ", pad))
		out = append(out, stUserRail.Render("┃")+body)
	}
	return out
}

var toolGlyph = map[string]string{
	"read":    "◍",
	"search":  "✳",
	"edit":    "✎",
	"write":   "✎",
	"execute": "▸",
	"fetch":   "↯",
	"think":   "✻",
	"plan":    "☰",
	"delete":  "✕",
	"move":    "→",
	"default": "●",
	"switch":  "⇄",
}

func (b *block) renderTool(width int, expanded, focused bool) []string {
	g := toolGlyph[b.toolKind]
	if g == "" {
		g = toolGlyph["default"]
	}

	glyph := stAccent.Render(g)
	titleStyle := stToolTitle
	meta := ""
	switch b.status {
	case "completed":
		glyph = stGreen.Render("✓")
		titleStyle = stDim
		if !b.started.IsZero() && !b.ended.IsZero() {
			meta = stToolMeta.Render(" " + shortDur(b.ended.Sub(b.started)))
		}
	case "failed":
		glyph = stRed.Render("✗")
		titleStyle = stRed
	case "in_progress", "pending":
		glyph = stAccent.Render(spin())
		titleStyle = stToolLive
		if !b.started.IsZero() {
			meta = stToolMeta.Render(" " + shortDur(time.Since(b.started)))
		}
	}
	if focused {
		titleStyle = stText
	}

	tail := ""
	if b.hasBody() {
		if expanded {
			tail = stDisclose.Render("  ▾")
		} else {
			tail = stDisclose.Render("  ▸ " + detailSummary(b.detail, b.kind))
		}
	}

	line := fitRow(glyph+" ", titleStyle.Render(b.title)+meta, tail, width)
	lines := []string{line}

	if expanded || b.status == "failed" {
		limit := -1
		if !expanded {
			limit = 3
		}
		lines = append(lines, b.detailLines(width-2, limit)...)
	}
	return lines
}

func (b *block) renderThought(width int, expanded, focused bool) []string {
	t := strings.TrimSpace(b.text)
	if t == "" {
		return nil
	}
	titleStyle := stDim
	if b.streaming {
		titleStyle = stText
	}
	if focused {
		titleStyle = stText
	}
	glyph := stYellow.Render("✻")

	head := "Thought"
	tail := ""
	if b.streaming {
		head = " Thinking"
		tail = stDisclose.Render("  " + spin())
	} else {
		if s := thoughtTitle(t); s != "" {
			head += ": " + s
		}
		if expanded {
			tail = stDisclose.Render("  ▾")
		} else {
			tail = stDisclose.Render("  ▸")
		}
	}

	line := fitRow(glyph+" ", titleStyle.Render(head), tail, width)
	lines := []string{line}
	if expanded {
		for _, l := range wrapText(t, width-4) {
			lines = append(lines, stFaint.Italic(true).Render("  "+l))
		}
	}
	return lines
}

func (b *block) detailLines(width, limit int) []string {
	var out []string
	n := 0
	for _, d := range b.detail {
		if limit >= 0 && n >= limit {
			rest := len(b.detail) - n
			if rest > 0 {
				out = append(out, stToolMeta.Render(fmt.Sprintf("  … %d more lines", rest)))
			}
			break
		}
		for _, l := range wrapText(d.text, width-2) {
			out = append(out, "  "+styleDetail(d.kind, l))
			n++
		}
		if limit >= 0 && n >= limit {
			rest := len(b.detail) - (n)
			if rest > 0 {
				out = append(out, stToolMeta.Render(fmt.Sprintf("  … %d more lines", rest)))
			}
			break
		}
	}
	return out
}

func styleDetail(kind, s string) string {
	switch kind {
	case "add":
		return stDiffAdd.Render(s)
	case "del":
		return stDiffDel.Render(s)
	case "hdr":
		return stDiffHdr.Render(s)
	case "code":
		return stCode.Render(s)
	default:
		return stDim.Render(s)
	}
}

func (b *block) renderPlan(width int) []string {
	lines := []string{stBoldAcc.Render("Plan")}
	for _, e := range b.entries {
		switch e.status {
		case "completed":
			lines = append(lines, "  "+stGreen.Render("✔ ")+stFaint.Render(e.content))
		case "in_progress":
			lines = append(lines, "  "+stAccent.Render("◐ ")+stDim.Render(e.content))
		default:
			lines = append(lines, "  "+stFaint.Render("◻ ")+stFaint.Render(e.content))
		}
	}
	return lines
}

func (b *block) renderNotice(width int) []string {
	return prefixLines(wrapText(b.text, width), stFaint.Render("· "), stFaint.Render("  "))
}

func (b *block) renderError(width int) []string {
	return prefixLines(wrapText(b.text, width-2), stRed.Render("! "), stRed.Render("  "))
}

// renderTurn is the receipt at the end of a turn: who answered, how long it took.
func (b *block) renderTurn(width int) []string {
	parts := []string{}
	if b.agent != "" {
		parts = append(parts, b.agent)
	}
	if b.model != "" {
		parts = append(parts, b.model)
	}
	if d := b.ended.Sub(b.started); d > 0 {
		parts = append(parts, shortDur(d))
	}
	return []string{stFaint.Render(strings.Join(parts, " · "))}
}

// ---------- helpers ----------

// fitRow keeps the tail visible: it truncates the middle of a long line so the
// disclosure marker is never the thing that gets cut off.
func fitRow(head, body, tail string, width int) string {
	tailW := ansi.StringWidth(tail)
	headW := ansi.StringWidth(head)
	room := width - headW - tailW
	if room < 8 {
		return ansi.Truncate(head+body+tail, width, "…")
	}
	if ansi.StringWidth(body) > room {
		body = ansi.Truncate(body, room, "…")
	}
	return head + body + tail
}

func prefixLines(lines []string, first, rest string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		if i == 0 {
			out[i] = first + l
		} else {
			out[i] = rest + l
		}
	}
	return out
}

func shortDur(d time.Duration) string {
	switch {
	case d <= 0:
		return "0s"
	case d < time.Millisecond:
		return fmt.Sprintf("%dµs", d.Microseconds())
	case d < time.Second:
		return fmt.Sprintf("%dms", d.Milliseconds())
	case d < time.Minute:
		return fmt.Sprintf("%.1fs", d.Seconds())
	default:
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
}

func detailSummary(detail []detailLine, kind blockKind) string {
	if kind == bkThought {
		return ""
	}
	if len(detail) == 0 {
		return ""
	}
	adds, dels, other := 0, 0, 0
	for _, d := range detail {
		switch d.kind {
		case "add":
			adds++
		case "del":
			dels++
		case "hdr":
		default:
			other++
		}
	}
	switch {
	case adds > 0 || dels > 0:
		return fmt.Sprintf("+%d −%d", adds, dels)
	case other == 1:
		return "1 line"
	default:
		return fmt.Sprintf("%d lines", other)
	}
}

// thoughtTitle is the first clause of a reasoning block, for the collapsed row.
func thoughtTitle(s string) string {
	line := strings.TrimSpace(strings.SplitN(s, "\n", 2)[0])
	line = strings.TrimPrefix(line, "#")
	line = strings.TrimSpace(line)
	if i := strings.IndexAny(line, ".!?"); i > 12 && i < 70 {
		line = line[:i+1]
	}
	if len([]rune(line)) > 64 {
		line = string([]rune(line)[:63]) + "…"
	}
	return line
}

var spinFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func animationsOff() bool {
	return animOff
}

func spin() string {
	if animOff {
		return "⋯"
	}
	i := int(time.Now().UnixMilli()/80) % len(spinFrames)
	return spinFrames[i]
}

// shimmer paints a moving highlight across a short label.
func shimmer(s string, base, lit func(...string) string) string {
	if animOff {
		return base(s)
	}
	r := []rune(s)
	if len(r) == 0 {
		return ""
	}
	pos := int(time.Now().UnixMilli()/110) % (len(r) + 6)
	var sb strings.Builder
	for i, c := range r {
		if i >= pos-2 && i <= pos && c != ' ' {
			sb.WriteString(lit(string(c)))
		} else {
			sb.WriteString(base(string(c)))
		}
	}
	return sb.String()
}

// tickMsg drives the spinner and shimmer.
type tickMsg time.Time

func tick() tea.Cmd {
	return tea.Tick(80*time.Millisecond, func(t time.Time) tea.Msg { return tickMsg(t) })
}
