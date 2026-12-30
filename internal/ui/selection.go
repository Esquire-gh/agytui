package ui

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	ansi "github.com/charmbracelet/x/ansi"
)

// Hookable clipboard and link-opener functions so tests can verify copy/paste
// and hyperlink clicks without mutating host OS state.
var (
	clipboardWrite   = copyToClipboard
	clipboardRead    = readSystemClipboard
	openExternalLink = defaultOpenExternalLink
)

type linkOpenErrMsg struct {
	label string
	err   error
}

func defaultOpenExternalLink(target string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", target)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	return cmd.Start()
}

// hyperlinkAt returns the OSC 8 hyperlink URL covering visual column col in an
// ANSI-styled line, or "" if no hyperlink covers that cell.
func hyperlinkAt(line string, col int) string {
	if col < 0 || !strings.Contains(line, "\x1b]8;") {
		return ""
	}
	var state byte
	curCol := 0
	activeURL := ""
	rest := line
	for len(rest) > 0 {
		seq, w, n, newState := ansi.DecodeSequence(rest, state, nil)
		state = newState
		rest = rest[n:]
		if w == 0 {
			if strings.HasPrefix(seq, "\x1b]8;") {
				activeURL = parseOSC8URL(seq)
			}
			continue
		}
		if col >= curCol && col < curCol+w {
			return activeURL
		}
		curCol += w
		if curCol > col {
			break
		}
	}
	return ""
}

func parseOSC8URL(seq string) string {
	body := strings.TrimPrefix(seq, "\x1b]8;")
	body = strings.TrimSuffix(body, "\x07")
	body = strings.TrimSuffix(body, "\x1b\\")
	idx := strings.IndexByte(body, ';')
	if idx < 0 {
		return ""
	}
	return strings.TrimSpace(body[idx+1:])
}

// resolveLinkTarget validates and normalizes an OSC 8 URL into a safe OS open
// target (http/https URL, decoded absolute local path from file://, or an
// existing file relative to cwd).
func resolveLinkTarget(rawURL, cwd string) (target, label string, ok bool) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return "", "", false
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", "", false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		lbl := u.Host
		if u.Path != "" && u.Path != "/" {
			lbl += u.Path
		}
		if lbl == "" {
			lbl = rawURL
		}
		return rawURL, truncateTo(lbl, 44), true
	case "file":
		p := u.Path
		if p == "" {
			return "", "", false
		}
		p = filepath.Clean(p)
		if !filepath.IsAbs(p) {
			return "", "", false
		}
		return p, filepath.Base(p), true
	case "":
		p := u.Path
		if p == "" || strings.HasPrefix(p, "-") {
			return "", "", false
		}
		full := p
		if !filepath.IsAbs(full) {
			if cwd == "" {
				return "", "", false
			}
			full = filepath.Join(cwd, full)
		}
		full = filepath.Clean(full)
		if _, err := os.Stat(full); err != nil {
			return "", "", false
		}
		return full, filepath.Base(full), true
	default:
		return "", "", false
	}
}

func (m *model) linkAtScreen(x, y int) string {
	bh := m.bodyHeight()
	if y < m.bodyTop || y >= m.bodyTop+bh {
		return ""
	}
	lineIdx := m.scroll + (y - m.bodyTop)
	if lineIdx < 0 || lineIdx >= len(m.lastLines) {
		return ""
	}
	return hyperlinkAt(m.lastLines[lineIdx], x)
}

func (m *model) openLinkAtScreen(x, y int) tea.Cmd {
	raw := m.linkAtScreen(x, y)
	if raw == "" {
		return nil
	}
	target, label, ok := resolveLinkTarget(raw, m.cwd)
	if !ok {
		return nil
	}
	opener := openExternalLink
	return tea.Batch(
		m.showToast("↗ opened "+label),
		func() tea.Msg {
			if err := opener(target); err != nil {
				return linkOpenErrMsg{label: label, err: err}
			}
			return nil
		},
	)
}

func readSystemClipboard() (string, error) {
	for _, spec := range [][]string{
		{"pbpaste"},
		{"wl-paste", "--no-newline"},
		{"xclip", "-selection", "clipboard", "-o"},
		{"xsel", "--clipboard", "--output"},
	} {
		if p, err := exec.LookPath(spec[0]); err == nil {
			out, err := exec.Command(p, spec[1:]...).Output()
			if err == nil {
				return string(out), nil
			}
		}
	}
	return "", fmt.Errorf("no clipboard utility found")
}

