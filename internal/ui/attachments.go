package ui

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	tea "charm.land/bubbletea/v2"
	ansi "github.com/charmbracelet/x/ansi"
)

const maxImageBytes = 20 * 1024 * 1024 // 20 MB per image

type imageAttachment struct {
	name     string
	mimeType string
	data     []byte
}

func (a imageAttachment) label() string {
	return fmt.Sprintf("%s (%s)", a.name, fmtBytes(len(a.data)))
}

func (a imageAttachment) toPromptBlock() map[string]any {
	return map[string]any{
		"type":     "image",
		"data":     base64.StdEncoding.EncodeToString(a.data),
		"mimeType": a.mimeType,
	}
}

type queuedPrompt struct {
	text   string
	images []imageAttachment
}

// Hookable clipboard image reader so unit tests can exercise screenshot paste
// without touching the host clipboard.
var clipboardReadImage = readSystemClipboardImage

func fmtBytes(n int) string {
	switch {
	case n >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%d KB", (n+512)/1024)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// ---------- clipboard image reading (macOS & Linux) ----------

func readSystemClipboardImage() ([]byte, string, error) {
	if runtime.GOOS == "darwin" {
		return readMacClipboardImage()
	}
	return readLinuxClipboardImage()
}

func readMacClipboardImage() ([]byte, string, error) {
	// Fast path: pngpaste if installed.
	if p, err := exec.LookPath("pngpaste"); err == nil {
		var out bytes.Buffer
		cmd := exec.Command(p, "-")
		cmd.Stdout = &out
		if err := cmd.Run(); err == nil && out.Len() > 8 {
			return out.Bytes(), "image/png", nil
		}
	}

	// Zero-dependency macOS fallback via osascript + sips.
	infoOut, err := exec.Command("osascript", "-e", "clipboard info").Output()
	if err != nil {
		return nil, "", err
	}
	info := string(infoOut)
	var kind, ext, mime string
	switch {
	case strings.Contains(info, "«class PNGf»"):
		kind, ext, mime = "«class PNGf»", ".png", "image/png"
	case strings.Contains(info, "JPEG picture"):
		kind, ext, mime = "JPEG picture", ".jpg", "image/jpeg"
	case strings.Contains(info, "TIFF picture"):
		kind, ext, mime = "TIFF picture", ".tiff", "image/tiff"
	default:
		return nil, "", fmt.Errorf("no image in clipboard")
	}

	tmp, err := os.CreateTemp("", "agytui-clip-*"+ext)
	if err != nil {
		return nil, "", err
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(tmpPath)

	script := fmt.Sprintf(
		`set f to open for access POSIX file %q with write permission
set eof of f to 0
write (the clipboard as %s) to f
close access f`,
		tmpPath, kind,
	)
	if err := exec.Command("osascript", "-e", script).Run(); err != nil {
		return nil, "", err
	}
	raw, err := os.ReadFile(tmpPath)
	if err != nil || len(raw) == 0 {
		return nil, "", fmt.Errorf("clipboard image empty")
	}
	if mime == "image/tiff" {
		if converted, cerr := convertImageToPNG(tmpPath); cerr == nil {
			return converted, "image/png", nil
		}
	}
	return raw, mime, nil
}

func readLinuxClipboardImage() ([]byte, string, error) {
	for _, spec := range [][]string{
		{"wl-paste", "--type", "image/png"},
		{"xclip", "-selection", "clipboard", "-t", "image/png", "-o"},
	} {
		if p, err := exec.LookPath(spec[0]); err == nil {
			out, err := exec.Command(p, spec[1:]...).Output()
			if err == nil && len(out) > 8 {
				return out, "image/png", nil
			}
		}
	}
	return nil, "", fmt.Errorf("no image in clipboard")
}

func convertImageToPNG(srcPath string) ([]byte, error) {
	sips, err := exec.LookPath("sips")
	if err != nil {
		return nil, err
	}
	outTmp, err := os.CreateTemp("", "agytui-conv-*.png")
	if err != nil {
		return nil, err
	}
	outPath := outTmp.Name()
	_ = outTmp.Close()
	defer os.Remove(outPath)

	if err := exec.Command(sips, "-s", "format", "png", srcPath, "--out", outPath).Run(); err != nil {
		return nil, err
	}
	return os.ReadFile(outPath)
}

// ---------- image file loading & drag-drop path detection ----------

func isSupportedImageExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".heic", ".heif", ".tiff", ".tif", ".bmp":
		return true
	default:
		return false
	}
}

func normalizeImagePath(raw, cwd string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Strip surrounding single or double quotes.
	if len(s) >= 2 && ((s[0] == '\'' && s[len(s)-1] == '\'') || (s[0] == '"' && s[len(s)-1] == '"')) {
		s = s[1 : len(s)-1]
	}
	// Unwrap file:// URI.
	if strings.HasPrefix(s, "file://") {
		if u, err := url.Parse(s); err == nil && u.Path != "" {
			s = u.Path
		}
	}
	// Unescape shell-escaped characters dropped by macOS terminals (e.g. `\ `).
	s = unescapeShellPath(s)
	if strings.HasPrefix(s, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			s = filepath.Join(home, s[2:])
		}
	}
	if !filepath.IsAbs(s) && cwd != "" {
		s = filepath.Join(cwd, s)
	}
	return filepath.Clean(s)
}

