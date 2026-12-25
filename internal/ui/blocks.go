package ui

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	glamouransi "charm.land/glamour/v2/ansi"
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

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }
func uintPtr(u uint) *uint    { return &u }

// opencodeMarkdownStyle maps glamour elements directly to OpenCode's dark theme
// tokens so markdown matches the surrounding TUI surfaces without harsh colours.
func opencodeMarkdownStyle() glamouransi.StyleConfig {
	return glamouransi.StyleConfig{
		Document: glamouransi.StyleBlock{
			StylePrimitive: glamouransi.StylePrimitive{
				BlockPrefix: "\n",
				BlockSuffix: "\n",
				Color:       strPtr("#eeeeee"),
			},
			Margin: uintPtr(2),
		},
		BlockQuote: glamouransi.StyleBlock{
			StylePrimitive: glamouransi.StylePrimitive{
				Color:  strPtr("#e5c07b"),
				Italic: boolPtr(true),
			},
			Indent:      uintPtr(1),
			IndentToken: strPtr("│ "),
		},
		List: glamouransi.StyleList{
			StyleBlock: glamouransi.StyleBlock{
				StylePrimitive: glamouransi.StylePrimitive{
					Color: strPtr("#eeeeee"),
				},
			},
			LevelIndent: 2,
		},
		Heading: glamouransi.StyleBlock{
			StylePrimitive: glamouransi.StylePrimitive{
				BlockSuffix: "\n",
				Color:       strPtr("#fab283"),
				Bold:        boolPtr(true),
			},
		},
		H1: glamouransi.StyleBlock{
			StylePrimitive: glamouransi.StylePrimitive{
				Prefix: "# ",
				Color:  strPtr("#fab283"),
				Bold:   boolPtr(true),
			},
		},
		H2: glamouransi.StyleBlock{
			StylePrimitive: glamouransi.StylePrimitive{
				Prefix: "## ",
				Color:  strPtr("#fab283"),
				Bold:   boolPtr(true),
			},
		},
		H3: glamouransi.StyleBlock{
			StylePrimitive: glamouransi.StylePrimitive{
				Prefix: "### ",
				Color:  strPtr("#ffc09f"),
				Bold:   boolPtr(true),
			},
		},
		H4: glamouransi.StyleBlock{
			StylePrimitive: glamouransi.StylePrimitive{
				Prefix: "#### ",
				Color:  strPtr("#eeeeee"),
				Bold:   boolPtr(true),
			},
		},
		H5: glamouransi.StyleBlock{
			StylePrimitive: glamouransi.StylePrimitive{
				Prefix: "##### ",
				Color:  strPtr("#808080"),
				Bold:   boolPtr(true),
			},
		},
		H6: glamouransi.StyleBlock{
			StylePrimitive: glamouransi.StylePrimitive{
				Prefix: "###### ",
				Color:  strPtr("#808080"),
			},
		},
		Strikethrough: glamouransi.StylePrimitive{
			CrossedOut: boolPtr(true),
			Color:      strPtr("#606060"),
		},
		Emph: glamouransi.StylePrimitive{
			Color:  strPtr("#e5c07b"),
			Italic: boolPtr(true),
		},
		Strong: glamouransi.StylePrimitive{
			Color: strPtr("#f5a742"),
			Bold:  boolPtr(true),
		},
		HorizontalRule: glamouransi.StylePrimitive{
			Color:  strPtr("#3c3c3c"),
			Format: "\n────────────────────────────────\n",
		},
		Item: glamouransi.StylePrimitive{
			BlockPrefix: "• ",
			Color:       strPtr("#fab283"),
		},
		Enumeration: glamouransi.StylePrimitive{
			BlockPrefix: ". ",
			Color:       strPtr("#56b6c2"),
		},
		Task: glamouransi.StyleTask{
			StylePrimitive: glamouransi.StylePrimitive{},
			Ticked:         "[✓] ",
			Unticked:       "[ ] ",
		},
		Link: glamouransi.StylePrimitive{
			Color:     strPtr("#5c9cf5"),
			Underline: boolPtr(true),
		},
		LinkText: glamouransi.StylePrimitive{
			Color: strPtr("#56b6c2"),
		},
		Image: glamouransi.StylePrimitive{
			Color:     strPtr("#5c9cf5"),
			Underline: boolPtr(true),
		},
		ImageText: glamouransi.StylePrimitive{
			Color:  strPtr("#56b6c2"),
			Format: "Image: {{.text}} →",
		},
		Code: glamouransi.StyleBlock{
			StylePrimitive: glamouransi.StylePrimitive{
				Prefix:          " ",
				Suffix:          " ",
				Color:           strPtr("#7fd88f"),
				BackgroundColor: strPtr("#141414"),
			},
		},
		CodeBlock: glamouransi.StyleCodeBlock{
			StyleBlock: glamouransi.StyleBlock{
				StylePrimitive: glamouransi.StylePrimitive{
					Color: strPtr("#eeeeee"),
				},
				Margin: uintPtr(2),
			},
			Chroma: &glamouransi.Chroma{
				Text:                glamouransi.StylePrimitive{Color: strPtr("#eeeeee")},
				Error:               glamouransi.StylePrimitive{Color: strPtr("#e06c75")},
				Comment:             glamouransi.StylePrimitive{Color: strPtr("#606060"), Italic: boolPtr(true)},
				CommentPreproc:      glamouransi.StylePrimitive{Color: strPtr("#9d7cd8")},
				Keyword:             glamouransi.StylePrimitive{Color: strPtr("#9d7cd8")},
				KeywordReserved:     glamouransi.StylePrimitive{Color: strPtr("#9d7cd8")},
				KeywordNamespace:    glamouransi.StylePrimitive{Color: strPtr("#e06c75")},
				KeywordType:         glamouransi.StylePrimitive{Color: strPtr("#e5c07b")},
				Operator:            glamouransi.StylePrimitive{Color: strPtr("#56b6c2")},
				Punctuation:         glamouransi.StylePrimitive{Color: strPtr("#808080")},
				Name:                glamouransi.StylePrimitive{Color: strPtr("#eeeeee")},
				NameBuiltin:         glamouransi.StylePrimitive{Color: strPtr("#fab283")},
				NameTag:             glamouransi.StylePrimitive{Color: strPtr("#e06c75")},
				NameAttribute:       glamouransi.StylePrimitive{Color: strPtr("#e5c07b")},
				NameClass:           glamouransi.StylePrimitive{Color: strPtr("#e5c07b")},
				NameConstant:        glamouransi.StylePrimitive{Color: strPtr("#f5a742")},
				NameDecorator:       glamouransi.StylePrimitive{Color: strPtr("#fab283")},
				NameFunction:        glamouransi.StylePrimitive{Color: strPtr("#5c9cf5")},
				LiteralNumber:       glamouransi.StylePrimitive{Color: strPtr("#f5a742")},
				LiteralString:       glamouransi.StylePrimitive{Color: strPtr("#7fd88f")},
				LiteralStringEscape: glamouransi.StylePrimitive{Color: strPtr("#56b6c2")},
				GenericDeleted:      glamouransi.StylePrimitive{Color: strPtr("#e06c75")},
				GenericEmph:         glamouransi.StylePrimitive{Italic: boolPtr(true)},
				GenericInserted:     glamouransi.StylePrimitive{Color: strPtr("#7fd88f")},
				GenericStrong:       glamouransi.StylePrimitive{Bold: boolPtr(true)},
				GenericSubheading:   glamouransi.StylePrimitive{Color: strPtr("#fab283")},
				Background:          glamouransi.StylePrimitive{BackgroundColor: strPtr("#141414")},
			},
		},
		Table: glamouransi.StyleTable{
			StyleBlock: glamouransi.StyleBlock{
				StylePrimitive: glamouransi.StylePrimitive{
					Color: strPtr("#eeeeee"),
				},
			},
			CenterSeparator: strPtr("┼"),
			ColumnSeparator: strPtr("│"),
			RowSeparator:    strPtr("─"),
		},
		DefinitionDescription: glamouransi.StylePrimitive{
			BlockPrefix: "\n🠶 ",
		},
	}
}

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
			glamour.WithStyles(opencodeMarkdownStyle()),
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