// ---------- transient footer toast ----------

type toastClearMsg struct{ seq int }

func (m *model) showToast(msg string) tea.Cmd {
	m.toast = msg
	m.toastSeq++
	seq := m.toastSeq
	return tea.Tick(2500*time.Millisecond, func(time.Time) tea.Msg {
		return toastClearMsg{seq: seq}
	})
}

func formatCopyToast(verb, text string) string {
	lines := strings.Count(text, "\n") + 1
	chars := len([]rune(text))
	if lines > 1 {
		return fmt.Sprintf("✓ %s %d lines (%d chars)", verb, lines, chars)
	}
	return fmt.Sprintf("✓ %s %d chars", verb, chars)
}

func (m *model) copyWithToast(text, verb string) tea.Cmd {
	if text == "" {
		return nil
	}
	_ = clipboardWrite(text)
	return tea.Batch(tea.SetClipboard(text), m.showToast(formatCopyToast(verb, text)))
}

// ---------- transcript text selection ----------

type transcriptSelection struct {
	active     bool
	dragging   bool
	moved      bool
	anchorLine int
	anchorCol  int
	endLine    int
	endCol     int

	lastClickAt time.Time
	lastClickX  int
	lastClickY  int
	clickCount  int
}

func (s *transcriptSelection) clear() {
	s.active = false
	s.dragging = false
	s.moved = false
}

func (s *transcriptSelection) hasRange() bool {
	return s.active
}

func (s *transcriptSelection) normalized() (sl, sc, el, ec int) {
	sl, sc, el, ec = s.anchorLine, s.anchorCol, s.endLine, s.endCol
	if sl > el || (sl == el && sc > ec) {
		sl, sc, el, ec = el, ec, sl, sc
	}
	return sl, sc, el, ec
}

func (s *transcriptSelection) recordClick(x, y int, now time.Time) int {
	if now.Sub(s.lastClickAt) <= 420*time.Millisecond && absInt(x-s.lastClickX) <= 1 && y == s.lastClickY {
		s.clickCount++
		if s.clickCount > 3 {
			s.clickCount = 1
		}
	} else {
		s.clickCount = 1
	}
	s.lastClickAt = now
	s.lastClickX = x
	s.lastClickY = y
	return s.clickCount
}

// highlightLine overlays the Night Owl selection highlight onto lineIdx if it
// intersects the active selection. Returns the ANSI-painted line at exact width.
func (s *transcriptSelection) highlightLine(lineIdx int, paintedLine string, width int) string {
	if !s.active || width <= 0 {
		return paintedLine
	}
	sl, sc, el, ec := s.normalized()
	if lineIdx < sl || lineIdx > el {
		return paintedLine
	}
	var c1, c2 int
	switch {
	case sl == el:
		c1, c2 = sc, ec
	case lineIdx == sl:
		c1, c2 = sc, width-1
	case lineIdx == el:
		c1, c2 = 0, ec
	default:
		c1, c2 = 0, width-1
	}
	if c1 < 0 {
		c1 = 0
	}
	if c2 >= width {
		c2 = width - 1
	}
	if c1 > c2 {
		return paintedLine
	}
	left := ansi.Cut(paintedLine, 0, c1)
	mid := ansi.Strip(ansi.Cut(paintedLine, c1, c2+1))
	right := ansi.Cut(paintedLine, c2+1, width)
	if right == "" {
		return left + stSelection.Render(mid)
	}
	return left + stSelection.Render(mid) + canvasBgSeq + right
}