func unescapeShellPath(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			next := s[i+1]
			switch next {
			case ' ', '\'', '"', '(', ')', '[', ']', '&', ';', '$', '#', '@', '~', '!':
				b.WriteByte(next)
				i++
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// splitDroppedPaths splits a pasted drag-and-drop string into candidate paths,
// respecting quotes and backslash-escaped spaces.
func splitDroppedPaths(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	var out []string
	var cur strings.Builder
	var quote byte
	escaped := false
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			cur.WriteByte('\\')
			cur.WriteByte(c)
			escaped = false
			continue
		}
		if quote != 0 {
			if c == quote {
				quote = 0
				continue
			}
			cur.WriteByte(c)
			continue
		}
		if c == '\\' {
			escaped = true
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			continue
		}
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			flush()
			continue
		}
		cur.WriteByte(c)
	}
	flush()
	return out
}

// extractPastedImagePaths returns resolved image paths if and only if every
// token in pasted points to an existing local image file.
func extractPastedImagePaths(pasted, cwd string) []string {
	tokens := splitDroppedPaths(pasted)
	if len(tokens) == 0 || len(tokens) > 8 {
		return nil
	}
	var paths []string
	for _, tok := range tokens {
		p := normalizeImagePath(tok, cwd)
		if p == "" || !isSupportedImageExt(filepath.Ext(p)) {
			return nil
		}
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			return nil
		}
		paths = append(paths, p)
	}
	return paths
}

func loadImageFile(rawPath, cwd string) (imageAttachment, error) {
	p := normalizeImagePath(rawPath, cwd)
	if p == "" {
		return imageAttachment{}, fmt.Errorf("empty image path")
	}
	info, err := os.Stat(p)
	if err != nil {
		return imageAttachment{}, err
	}
	if info.IsDir() {
		return imageAttachment{}, fmt.Errorf("%s is a directory", filepath.Base(p))
	}
	if info.Size() > maxImageBytes {
		return imageAttachment{}, fmt.Errorf("%s exceeds 20 MB limit", filepath.Base(p))
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return imageAttachment{}, err
	}
	mime := detectImageMIME(p, raw)
	if mime == "" {
		return imageAttachment{}, fmt.Errorf("unsupported image format: %s", filepath.Base(p))
	}
	// Convert HEIC/TIFF/BMP to PNG when possible so Gemini/ACP always accepts it.
	if mime == "image/tiff" || mime == "image/heic" || mime == "image/bmp" {
		if converted, cerr := convertImageToPNG(p); cerr == nil && len(converted) > 0 {
			raw = converted
			mime = "image/png"
		}
	}
	return imageAttachment{
		name:     filepath.Base(p),
		mimeType: mime,
		data:     raw,
	}, nil
}

func detectImageMIME(path string, data []byte) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".heic", ".heif":
		return "image/heic"
	case ".tif", ".tiff":
		return "image/tiff"
	case ".bmp":
		return "image/bmp"
	}
	if len(data) > 0 {
		detected := http.DetectContentType(data)
		if strings.HasPrefix(detected, "image/") {
			return detected
		}
	}
	return ""
}

// ---------- model attachment helpers ----------