// renderUser draws the person's message as an OpenCode UserMessage card:
// subtle outer margin on the #0a0a0a canvas, warm #fab283 left rail, raised
// #1e1e1e fill, and breathing room around multiline text.
func (b *block) renderUser(width int) []string {
	margin := 2
	if width < 48 {
		margin = 1
	}
	if width < 32 {
		margin = 0
	}
	cardW := max(width-margin*2, 12)
	padX := 2
	if cardW < 28 {
		padX = 1
	}
	bodyW := max(cardW-1, 10) // cardW minus the 1-cell left rail
	inner := max(bodyW-padX*2, 6)

	lines := wrapText(b.text, inner)
	if len(lines) == 0 {
		lines = []string{""}
	}

	leftMargin := strings.Repeat(" ", margin)
	rail := stUserRail.Render("┃")
	padStr := strings.Repeat(" ", padX)

	makeRow := func(text string) string {
		content := padStr + text
		fill := max(0, bodyW-ansi.StringWidth(content))
		return leftMargin + rail + stUserText.Render(content+strings.Repeat(" ", fill))
	}

	out := make([]string, 0, len(lines)+2)
	if width >= 44 {
		out = append(out, makeRow(""))
	}
	for _, l := range lines {
		out = append(out, makeRow(l))
	}
	if width >= 44 {
		out = append(out, makeRow(""))
	}
	return out
}