// extract returns clean plain text for the active transcript selection.
func (s *transcriptSelection) extract(lines []string) string {
	if !s.active || len(lines) == 0 {
		return ""
	}
	sl, sc, el, ec := s.normalized()
	if sl < 0 {
		sl = 0
	}
	if el >= len(lines) {
		el = len(lines) - 1
	}
	if sl > el {
		return ""
	}

	if sl == el {
		plain := ansi.Strip(lines[sl])
		seg := ansi.Cut(plain, sc, ec+1)
		return strings.TrimRight(seg, " ")
	}

	var out []string
	for i := sl; i <= el; i++ {
		plain := ansi.Strip(lines[i])
		var seg string
		switch i {
		case sl:
			seg = ansi.Cut(plain, sc, ansi.StringWidth(plain))
		case el:
			seg = ansi.Cut(plain, 0, ec+1)
		default:
			seg = plain
		}
		seg = strings.TrimRight(seg, " ")
		// Strip user-card rail chrome when dragging across full lines.
		trimmedLeft := strings.TrimLeft(seg, " ")
		if strings.HasPrefix(trimmedLeft, "┃") {
			seg = strings.TrimLeft(strings.TrimPrefix(trimmedLeft, "┃"), " ")
		}
		out = append(out, seg)
	}

	// Dedent common leading spaces on multi-line blocks so copied code/prose
	// pastes cleanly without transcript margin indentation.
	minIndent := -1
	for _, l := range out {
		if strings.TrimSpace(l) == "" {
			continue
		}
		n := len(l) - len(strings.TrimLeft(l, " "))
		if minIndent < 0 || n < minIndent {
			minIndent = n
		}
	}
	if minIndent > 0 {
		for i, l := range out {
			if len(l) >= minIndent {
				out[i] = l[minIndent:]
			}
		}
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n")
}

// wordBoundsAt returns the inclusive visual column span [startCol, endCol] of
// the word at visual column col in plain.
func wordBoundsAt(plain string, col int) (int, int, bool) {
	runes := []rune(plain)
	if len(runes) == 0 {
		return 0, 0, false
	}
	// Build visual start/end column per rune.
	starts := make([]int, len(runes))
	ends := make([]int, len(runes))
	cur := 0
	for i, r := range runes {
		w := ansi.StringWidth(string(r))
		if w < 1 {
			w = 1
		}
		starts[i] = cur
		ends[i] = cur + w - 1
		cur += w
	}
	idx := -1
	for i := range runes {
		if col >= starts[i] && col <= ends[i] {
			idx = i
			break
		}
	}
	if idx < 0 {
		return 0, 0, false
	}
	isWord := func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' || r == '/'
	}
	if unicode.IsSpace(runes[idx]) {
		return 0, 0, false
	}
	if !isWord(runes[idx]) {
		return starts[idx], ends[idx], true
	}
	lo, hi := idx, idx
	for lo > 0 && isWord(runes[lo-1]) {
		lo--
	}
	for hi+1 < len(runes) && isWord(runes[hi+1]) {
		hi++
	}
	return starts[lo], ends[hi], true
}

