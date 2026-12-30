package ui

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

const termAppName = "antigravity"

type termStatus struct {
	state string
	kind  string
	app   string
	title string
	msg   string
}

// WithResumeToken configures OSC 7577 program-resume reporting. Callers should
// read OSC7577_TOKEN at process startup and unset it from the environment before
// spawning child processes so children never inherit the terminal's token.
func WithResumeToken(token, agentCmd string) Option {
	return func(m *model) {
		m.osc7577Token = token
		m.agentCmd = agentCmd
	}
}

// formatOSC7501 formats an OSC 7501 Program Status Protocol report.
func formatOSC7501(s termStatus) string {
	if s.state == "" {
		return ""
	}
	parts := []string{"state=" + s.state}
	if s.app != "" {
		parts = append(parts, "app="+s.app)
	}
	if s.state == "blocked" && s.kind != "" {
		parts = append(parts, "kind="+s.kind)
	}
	if t := sanitizeOSCValue(s.title, 192); t != "" {
		parts = append(parts, "title="+base64.StdEncoding.EncodeToString([]byte(t)))
	}
	if msg := sanitizeOSCValue(s.msg, 512); msg != "" {
		parts = append(parts, "msg="+base64.StdEncoding.EncodeToString([]byte(msg)))
	}
	return "\x1b]7501;" + strings.Join(parts, ":") + "\x07"
}

// sanitizeOSCValue strips control chars, collapses whitespace, and caps UTF-8
// byte length cleanly on a rune boundary.
func sanitizeOSCValue(s string, maxBytes int) string {
	var b strings.Builder
	b.Grow(min(len(s), maxBytes))
	prevSpace := true
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		if r == ' ' || r == '\t' {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		if b.Len()+utf8.RuneLen(r) > maxBytes {
			break
		}
		b.WriteRune(r)
		prevSpace = false
	}
	return strings.TrimSpace(b.String())
}

var mdStripRe = regexp.MustCompile("(?m)^#{1,6}\\s+|^[-*+]\\s+|^\\d+\\.\\s+|^>\\s+|`+|\\*{1,3}|_{1,3}")

// firstPlainLine extracts a concise plain-text preview from a markdown reply
// for OSC 7501 `msg` notifications and sidebar previews.
func firstPlainLine(md string, maxBytes int) string {
	inFence := false
	for _, raw := range strings.Split(md, "\n") {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			continue
		}
		if inFence || trimmed == "" {
			continue
		}
		clean := simplifyLinks(trimmed)
		clean = mdStripRe.ReplaceAllString(clean, "")
		clean = sanitizeOSCValue(clean, maxBytes)
		if clean != "" {
			return clean
		}
	}
	return ""
}

// formatOSC7577 builds an authenticated OSC 7577 Program Resume Protocol report.
// See https://www.superlogical.com/rex/docs/build/program-resume.
func formatOSC7577(pid int, now int64, argv []string, cwd, token string) string {
	if token == "" || pid <= 0 || len(argv) == 0 {
		return ""
	}
	encArgs := make([]string, 0, len(argv))
	for _, a := range argv {
		if hasControlChar(a) {
			return ""
		}
		encArgs = append(encArgs, base64.StdEncoding.EncodeToString([]byte(a)))
	}
	body := fmt.Sprintf("pid=%d:time=%d:argv=%s", pid, now, strings.Join(encArgs, ","))
	if cwd != "" && filepath.IsAbs(cwd) && !hasControlChar(cwd) {
		body += ":cwd=" + base64.StdEncoding.EncodeToString([]byte(cwd))
	}
	mac := osc7577MAC(body, token)
	return "\x1b]7577;" + body + ":mac=" + mac + "\x1b\\"
}

// formatOSC7577Clear removes any active OSC 7577 resume record on intentional exit.
func formatOSC7577Clear(pid int, now int64, token string) string {
	if token == "" || pid <= 0 {
		return ""
	}
	body := fmt.Sprintf("pid=%d:time=%d:clear=1", pid, now)
	mac := osc7577MAC(body, token)
	return "\x1b]7577;" + body + ":mac=" + mac + "\x1b\\"
}

func osc7577MAC(body, token string) string {
	sum := sha256.Sum256([]byte(body + ":" + token))
	return hex.EncodeToString(sum[:])
}

func hasControlChar(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return true
		}
	}
	return false
}

// ---------- model helpers ----------

func (m *model) reportStatus(state, kind, msg string) tea.Cmd {
	st := termStatus{
		state: state,
		kind:  kind,
		app:   termAppName,
		title: m.title,
		msg:   msg,
	}
	if st == m.lastTermStatus {
		return nil
	}
	m.lastTermStatus = st
	seq := formatOSC7501(st)
	if seq == "" {
		return nil
	}
	return tea.Raw(seq)
}

func (m *model) reportCurrentStatus() tea.Cmd {
	switch {
	case len(m.perms) > 0:
		return m.reportStatus("blocked", "permission", m.perms[0].ToolCall)
	case m.busy || m.hasActiveBackground():
		return m.reportStatus("working", "", "")
	case m.lastTermStatus.state == "done":
		return m.reportStatus("done", "", m.lastTermStatus.msg)
	case m.lastTermStatus.state == "error":
		return m.reportStatus("error", "", m.lastTermStatus.msg)
	default:
		return m.reportStatus("idle", "", "")
	}
}

func (m *model) reportResumeCmd() tea.Cmd {
	if m.osc7577Token == "" || m.sessionID == "" {
		return nil
	}
	if m.sessionID == m.lastResumeSID {
		return nil
	}
	m.lastResumeSID = m.sessionID
	argv := []string{"agytui", "--resume", m.sessionID}
	if m.agentCmd != "" && m.agentCmd != "agy acp" {
		argv = append(argv, "--agent", m.agentCmd)
	}
	seq := formatOSC7577(os.Getpid(), time.Now().Unix(), argv, m.cwd, m.osc7577Token)
	if seq == "" {
		return nil
	}
	return tea.Raw(seq)
}

func (m *model) clearResumeCmd() tea.Cmd {
	if m.osc7577Token == "" {
		return nil
	}
	seq := formatOSC7577Clear(os.Getpid(), time.Now().Unix(), m.osc7577Token)
	if seq == "" {
		return nil
	}
	return tea.Raw(seq)
}

func (m *model) quitCmd() tea.Cmd {
	m.closeBtwSession()
	if clr := m.clearResumeCmd(); clr != nil {
		return tea.Sequence(clr, tea.Quit)
	}
	return tea.Quit
}

func (m *model) lastAssistantPreview() string {
	for i := len(m.blocks) - 1; i >= 0; i-- {
		if m.blocks[i].kind == bkText && strings.TrimSpace(m.blocks[i].text) != "" {
			return firstPlainLine(m.blocks[i].text, 240)
		}
	}
	return ""
}