var toolGlyph = map[string]string{
	"read":    "→",
	"search":  "✱",
	"edit":    "←",
	"write":   "←",
	"execute": "$",
	"fetch":   "%",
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
			meta = stToolMeta.Render(" · " + shortDur(b.ended.Sub(b.started)))
		}
	case "failed":
		glyph = stRed.Render("✗")
		titleStyle = stRed
	case "in_progress", "pending":
		glyph = stAccent.Render(spin())
		titleStyle = stToolLive
		if !b.started.IsZero() {
			meta = stToolMeta.Render(" · " + shortDur(time.Since(b.started)))
		}
	}
	if focused {
		titleStyle = stBoldText
	}

	tail := ""
	if b.hasBody() {
		if expanded {
			tail = stDisclose.Render("  ▾")
		} else {
			tail = "  " + styledDetailSummary(b.detail, b.kind)
		}
	}

	line := fitRow(glyph+" ", titleStyle.Render(b.title)+meta, tail, width)
	lines := []string{line}

	if expanded || b.status == "failed" {
		limit := -1
		if !expanded {
			limit = 3
		}
		lines = append(lines, b.detailLines(max(width-2, 12), limit)...)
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
		titleStyle = stBoldText
	}
	glyph := stPurple.Render("✻")

	head := "Thought"
	tail := ""
	if b.streaming {
		head = "Thinking"
		tail = stAccent.Render("  " + spin())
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
		boxW := max(width-4, 10)
		bar := stRule.Render("│")
		for _, l := range wrapText(t, max(boxW-2, 6)) {
			lines = append(lines, "  "+bar+paintPanel(" "+stPanelDim.Italic(true).Render(l), boxW))
		}
	}
	return lines
}

func (b *block) detailLines(width, limit int) []string {
	var out []string
	n := 0
	bar := stRule.Render("│")
	innerW := max(width-3, 8)
	for _, d := range b.detail {
		if limit >= 0 && n >= limit {
			rest := len(b.detail) - n
			if rest > 0 {
				out = append(out, "  "+bar+paintPanel(" "+stPanelFaint.Render(fmt.Sprintf("… %d more lines", rest)), innerW+1))
			}
			break
		}
		for _, l := range wrapText(d.text, max(innerW-1, 6)) {
			out = append(out, "  "+bar+styleDetailRow(d.kind, l, innerW+1))
			n++
		}
		if limit >= 0 && n >= limit {
			rest := len(b.detail) - n
			if rest > 0 {
				out = append(out, "  "+bar+paintPanel(" "+stPanelFaint.Render(fmt.Sprintf("… %d more lines", rest)), innerW+1))
			}
			break
		}
	}
	return out
}

func styleDetailRow(kind, s string, width int) string {
	text := " " + s
	if ansi.StringWidth(text) > width {
		text = ansi.Truncate(text, width, "…")
	}
	pad := max(0, width-ansi.StringWidth(text))
	padded := text + strings.Repeat(" ", pad)
	switch kind {
	case "add":
		return stDiffAdd.Render(padded)
	case "del":
		return stDiffDel.Render(padded)
	case "hdr":
		return stDiffHdr.Render(padded)
	case "code":
		return stCode.Render(padded)
	default:
		return stPanelDim.Render(padded)
	}
}

func (b *block) renderPlan(width int) []string {
	lines := []string{stSecondary.Bold(true).Render("☰ Plan")}
	for _, e := range b.entries {
		switch e.status {
		case "completed":
			lines = append(lines, "  "+stGreen.Render("✓ ")+stFaint.Strikethrough(true).Render(e.content))
		case "in_progress":
			lines = append(lines, "  "+stAccent.Render("◐ ")+stText.Render(e.content))
		default:
			lines = append(lines, "  "+stFaint.Render("○ ")+stDim.Render(e.content))
		}
	}
	return lines
}

func (b *block) renderNotice(width int) []string {
	return prefixLines(wrapText(b.text, max(width-2, 8)), stFaint.Render("· "), stFaint.Render("  "))
}

func (b *block) renderError(width int) []string {
	return prefixLines(wrapText(b.text, max(width-2, 8)), stRed.Bold(true).Render("! "), stRed.Render("  "))
}

// renderTurn is the OpenCode-style AssistantFooter receipt at the end of a turn.
func (b *block) renderTurn(width int) []string {
	parts := []string{}
	if b.agent != "" {
		parts = append(parts, stDim.Render(b.agent))
	}
	if b.model != "" {
		parts = append(parts, stFaint.Render(b.model))
	}
	if d := b.ended.Sub(b.started); d > 0 {
		parts = append(parts, stFaint.Render(shortDur(d)))
	}
	sep := stFaint.Render(" · ")
	return []string{stAccent.Render("▣ ") + strings.Join(parts, sep)}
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

func styledDetailSummary(detail []detailLine, kind blockKind) string {
	if kind == bkThought || len(detail) == 0 {
		return stDisclose.Render("▸")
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
		var parts []string
		if adds > 0 {
			parts = append(parts, stGreen.Render(fmt.Sprintf("+%d", adds)))
		}
		if dels > 0 {
			parts = append(parts, stRed.Render(fmt.Sprintf("−%d", dels)))
		}
		return stDisclose.Render("▸ ") + strings.Join(parts, " ")
	case other == 1:
		return stDisclose.Render("▸ 1 line")
	default:
		return stDisclose.Render(fmt.Sprintf("▸ %d lines", other))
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