// lineTextBounds returns the inclusive visual column span of trimmed text on a line.
func lineTextBounds(plain string) (int, int, bool) {
	trimmedRight := strings.TrimRight(plain, " ")
	if strings.TrimSpace(trimmedRight) == "" {
		return 0, 0, false
	}
	trimmedLeft := strings.TrimLeft(trimmedRight, " ")
	startCol := ansi.StringWidth(trimmedRight[:len(trimmedRight)-len(trimmedLeft)])
	// Skip user-card rail ┃ + its inner padding if triple-clicking a user message.
	if strings.HasPrefix(trimmedLeft, "┃") {
		rest := strings.TrimPrefix(trimmedLeft, "┃")
		afterRail := strings.TrimLeft(rest, " ")
		if afterRail != "" {
			startCol += 1 + ansi.StringWidth(rest[:len(rest)-len(afterRail)])
		}
	}
	endCol := ansi.StringWidth(trimmedRight) - 1
	if endCol < startCol {
		return 0, 0, false
	}
	return startCol, endCol, true
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// ---------- composer textarea hit-testing & multi-click ----------

// composerPrefixRows returns how many rows appear above the textarea inside
// composerView() (autocomplete palette/mentions + plan strip + queue strip + top spacer).
func (m *model) composerPrefixRows() int {
	outerPad, cardW, _ := m.composerGeometry()
	rows := 1 // blank canvas breathing row above the composer
	if pal := m.paletteView(outerPad, cardW); len(pal) > 0 {
		rows += len(pal)
	} else if men := m.mentionView(outerPad, cardW); len(men) > 0 {
		rows += len(men)
	}
	if ps := m.planStripView(outerPad, cardW); len(ps) > 0 {
		rows += len(ps)
	}
	if bs := m.bgStripView(outerPad, cardW); len(bs) > 0 {
		rows += len(bs)
	}
	if btws := m.btwStripView(outerPad, cardW); len(btws) > 0 {
		rows += len(btws)
	}
	if qs := m.queueStripView(outerPad, cardW); len(qs) > 0 {
		rows += len(qs)
	}
	if as := m.attachmentStripView(outerPad, cardW); len(as) > 0 {
		rows += len(as)
	}
	rows++ // top subtle spacing inside composer card
	return rows
}

// bgStripRow returns the screen Y row of the live background tasks strip if visible.
func (m *model) bgStripRow() (int, bool) {
	if !m.hasActiveBackground() {
		return 0, false
	}
	outerPad, cardW, _ := m.composerGeometry()
	y := m.headerHeight() + m.bodyHeight() + 1 // blank breathing row above composer
	if pal := m.paletteView(outerPad, cardW); len(pal) > 0 {
		y += len(pal)
	} else if men := m.mentionView(outerPad, cardW); len(men) > 0 {
		y += len(men)
	}
	if ps := m.planStripView(outerPad, cardW); len(ps) > 0 {
		y += len(ps)
	}
	return y, true
}

// btwStripRow returns the screen Y row of the minimized /btw strip if visible.
func (m *model) btwStripRow() (int, bool) {
	if m.btw.open || !m.btw.hasActivity() {
		return 0, false
	}
	outerPad, cardW, _ := m.composerGeometry()
	y := m.headerHeight() + m.bodyHeight() + 1 // blank breathing row above composer
	if pal := m.paletteView(outerPad, cardW); len(pal) > 0 {
		y += len(pal)
	} else if men := m.mentionView(outerPad, cardW); len(men) > 0 {
		y += len(men)
	}
	if ps := m.planStripView(outerPad, cardW); len(ps) > 0 {
		y += len(ps)
	}
	if bs := m.bgStripView(outerPad, cardW); len(bs) > 0 {
		y += len(bs)
	}
	return y, true
}

// queueStripRow returns the screen Y row of the queued-prompt strip if visible.
func (m *model) queueStripRow() (int, bool) {
	if len(m.queue) == 0 {
		return 0, false
	}
	outerPad, cardW, _ := m.composerGeometry()
	y := m.headerHeight() + m.bodyHeight() + 1 // blank breathing row above composer
	if pal := m.paletteView(outerPad, cardW); len(pal) > 0 {
		y += len(pal)
	} else if men := m.mentionView(outerPad, cardW); len(men) > 0 {
		y += len(men)
	}
	if ps := m.planStripView(outerPad, cardW); len(ps) > 0 {
		y += len(ps)
	}
	if bs := m.bgStripView(outerPad, cardW); len(bs) > 0 {
		y += len(bs)
	}
	if btws := m.btwStripView(outerPad, cardW); len(btws) > 0 {
		y += len(btws)
	}
	return y, true
}

// composerBoxBounds returns the screen-space bounds of the rendered textarea.
func (m *model) composerBoxBounds() (left, top, width, height int) {
	outerPad, _, textW := m.composerGeometry()
	bh := m.bodyHeight()
	compTop := m.headerHeight() + bh
	top = compTop + m.composerPrefixRows()
	left = outerPad + 2 // outerPad + "┃" (1) + " " (1)
	width = textW
	height = len(strings.Split(m.input.View(), "\n"))
	return left, top, width, height
}

func (m *model) pointInComposer(x, y int) (rx, ry int, inside bool) {
	left, top, width, height := m.composerBoxBounds()
	if y < top || y >= top+height {
		return 0, 0, false
	}
	// Accept clicks anywhere across the composer card row and clamp horizontally
	// so clicking on the padding left/right of the prompt focuses/places cleanly.
	rx = x - left
	if rx < 0 {
		rx = 0
	}
	if rx >= width {
		rx = max(width-1, 0)
	}
	return rx, y - top, true
}

// selectInputRange selects the logical buffer range [startPos, endPos] inside
// m.input by mapping logical positions back to textarea visual coordinates.
func selectInputRange(ta *textarea.Model, startPos, endPos textarea.Position) {
	w := ta.Width() + 4
	h := max(ta.Height(), 1)
	if w < 10 {
		w = 10
	}
	findVisual := func(target textarea.Position) (int, int, bool) {
		for y := 0; y < h; y++ {
			for x := 0; x <= w; x++ {
				p := ta.PositionAt(x, y)
				if p.Row == target.Row && p.Col == target.Col {
					return x, y, true
				}
			}
		}
		return 0, 0, false
	}
	sx, sy, ok1 := findVisual(startPos)
	ex, ey, ok2 := findVisual(endPos)
	if !ok1 || !ok2 {
		return
	}
	ta.BeginSelection(sx, sy)
	ta.ExtendSelection(ex, ey)
	ta.EndSelection()
}

func selectInputWordAt(ta *textarea.Model, rx, ry int) {
	pos := ta.PositionAt(rx, ry)
	lines := strings.Split(ta.Value(), "\n")
	if pos.Row < 0 || pos.Row >= len(lines) {
		return
	}
	runes := []rune(lines[pos.Row])
	if len(runes) == 0 {
		return
	}
	col := pos.Col
	if col >= len(runes) {
		col = len(runes) - 1
	}
	isWord := func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' || r == '/'
	}
	if unicode.IsSpace(runes[col]) {
		return
	}
	lo, hi := col, col+1
	if isWord(runes[col]) {
		for lo > 0 && isWord(runes[lo-1]) {
			lo--
		}
		for hi < len(runes) && isWord(runes[hi]) {
			hi++
		}
	}
	selectInputRange(ta, textarea.Position{Row: pos.Row, Col: lo}, textarea.Position{Row: pos.Row, Col: hi})
}

