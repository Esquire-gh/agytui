package ui

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Esquire-gh/agytui/internal/acp"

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
	kind string // "", "add", "del", "hdr", "code", "cmd", "loc"
	text string
}

type block struct {
	kind blockKind

	// text & thought blocks
	text      string
	images    []string // attached image badges for bkUser
	streaming bool
	expanded  bool

	// tool & thought timing/metadata
	id          string
	title       string
	toolName    string
	toolKind    string
	argsSummary string
	locations   []string
	status      string
	started     time.Time
	ended       time.Time
	detail      []detailLine
	hasContent  bool // true if structured content/diff arrived (vs rawOutput fallback)

	// plan blocks
	entries []*planEntry

	// turn receipt
	agent        string
	model        string
	usage        *acp.TurnUsage
	stopReason   string
	toolCount    int
	thoughtCount int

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
	return len(b.detail) > 0 || len(b.locations) > 0 || b.argsSummary != ""
}

// ---------- markdown ----------

var (
	rendCache      = map[int]*glamour.TermRenderer{}
	panelRendCache = map[int]*glamour.TermRenderer{}
	linkRe         = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)
)

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }
func uintPtr(u uint) *uint    { return &u }

// opencodeMarkdownStyle maps glamour elements directly to OpenCode's Night Owl
// theme tokens so markdown matches the surrounding TUI surfaces cleanly.
func opencodeMarkdownStyle() glamouransi.StyleConfig {
	return glamouransi.StyleConfig{
		Document: glamouransi.StyleBlock{
			StylePrimitive: glamouransi.StylePrimitive{
				BlockPrefix: "\n",
				BlockSuffix: "\n",
				Color:       strPtr("#d6deeb"),
			},
			Margin: uintPtr(2),
		},
		BlockQuote: glamouransi.StyleBlock{
			StylePrimitive: glamouransi.StylePrimitive{
				Color:  strPtr("#5f7e97"),
				Italic: boolPtr(true),
			},
			Indent:      uintPtr(1),
			IndentToken: strPtr("│ "),
		},
		List: glamouransi.StyleList{
			StyleBlock: glamouransi.StyleBlock{
				StylePrimitive: glamouransi.StylePrimitive{
					Color: strPtr("#d6deeb"),
				},
			},
			LevelIndent: 2,
		},
		Heading: glamouransi.StyleBlock{
			StylePrimitive: glamouransi.StylePrimitive{
				BlockSuffix: "\n",
				Color:       strPtr("#82aaff"),
				Bold:        boolPtr(true),
			},
		},
		H1: glamouransi.StyleBlock{
			StylePrimitive: glamouransi.StylePrimitive{
				Prefix: "# ",
				Color:  strPtr("#82aaff"),
				Bold:   boolPtr(true),
			},
		},
		H2: glamouransi.StyleBlock{
			StylePrimitive: glamouransi.StylePrimitive{
				Prefix: "## ",
				Color:  strPtr("#82aaff"),
				Bold:   boolPtr(true),
			},
		},
		H3: glamouransi.StyleBlock{
			StylePrimitive: glamouransi.StylePrimitive{
				Prefix: "### ",
				Color:  strPtr("#7fdbca"),
				Bold:   boolPtr(true),
			},
		},
		H4: glamouransi.StyleBlock{
			StylePrimitive: glamouransi.StylePrimitive{
				Prefix: "#### ",
				Color:  strPtr("#d6deeb"),
				Bold:   boolPtr(true),
			},
		},
		H5: glamouransi.StyleBlock{
			StylePrimitive: glamouransi.StylePrimitive{
				Prefix: "##### ",
				Color:  strPtr("#89a4bb"),
				Bold:   boolPtr(true),
			},
		},
		H6: glamouransi.StyleBlock{
			StylePrimitive: glamouransi.StylePrimitive{
				Prefix: "###### ",
				Color:  strPtr("#5f7e97"),
			},
		},
		Strikethrough: glamouransi.StylePrimitive{
			CrossedOut: boolPtr(true),
			Color:      strPtr("#5f7e97"),
		},
		Emph: glamouransi.StylePrimitive{
			Color:  strPtr("#c792ea"),
			Italic: boolPtr(true),
		},
		Strong: glamouransi.StylePrimitive{
			Color: strPtr("#ecc48d"),
			Bold:  boolPtr(true),
		},
		HorizontalRule: glamouransi.StylePrimitive{
			Color:  strPtr("#1d3b53"),
			Format: "\n────────────────────────────────\n",
		},
		Item: glamouransi.StylePrimitive{
			BlockPrefix: "• ",
			Color:       strPtr("#82aaff"),
		},
		Enumeration: glamouransi.StylePrimitive{
			BlockPrefix: ". ",
			Color:       strPtr("#7fdbca"),
		},
		Task: glamouransi.StyleTask{
			StylePrimitive: glamouransi.StylePrimitive{},
			Ticked:         "[✓] ",
			Unticked:       "[ ] ",
		},
		Link: glamouransi.StylePrimitive{
			Color:     strPtr("#7fdbca"),
			Underline: boolPtr(true),
		},
		LinkText: glamouransi.StylePrimitive{
			Color: strPtr("#82aaff"),
		},
		Image: glamouransi.StylePrimitive{
			Color:     strPtr("#7fdbca"),
			Underline: boolPtr(true),
		},
		ImageText: glamouransi.StylePrimitive{
			Color:  strPtr("#82aaff"),
			Format: "Image: {{.text}} →",
		},
		Code: glamouransi.StyleBlock{
			StylePrimitive: glamouransi.StylePrimitive{
				Prefix:          " ",
				Suffix:          " ",
				Color:           strPtr("#c5e478"),
				BackgroundColor: strPtr("#0b253a"),
			},
		},
		CodeBlock: glamouransi.StyleCodeBlock{
			StyleBlock: glamouransi.StyleBlock{
				StylePrimitive: glamouransi.StylePrimitive{
					Color: strPtr("#d6deeb"),
				},
				Margin: uintPtr(2),
			},
			Chroma: &glamouransi.Chroma{
				Text:                glamouransi.StylePrimitive{Color: strPtr("#d6deeb")},
				Error:               glamouransi.StylePrimitive{Color: strPtr("#ef5350")},
				Comment:             glamouransi.StylePrimitive{Color: strPtr("#637777"), Italic: boolPtr(true)},
				CommentPreproc:      glamouransi.StylePrimitive{Color: strPtr("#c792ea")},
				Keyword:             glamouransi.StylePrimitive{Color: strPtr("#c792ea")},
				KeywordReserved:     glamouransi.StylePrimitive{Color: strPtr("#c792ea")},
				KeywordNamespace:    glamouransi.StylePrimitive{Color: strPtr("#c792ea")},
				KeywordType:         glamouransi.StylePrimitive{Color: strPtr("#c5e478")},
				Operator:            glamouransi.StylePrimitive{Color: strPtr("#7fdbca")},
				Punctuation:         glamouransi.StylePrimitive{Color: strPtr("#d6deeb")},
				Name:                glamouransi.StylePrimitive{Color: strPtr("#d6deeb")},
				NameBuiltin:         glamouransi.StylePrimitive{Color: strPtr("#82aaff")},
				NameTag:             glamouransi.StylePrimitive{Color: strPtr("#7fdbca")},
				NameAttribute:       glamouransi.StylePrimitive{Color: strPtr("#c5e478")},
				NameClass:           glamouransi.StylePrimitive{Color: strPtr("#c5e478")},
				NameConstant:        glamouransi.StylePrimitive{Color: strPtr("#f78c6c")},
				NameDecorator:       glamouransi.StylePrimitive{Color: strPtr("#c792ea")},
				NameFunction:        glamouransi.StylePrimitive{Color: strPtr("#82aaff")},
				LiteralNumber:       glamouransi.StylePrimitive{Color: strPtr("#f78c6c")},
				LiteralString:       glamouransi.StylePrimitive{Color: strPtr("#ecc48d")},
				LiteralStringEscape: glamouransi.StylePrimitive{Color: strPtr("#7fdbca")},
				GenericDeleted:      glamouransi.StylePrimitive{Color: strPtr("#ef5350")},
				GenericEmph:         glamouransi.StylePrimitive{Italic: boolPtr(true)},
				GenericInserted:     glamouransi.StylePrimitive{Color: strPtr("#c5e478")},
				GenericStrong:       glamouransi.StylePrimitive{Bold: boolPtr(true)},
				GenericSubheading:   glamouransi.StylePrimitive{Color: strPtr("#82aaff")},
				Background:          glamouransi.StylePrimitive{BackgroundColor: strPtr("#0b253a")},
			},
		},
		Table: glamouransi.StyleTable{
			StyleBlock: glamouransi.StyleBlock{
				StylePrimitive: glamouransi.StylePrimitive{
					Color: strPtr("#d6deeb"),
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

// simplifyLinks strips markdown link syntax down to plain text for non-ANSI
// surfaces such as OSC 7501 status previews.
func simplifyLinks(md string) string {
	return linkRe.ReplaceAllStringFunc(md, func(m string) string {
		sub := linkRe.FindStringSubmatch(m)
		text, u := sub[1], sub[2]
		if strings.HasPrefix(u, "http") && text != u {
			return text + " (" + u + ")"
		}
		return text
	})
}

// linkifyBareFileURLs wraps bare file:// URLs outside fenced code blocks,
// inline code spans, angle-bracket autolinks, and markdown link destinations
// in <file://...> so glamour renders them as clickable OSC 8 hyperlinks.
func linkifyBareFileURLs(md string) string {
	if !strings.Contains(md, "file://") {
		return md
	}
	lines := strings.Split(md, "\n")
	inFence := false
	fenceChar := byte(0)
	for li, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			ch := trimmed[0]
			if !inFence {
				inFence = true
				fenceChar = ch
			} else if ch == fenceChar {
				inFence = false
				fenceChar = 0
			}
			continue
		}
		if inFence || !strings.Contains(line, "file://") {
			continue
		}
		lines[li] = linkifyBareFileURLsLine(line)
	}
	return strings.Join(lines, "\n")
}

func linkifyBareFileURLsLine(line string) string {
	var sb strings.Builder
	sb.Grow(len(line) + 16)
	i := 0
	for i < len(line) {
		// Skip inline backtick code spans verbatim.
		if line[i] == '`' {
			ticks := 1
			for i+ticks < len(line) && line[i+ticks] == '`' {
				ticks++
			}
			delim := line[i : i+ticks]
			end := strings.Index(line[i+ticks:], delim)
			if end >= 0 {
				sb.WriteString(line[i : i+ticks+end+ticks])
				i += ticks + end + ticks
				continue
			}
		}
		if strings.HasPrefix(line[i:], "file://") {
			var prev byte
			if i > 0 {
				prev = line[i-1]
			}
			if prev != '(' && prev != '<' && prev != '[' && prev != '"' && prev != '\'' {
				j := i + len("file://")
				for j < len(line) {
					c := line[j]
					if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == ')' || c == '>' || c == ']' || c == '"' || c == '\'' || c == '`' {
						break
					}
					j++
				}
				// Trim trailing sentence punctuation.
				for j > i+len("file://") {
					last := line[j-1]
					if last == '.' || last == ',' || last == ';' || last == ':' || last == '!' || last == '?' {
						j--
						continue
					}
					break
				}
				if j > i+len("file://") {
					sb.WriteByte('<')
					sb.WriteString(line[i:j])
					sb.WriteByte('>')
					i = j
					continue
				}
			}
		}
		sb.WriteByte(line[i])
		i++
	}
	return sb.String()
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
			glamour.WithHyperlinkMode(glamouransi.HyperlinkModeInline),
			glamour.WithInlineTableLinks(true),
		)
		if err != nil {
			return ansi.Wordwrap(s, width, " ")
		}
		rendCache[width] = r
	}
	out, err := r.Render(linkifyBareFileURLs(s))
	if err != nil {
		return ansi.Wordwrap(s, width, " ")
	}
	return trimBlankLines(out)
}

// opencodePanelMarkdownStyle adapts the Night Owl markdown theme for #0B253A
// panel surfaces (like the docked /btw drawer): zero document margin, raised
// #122E47 inline-code chips so they stay visible against the panel, and deep
// #011627 sunken code blocks.
func opencodePanelMarkdownStyle() glamouransi.StyleConfig {
	st := opencodeMarkdownStyle()
	st.Document.Margin = uintPtr(0)
	st.Code.BackgroundColor = strPtr("#122e47")
	st.CodeBlock.Margin = uintPtr(1)
	if st.CodeBlock.Chroma != nil {
		st.CodeBlock.Chroma.Background = glamouransi.StylePrimitive{BackgroundColor: strPtr("#011627")}
	}
	return st
}

func markdownOnPanel(s string, width int) string {
	if width < 8 {
		width = 8
	}
	r, ok := panelRendCache[width]
	if !ok {
		var err error
		r, err = glamour.NewTermRenderer(
			glamour.WithStyles(opencodePanelMarkdownStyle()),
			glamour.WithWordWrap(width),
			glamour.WithHyperlinkMode(glamouransi.HyperlinkModeInline),
			glamour.WithInlineTableLinks(true),
		)
		if err != nil {
			return ansi.Wordwrap(s, width, " ")
		}
		panelRendCache[width] = r
	}
	out, err := r.Render(linkifyBareFileURLs(s))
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
// subtle outer margin on the #011627 canvas, #82aaff left rail, raised
// #122e47 fill, and breathing room around multiline text.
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
	if len(lines) == 0 && len(b.images) == 0 {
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

	out := make([]string, 0, len(lines)+len(b.images)+3)
	if width >= 44 {
		out = append(out, makeRow(""))
	}
	if len(b.images) > 0 {
		badge := "🖼 " + strings.Join(b.images, "  ·  ")
		for _, bl := range wrapText(badge, inner) {
			content := padStr + bl
			fill := max(0, bodyW-ansi.StringWidth(content))
			out = append(out, leftMargin+rail+stPanelCyan.Background(colRaised).Render(content+strings.Repeat(" ", fill)))
		}
	}
	for _, l := range lines {
		if l == "" && len(lines) == 1 && len(b.images) > 0 {
			continue
		}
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

func (b *block) displayTitle() string {
	t := strings.TrimSpace(b.title)
	if t != "" {
		return t
	}
	if b.toolName != "" {
		return b.toolName
	}
	if b.toolKind != "" {
		return b.toolKind
	}
	return "tool"
}

func (b *block) renderTool(width int, expanded, focused bool) []string {
	g := toolGlyph[strings.ToLower(b.toolKind)]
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
			if d := b.ended.Sub(b.started); d >= 10*time.Millisecond {
				meta = stToolMeta.Render(" · " + shortDur(d))
			}
		}
	case "failed":
		glyph = stRed.Render("✗")
		titleStyle = stRed
		if !b.started.IsZero() && !b.ended.IsZero() {
			meta = stToolMeta.Render(" · " + shortDur(b.ended.Sub(b.started)))
		}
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

	// Build a crisp inline subtitle if argsSummary or first location adds context
	// not already visible in the title.
	title := b.displayTitle()
	sub := ""
	if b.argsSummary != "" && !strings.Contains(strings.ToLower(title), strings.ToLower(b.argsSummary)) {
		sub = " " + stFaint.Render(truncateTo(b.argsSummary, max(width/2, 16)))
	} else if len(b.locations) > 0 {
		loc := b.locations[0]
		if !strings.Contains(title, filepath.Base(strings.Split(loc, ":")[0])) {
			sub = " " + stLocPath.Render(loc)
		}
	}

	tail := ""
	if b.hasBody() {
		if expanded {
			tail = stDisclose.Render("  ▾")
		} else {
			tail = "  " + styledDetailSummary(b.detail, b.kind)
		}
	}

	line := fitRow(glyph+" ", titleStyle.Render(title)+sub+meta, tail, width)
	lines := []string{line}

	switch {
	case expanded || b.status == "failed":
		limit := -1
		if !expanded {
			limit = 4
		}
		lines = append(lines, b.toolBodyLines(max(width-2, 12), limit)...)
	case (b.status == "in_progress" || b.status == "pending") && len(b.detail) > 0:
		// While a tool is actively streaming output, show the latest 2 lines
		// right underneath so long commands/searches feel alive.
		lines = append(lines, b.liveTailLines(max(width-2, 12), 2)...)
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

	var head, meta, tail string
	if b.streaming {
		head = shimmer("Thinking", stPurple.Render, stPurpleLit.Render)
		if !b.started.IsZero() {
			if d := time.Since(b.started); d >= time.Second {
				meta = stToolMeta.Render(" · " + shortDur(d))
			}
		}
		if expanded {
			tail = stDisclose.Render("  ▾")
		} else {
			tail = stPurple.Render("  " + spin())
		}
	} else {
		head = titleStyle.Render("Thought")
		if s := thoughtTitle(t); s != "" {
			head = titleStyle.Render("Thought: " + s)
		}
		if !b.started.IsZero() && !b.ended.IsZero() {
			if d := b.ended.Sub(b.started); d >= 100*time.Millisecond {
				meta = stToolMeta.Render(" · " + shortDur(d))
			}
		}
		if expanded {
			tail = stDisclose.Render("  ▾")
		} else {
			tail = stDisclose.Render("  ▸")
		}
	}

	line := fitRow(glyph+" ", head+meta, tail, width)
	lines := []string{line}

	// Expanded thought: full wrapped prose with a soft purple rail on Night Owl panel.
	// Streaming collapsed thought: show a live 4-line tail preview so reasoning is legible
	// in real time without flooding the transcript.
	if expanded {
		boxW := max(width-4, 10)
		bar := stThoughtRail.Render("┃")
		for _, l := range wrapText(t, max(boxW-2, 6)) {
			lines = append(lines, "  "+bar+paintPanel(" "+stPanelDim.Italic(true).Render(l), boxW))
		}
	} else if b.streaming {
		innerW := max(width-5, 10)
		wrapped := wrapText(t, innerW)
		// Drop trailing blank lines for a crisp live tail.
		for len(wrapped) > 0 && strings.TrimSpace(wrapped[len(wrapped)-1]) == "" {
			wrapped = wrapped[:len(wrapped)-1]
		}
		const maxPreview = 4
		skipped := 0
		if len(wrapped) > maxPreview {
			skipped = len(wrapped) - maxPreview
			wrapped = wrapped[len(wrapped)-maxPreview:]
		}
		bar := stThoughtRail.Render("│")
		if skipped > 0 {
			lines = append(lines, "  "+bar+" "+stFaint.Italic(true).Render("…"))
		}
		for _, l := range wrapped {
			lines = append(lines, "  "+bar+" "+stThoughtMuted.Render(l))
		}
	}
	return lines
}

// toolBodyLines renders locations, args summary, and detail lines for an expanded tool.
func (b *block) toolBodyLines(width, limit int) []string {
	var items []detailLine
	if len(b.locations) > 0 {
		items = append(items, detailLine{kind: "loc", text: strings.Join(b.locations, "  ·  ")})
	}
	if b.argsSummary != "" && !b.hasDetailPrefix(b.argsSummary) {
		kind := "hdr"
		if strings.ToLower(b.toolKind) == "execute" {
			kind = "cmd"
		}
		items = append(items, detailLine{kind: kind, text: b.argsSummary})
	}
	items = append(items, b.detail...)
	return renderDetailItems(items, width, limit)
}

func (b *block) hasDetailPrefix(s string) bool {
	if len(b.detail) == 0 {
		return false
	}
	return strings.Contains(b.detail[0].text, s)
}

func (b *block) liveTailLines(width, maxLines int) []string {
	if len(b.detail) == 0 || maxLines <= 0 {
		return nil
	}
	start := max(0, len(b.detail)-maxLines)
	bar := stRule.Render("│")
	innerW := max(width-4, 8)
	var out []string
	for _, d := range b.detail[start:] {
		txt := truncateTo(strings.TrimSpace(d.text), innerW)
		if txt == "" {
			continue
		}
		out = append(out, "  "+bar+" "+stFaint.Render(txt))
	}
	return out
}

func (b *block) detailLines(width, limit int) []string {
	return renderDetailItems(b.detail, width, limit)
}

func renderDetailItems(items []detailLine, width, limit int) []string {
	var out []string
	n := 0
	bar := stRule.Render("│")
	innerW := max(width-3, 8)
	for _, d := range items {
		if limit >= 0 && n >= limit {
			rest := len(items) - n
			if rest > 0 {
				out = append(out, "  "+bar+paintPanel(" "+stPanelFaint.Render(fmt.Sprintf("… %d more lines", rest)), innerW+1))
			}
			break
		}
		for _, l := range wrapText(d.text, max(innerW-1, 6)) {
			out = append(out, "  "+bar+styleDetailRow(d.kind, l, innerW+1))
			n++
			if limit >= 0 && n >= limit {
				break
			}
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
	case "cmd":
		return stCmdLine.Render(padded)
	case "loc":
		return stPanelAccent.Render(padded)
	case "code":
		return stCode.Render(padded)
	default:
		return stPanelDim.Render(padded)
	}
}

func (b *block) renderPlan(width int) []string {
	if len(b.entries) == 0 {
		return nil
	}
	done := 0
	for _, e := range b.entries {
		if e.status == "completed" {
			done++
		}
	}
	pct := (done * 100) / len(b.entries)
	boxW := max(width-2, 16)
	bar := stSecondary.Render("┃")

	headerLeft := stPanelCyan.Bold(true).Render("☰ Plan")
	headerRight := stPanelFaint.Render(fmt.Sprintf("%d/%d · %d%% ", done, len(b.entries), pct))
	lines := []string{bar + paintPanel(" "+spread(headerLeft, headerRight, max(boxW-1, 10)), boxW)}

	innerW := max(boxW-5, 10)
	for _, e := range b.entries {
		var icon, text string
		switch e.status {
		case "completed":
			icon = stPanelGreen.Render("✓ ")
			text = stPanelFaint.Strikethrough(true).Render(truncateTo(e.content, innerW))
		case "in_progress":
			icon = stPanelAccent.Render(spin() + " ")
			text = stPanelBold.Render(truncateTo(e.content, innerW))
		default:
			icon = stPanelFaint.Render("○ ")
			text = stPanelDim.Render(truncateTo(e.content, innerW))
		}
		prio := ""
		if strings.EqualFold(e.priority, "high") && e.status != "completed" {
			prio = " " + stPanelYellow.Render("!")
		}
		lines = append(lines, bar+paintPanel("  "+icon+text+prio, boxW))
	}
	return lines
}

func (b *block) renderNotice(width int) []string {
	text := strings.TrimSpace(b.text)
	if text == "" {
		return nil
	}
	// Multi-line notices (/help, /context, etc.) render inside a subtle Night Owl
	// system panel so they are clearly distinct from assistant markdown prose.
	if strings.Contains(text, "\n") {
		boxW := max(width-2, 16)
		innerW := max(boxW-3, 10)
		bar := stFaint.Render("│")
		wrapped := wrapText(b.text, innerW)
		out := make([]string, 0, len(wrapped)+2)
		out = append(out, bar+paintPanel("", boxW))
		for _, l := range wrapped {
			out = append(out, bar+paintPanel("  "+stPanelDim.Render(l), boxW))
		}
		out = append(out, bar+paintPanel("", boxW))
		return out
	}

	// Single-line system notices (resumed session, config changes, etc.) render as
	// a subtle italic hairline divider so they never blend into assistant replies.
	maxTextW := max(width-10, 12)
	if ansi.StringWidth(text) <= maxTextW {
		lead := stRule.Render("──") + "  "
		body := stNoticeText.Render(text)
		used := 4 + ansi.StringWidth(text)
		trailN := width - used - 2
		if trailN > 2 {
			return []string{lead + body + "  " + stRule.Render(strings.Repeat("─", trailN))}
		}
		return []string{lead + body}
	}

	wrapped := wrapText(text, max(width-2, 8))
	out := make([]string, 0, len(wrapped))
	for _, l := range wrapped {
		out = append(out, stRule.Render("│ ")+stNoticeText.Render(l))
	}
	return out
}

func (b *block) renderError(width int) []string {
	return prefixLines(wrapText(b.text, max(width-2, 8)), stRed.Bold(true).Render("! "), stRed.Render("  "))
}

// renderTurn is the OpenCode-style AssistantFooter receipt at the end of a turn,
// enriched with Antigravity turn token usage and stop reason when reported.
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
	if b.toolCount > 0 {
		parts = append(parts, stFaint.Render(fmt.Sprintf("%d %s", b.toolCount, plural(b.toolCount, "step", "steps"))))
	}
	if b.usage != nil && !b.usage.Empty() {
		var uParts []string
		if b.usage.InputTokens > 0 || b.usage.OutputTokens > 0 {
			uParts = append(uParts, fmt.Sprintf("↑%s ↓%s", fmtTokens(b.usage.InputTokens), fmtTokens(b.usage.OutputTokens)))
		}
		if b.usage.ThoughtTokens > 0 {
			uParts = append(uParts, "✻"+fmtTokens(b.usage.ThoughtTokens))
		}
		if b.usage.CachedReadTokens > 0 && b.usage.InputTokens > 0 {
			if pct := (b.usage.CachedReadTokens * 100) / b.usage.InputTokens; pct > 0 {
				uParts = append(uParts, fmt.Sprintf("%d%% cached", min(pct, 100)))
			}
		}
		if len(uParts) > 0 {
			parts = append(parts, stFaint.Render(strings.Join(uParts, " · ")))
		}
	}
	if b.stopReason != "" && b.stopReason != "end_turn" {
		badge := stYellow.Render(b.stopReason)
		if b.stopReason == "cancelled" {
			badge = stFaint.Render("interrupted")
		}
		parts = append(parts, badge)
	}
	sep := stFaint.Render(" · ")
	line := stAccent.Render("▣ ") + strings.Join(parts, sep)
	return []string{ansi.Truncate(line, width, "…")}
}

// renderActivity renders the inline working / thinking status row directly in
// the transcript stream beneath the latest item.
func renderActivity(phase, detail string, elapsed time.Duration, usage *acp.TurnUsage, purple bool, width int) string {
	dot := stActivityDot.Render(spin())
	label := shimmer(phase, stAccent.Render, stActivityLit.Render)
	if purple {
		dot = stPurple.Render(spin())
		label = shimmer(phase, stPurple.Render, stPurpleLit.Render)
	}

	var meta []string
	if detail != "" && width >= 44 {
		meta = append(meta, stDim.Render(truncateTo(detail, max(width/3, 14))))
	}
	if elapsed >= 100*time.Millisecond {
		meta = append(meta, stFaint.Render(shortDur(elapsed)))
	}
	if usage != nil && !usage.Empty() && width >= 62 {
		if usage.ThoughtTokens > 0 {
			meta = append(meta, stPurple.Render("✻"+fmtTokens(usage.ThoughtTokens)))
		}
		if usage.OutputTokens > 0 {
			meta = append(meta, stFaint.Render("↓"+fmtTokens(usage.OutputTokens)))
		}
	}

	sep := stFaint.Render(" · ")
	left := dot + " " + label
	if len(meta) > 0 {
		left += sep + strings.Join(meta, sep)
	}

	hint := ""
	if width >= 54 {
		hint = stFaint.Render("  esc to stop")
	}
	if ansi.StringWidth(left)+ansi.StringWidth(hint) > width {
		hint = ""
	}
	return ansi.Truncate(left+hint, width, "…")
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