func (m *model) addImageAttachment(att imageAttachment) tea.Cmd {
	if len(att.data) > maxImageBytes {
		return m.showToast("image exceeds 20 MB limit")
	}
	m.attachments = append(m.attachments, att)
	return m.showToast("✓ attached " + att.label())
}

func (m *model) attachFromClipboard() (bool, tea.Cmd) {
	raw, mime, err := clipboardReadImage()
	if err != nil || len(raw) == 0 {
		return false, nil
	}
	m.clipImgSeq++
	ext := ".png"
	if mime == "image/jpeg" {
		ext = ".jpg"
	} else if mime == "image/webp" {
		ext = ".webp"
	} else if mime == "image/gif" {
		ext = ".gif"
	}
	att := imageAttachment{
		name:     fmt.Sprintf("clipboard-%d%s", m.clipImgSeq, ext),
		mimeType: mime,
		data:     raw,
	}
	return true, m.addImageAttachment(att)
}

// handleSmartPaste checks for a clipboard image first (screenshot paste),
// then falls back to file-path image detection, then normal text paste.
func (m *model) handleSmartPaste() tea.Cmd {
	if ok, cmd := m.attachFromClipboard(); ok {
		return cmd
	}
	txt, err := clipboardRead()
	if err != nil || txt == "" {
		return m.showToast("clipboard empty")
	}
	if paths := extractPastedImagePaths(txt, m.cwd); len(paths) > 0 {
		return m.attachImagePaths(paths)
	}
	if m.input.HasSelection() {
		m.input.DeleteSelection()
	}
	normalized := strings.ReplaceAll(strings.ReplaceAll(txt, "\r\n", "\n"), "\r", "\n")
	m.input.InsertString(normalized)
	m.updateCompletions()
	return m.showToast(formatCopyToast("pasted", normalized))
}

func (m *model) attachImagePaths(paths []string) tea.Cmd {
	var attached []string
	var lastErr error
	for _, p := range paths {
		att, err := loadImageFile(p, m.cwd)
		if err != nil {
			lastErr = err
			continue
		}
		m.attachments = append(m.attachments, att)
		attached = append(attached, att.label())
	}
	if len(attached) == 0 {
		if lastErr != nil {
			return m.showToast("image failed: " + lastErr.Error())
		}
		return m.showToast("no valid image found")
	}
	if len(attached) == 1 {
		return m.showToast("✓ attached " + attached[0])
	}
	return m.showToast(fmt.Sprintf("✓ attached %d images", len(attached)))
}

func (m *model) attachImageCommand(arg string) tea.Cmd {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		if ok, cmd := m.attachFromClipboard(); ok {
			return cmd
		}
		m.notice("usage: /image <path>  (or copy a screenshot and press ctrl+v / run /image)")
		return nil
	}
	if strings.EqualFold(arg, "clear") {
		n := len(m.attachments)
		m.attachments = nil
		if n == 0 {
			return m.showToast("no attached images")
		}
		return m.showToast(fmt.Sprintf("cleared %d attached image(s)", n))
	}
	tokens := splitDroppedPaths(arg)
	if len(tokens) == 0 {
		tokens = []string{arg}
	}
	return m.attachImagePaths(tokens)
}

// attachmentStripView renders pending image chips directly above the composer.
func (m *model) attachmentStripView(outerPad, cardW int) []string {
	if len(m.attachments) == 0 {
		return nil
	}
	w := m.width
	margin := strings.Repeat(" ", outerPad)
	rail := stSecondary.Render("┃")
	bodyW := max(cardW-1, 10)

	var chips []string
	for _, a := range m.attachments {
		chips = append(chips, stPanelCyan.Bold(true).Render("🖼 ")+stPanelText.Render(a.label()))
	}
	hint := ""
	if bodyW >= 54 {
		hint = " bksp remove "
	}
	left := " " + strings.Join(chips, stPanelFaint.Render("  ·  "))
	room := max(bodyW-ansi.StringWidth(hint)-1, 10)
	if ansi.StringWidth(left) > room {
		left = ansi.Truncate(left, room, "…")
	}
	var row string
	if hint != "" {
		row = spread(left, stPanelFaint.Render(hint), bodyW)
	} else {
		row = truncateTo(left, bodyW)
	}
	return []string{paintCanvas(margin+rail+paintPanel(row, bodyW), w)}
}