func selectInputLineAt(ta *textarea.Model, rx, ry int) {
	pos := ta.PositionAt(rx, ry)
	lines := strings.Split(ta.Value(), "\n")
	if pos.Row < 0 || pos.Row >= len(lines) {
		return
	}
	lineLen := len([]rune(lines[pos.Row]))
	if lineLen == 0 {
		return
	}
	selectInputRange(ta, textarea.Position{Row: pos.Row, Col: 0}, textarea.Position{Row: pos.Row, Col: lineLen})
}

// ---------- unified mouse handlers ----------

func (m *model) handleMouseClick(msg tea.MouseClickMsg) tea.Cmd {
	now := time.Now()

	// Modals own left-clicks when open.
	if m.hasModalOpen() {
		if msg.Button == tea.MouseLeft {
			return m.handleClick(msg.Y)
		}
		return nil
	}

	// 0. Click on the background tasks strip opens /tasks modal; click on the
	// queued-prompt strip force-sends the next queued prompt.
	if msg.Button == tea.MouseLeft {
		if bRow, ok := m.bgStripRow(); ok && msg.Y == bRow {
			return m.openTasksModal()
		}
		if btwRow, ok := m.btwStripRow(); ok && msg.Y == btwRow {
			return m.handleBtwCommand("")
		}
		if qRow, ok := m.queueStripRow(); ok && msg.Y == qRow {
			return m.forceSendQueue()
		}
	}

	// 1. Composer (input box) clicks
	if rx, ry, inComposer := m.pointInComposer(msg.X, msg.Y); inComposer {
		m.sel.clear()
		if m.focusMode {
			m.focusMode = false
			m.focusKey = ""
		}
		switch msg.Button {
		case tea.MouseLeft:
			clicks := m.inputClickCount(msg.X, msg.Y, now)
			switch clicks {
			case 2:
				m.inputDragging = false
				selectInputWordAt(&m.input, rx, ry)
			case 3:
				m.inputDragging = false
				selectInputLineAt(&m.input, rx, ry)
			default:
				m.input.BeginSelection(rx, ry)
				m.inputDragging = true
			}
			return nil
		case tea.MouseRight:
			if m.input.HasSelection() {
				return m.copyWithToast(m.input.SelectedText(), "copied")
			}
			return m.pasteFromClipboard()
		}
		return nil
	}

	// 2. Chat / transcript body clicks
	bh := m.bodyHeight()
	if msg.Y >= m.bodyTop && msg.Y < m.bodyTop+bh {
		m.input.ClearSelection()
		m.inputDragging = false

		lineIdx := m.scroll + (msg.Y - m.bodyTop)
		switch msg.Button {
		case tea.MouseLeft:
			if len(m.lastLines) == 0 || lineIdx < 0 || lineIdx >= len(m.lastLines) {
				m.sel.clear()
				return m.handleClick(msg.Y)
			}
			clicks := m.sel.recordClick(msg.X, msg.Y, now)
			plain := ansi.Strip(m.lastLines[lineIdx])
			switch clicks {
			case 2:
				if sc, ec, ok := wordBoundsAt(plain, msg.X); ok {
					m.sel.anchorLine, m.sel.anchorCol = lineIdx, sc
					m.sel.endLine, m.sel.endCol = lineIdx, ec
					m.sel.active = true
					m.sel.dragging = false
					m.sel.moved = true
					return m.copyWithToast(m.sel.extract(m.lastLines), "copied")
				}
				m.sel.clear()
				return nil
			case 3:
				if sc, ec, ok := lineTextBounds(plain); ok {
					m.sel.anchorLine, m.sel.anchorCol = lineIdx, sc
					m.sel.endLine, m.sel.endCol = lineIdx, ec
					m.sel.active = true
					m.sel.dragging = false
					m.sel.moved = true
					return m.copyWithToast(m.sel.extract(m.lastLines), "copied")
				}
				m.sel.clear()
				return nil
			default:
				m.sel.anchorLine = lineIdx
				m.sel.anchorCol = clampInt(msg.X, 0, max(m.width-1, 0))
				m.sel.endLine = m.sel.anchorLine
				m.sel.endCol = m.sel.anchorCol
				m.sel.dragging = true
				m.sel.moved = false
				m.sel.active = false
				return nil
			}

		case tea.MouseRight:
			if m.sel.hasRange() {
				if txt := m.sel.extract(m.lastLines); txt != "" {
					return m.copyWithToast(txt, "copied")
				}
			}
			if raw := m.linkAtScreen(msg.X, msg.Y); raw != "" {
				if target, _, ok := resolveLinkTarget(raw, m.cwd); ok {
					return m.copyWithToast(target, "copied")
				}
				return m.copyWithToast(raw, "copied")
			}
			// Copy clicked block text if available, otherwise last assistant response.
			if txt := m.blockTextAtScreenY(msg.Y); txt != "" {
				return m.copyWithToast(txt, "copied")
			}
			return m.copyLastResponse()
		}
	}

	return nil
}

func (m *model) handleMouseMotion(msg tea.MouseMotionMsg) tea.Cmd {
	if m.inputDragging {
		left, top, _, _ := m.composerBoxBounds()
		m.input.ExtendSelection(msg.X-left, msg.Y-top)
		return nil
	}
	if m.sel.dragging && len(m.lastLines) > 0 {
		bh := m.bodyHeight()
		var lineIdx int
		switch {
		case msg.Y < m.bodyTop:
			m.follow = false
			if m.scroll > 0 {
				m.scroll--
			}
			lineIdx = m.scroll
		case msg.Y >= m.bodyTop+bh:
			m.scroll++
			m.clampScrollBottom()
			lineIdx = min(m.scroll+bh-1, len(m.lastLines)-1)
		default:
			lineIdx = clampInt(m.scroll+(msg.Y-m.bodyTop), 0, len(m.lastLines)-1)
		}
		col := clampInt(msg.X, 0, max(m.width-1, 0))
		if lineIdx != m.sel.anchorLine || col != m.sel.anchorCol {
			m.sel.moved = true
			m.sel.active = true
		}
		m.sel.endLine = lineIdx
		m.sel.endCol = col
	}
	return nil
}

func (m *model) handleMouseRelease(msg tea.MouseReleaseMsg) tea.Cmd {
	if m.inputDragging {
		m.input.EndSelection()
		m.inputDragging = false
		return nil
	}
	if m.sel.dragging {
		m.sel.dragging = false
		if !m.sel.moved {
			m.sel.clear()
			if cmd := m.openLinkAtScreen(msg.X, msg.Y); cmd != nil {
				return cmd
			}
			return m.handleClick(msg.Y)
		}
		if m.sel.active {
			if txt := m.sel.extract(m.lastLines); txt != "" {
				return m.copyWithToast(txt, "copied")
			}
		}
	}
	return nil
}

func (m *model) inputClickCount(x, y int, now time.Time) int {
	if now.Sub(m.inClickAt) <= 420*time.Millisecond && absInt(x-m.inClickX) <= 1 && y == m.inClickY {
		m.inClicks++
		if m.inClicks > 3 {
			m.inClicks = 1
		}
	} else {
		m.inClicks = 1
	}
	m.inClickAt = now
	m.inClickX = x
	m.inClickY = y
	return m.inClicks
}

func (m *model) pasteFromClipboard() tea.Cmd {
	txt, err := clipboardRead()
	if err != nil || txt == "" {
		return nil
	}
	if m.input.HasSelection() {
		m.input.DeleteSelection()
	}
	normalized := strings.ReplaceAll(strings.ReplaceAll(txt, "\r\n", "\n"), "\r", "\n")
	m.input.InsertString(normalized)
	m.updateCompletions()
	return m.showToast(formatCopyToast("pasted", normalized))
}

func (m *model) blockTextAtScreenY(y int) string {
	idx := y - m.bodyTop
	if idx < 0 || idx >= len(m.screenKeys) {
		return ""
	}
	key := m.screenKeys[idx]
	if key == "" {
		return ""
	}
	for _, r := range m.rows() {
		if r.key == key && len(r.blocks) > 0 {
			b := r.blocks[0]
			if strings.TrimSpace(b.text) != "" {
				return strings.TrimSpace(b.text)
			}
		}
	}
	return ""
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
