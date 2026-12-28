package ui

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	ansi "github.com/charmbracelet/x/ansi"
)

// bgTask represents an active or recently finished subagent or background shell
// associated with the current session.
type bgTask struct {
	id       string
	kind     string // "subagent" or "shell"
	label    string
	status   string // "running", "done", "cancelled"
	started  time.Time
	ended    time.Time
	steps    int
	logPath  string
	timerDur time.Duration
}

type bgPollTickMsg struct{}
type bgScanMsg struct {
	sessionID string
	tasks     []bgTask
	modTime   time.Time
	size      int64
}

// Hookable base directory and clock for Antigravity session brain logs so unit
// tests can run deterministically against temporary fixtures.
var (
	antigravityBrainDir = defaultAntigravityBrainDir
	bgNow               = time.Now
)

func defaultAntigravityBrainDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity-cli", "brain")
}

func bgPollTick() tea.Cmd {
	return tea.Tick(1500*time.Millisecond, func(time.Time) tea.Msg {
		return bgPollTickMsg{}
	})
}

func scanBackgroundCmd(sessionID string, roleHints []string) tea.Cmd {
	if sessionID == "" {
		return nil
	}
	hints := append([]string(nil), roleHints...)
	return func() tea.Msg {
		base := antigravityBrainDir()
		if base == "" {
			return bgScanMsg{sessionID: sessionID}
		}
		path := filepath.Join(base, sessionID, ".system_generated", "logs", "transcript.jsonl")
		info, err := os.Stat(path)
		if err != nil {
			return bgScanMsg{sessionID: sessionID}
		}
		tasks := parseTranscriptBackground(path, sessionID, hints)
		return bgScanMsg{
			sessionID: sessionID,
			tasks:     tasks,
			modTime:   info.ModTime(),
			size:      info.Size(),
		}
	}
}

var (
	reBgTaskID   = regexp.MustCompile(`Tool is running as a background task with task id:\s*([^\s\r\n]+)`)
	reBgTaskDesc = regexp.MustCompile(`Task Description:\s*([^\r\n]+)`)
	reBgTaskLog  = regexp.MustCompile(`Task logs are available at:\s*([^\s\r\n]+)`)
	reTaskCancel = regexp.MustCompile(`Task "([^"]+)" cancell?ed\.`)
	reSysSender  = regexp.MustCompile(`sender=([^\s\r\n]+)`)
	reSubConvID  = regexp.MustCompile(`"conversationId"\s*:\s*"([^"]+)"`)
	reSubLogURI  = regexp.MustCompile(`"logAbsoluteUri"\s*:\s*"([^"]+)"`)
	reTimerDur   = regexp.MustCompile(`^Timer:\s*([0-9a-z.]+)\b`)
)

type transcriptStep struct {
	StepIndex int    `json:"step_index"`
	Source    string `json:"source"`
	Type      string `json:"type"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
	Content   string `json:"content"`
}

// parseTranscriptBackground reads an Antigravity session transcript.jsonl and
// extracts all subagents and background shell tasks with their live status.
func parseTranscriptBackground(path, parentSessionID string, roleHints []string) []bgTask {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var order []string
	byID := map[string]*bgTask{}
	subIdx := 0

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		raw := sc.Bytes()
		if len(raw) == 0 {
			continue
		}
		// Quick pre-filter before full JSON unmarshal for speed on huge transcripts.
		if !bytes.Contains(raw, []byte("background task")) &&
			!bytes.Contains(raw, []byte("Created the following subagent")) &&
			!bytes.Contains(raw, []byte("SYSTEM_MESSAGE")) &&
			!bytes.Contains(raw, []byte("cancelled.")) &&
			!bytes.Contains(raw, []byte("canceled.")) {
			continue
		}
		var step transcriptStep
		if err := json.Unmarshal(raw, &step); err != nil {
			continue
		}
		ts, _ := time.Parse(time.RFC3339, step.CreatedAt)
		c := step.Content

		// 1. Background shell / command task created
		if m := reBgTaskID.FindStringSubmatch(c); len(m) == 2 {
			id := strings.TrimSpace(m[1])
			desc := ""
			var timerDur time.Duration
			if dm := reBgTaskDesc.FindStringSubmatch(c); len(dm) == 2 {
				rawDesc := strings.TrimSpace(dm[1])
				if tm := reTimerDur.FindStringSubmatch(rawDesc); len(tm) == 2 {
					if d, err := time.ParseDuration(tm[1]); err == nil && d > 0 {
						timerDur = d
					}
				}
				desc = cleanBgCommand(rawDesc)
			}
			if desc == "" {
				desc = shortTaskID(id)
			}
			logPath := ""
			if lm := reBgTaskLog.FindStringSubmatch(c); len(lm) == 2 {
				logPath = fileURIToPath(lm[1])
			}
			status := "running"
			if step.Status != "" && !strings.EqualFold(step.Status, "RUNNING") {
				status = "done"
			}
			if _, exists := byID[id]; !exists {
				order = append(order, id)
				byID[id] = &bgTask{
					id:       id,
					kind:     "shell",
					label:    desc,
					status:   status,
					started:  ts,
					logPath:  logPath,
					timerDur: timerDur,
				}
			}
			continue
		}

		// 2. Subagent spawned
		if strings.Contains(c, "Created the following subagent:") {
			if cm := reSubConvID.FindStringSubmatch(c); len(cm) == 2 {
				id := strings.TrimSpace(cm[1])
				logPath := ""
				if lm := reSubLogURI.FindStringSubmatch(c); len(lm) == 2 {
					logPath = fileURIToPath(lm[1])
				}
				label := ""
				if subIdx < len(roleHints) && roleHints[subIdx] != "" {
					label = roleHints[subIdx]
				}
				subIdx++
				if label == "" {
					label = "subagent " + shortID(id)
				}
				if _, exists := byID[id]; !exists {
					order = append(order, id)
					byID[id] = &bgTask{
						id:      id,
						kind:    "subagent",
						label:   label,
						status:  "running",
						started: ts,
						logPath: logPath,
					}
				}
			}
			continue
		}

		// 3. Explicit cancellation notice or empty manage_task(list) reconciliation
		if cm := reTaskCancel.FindStringSubmatch(c); len(cm) == 2 {
			if t := byID[strings.TrimSpace(cm[1])]; t != nil {
				t.status = "cancelled"
				if !ts.IsZero() {
					t.ended = ts
				}
			}
			continue
		}
		if strings.Contains(c, "No background tasks are currently running.") {
			for _, t := range byID {
				if t.kind == "shell" && t.status == "running" {
					t.status = "done"
					if !ts.IsZero() {
						t.ended = ts
					}
				}
			}
			continue
		}

		// 4. SYSTEM_MESSAGE completion / progress / bulk-stop from system, subagent, or task
		if step.Type == "SYSTEM_MESSAGE" || strings.Contains(c, "<SYSTEM_MESSAGE>") {
			if strings.Contains(c, "All your subagents and background tasks have been stopped") {
				for _, t := range byID {
					if t.status == "running" {
						t.status = "cancelled"
						if !ts.IsZero() {
							t.ended = ts
						}
					}
				}
				continue
			}
			if sm := reSysSender.FindStringSubmatch(c); len(sm) == 2 {
				sender := strings.TrimSpace(sm[1])
				if t := byID[sender]; t != nil {
					if t.kind == "shell" {
						// Mid-run heartbeat ("Background command is still running after 600s")
						// does NOT mean the background shell finished.
						if strings.Contains(c, "Background command is still running") {
							continue
						}
						low := strings.ToLower(c)
						if strings.Contains(low, "cancelled") || strings.Contains(low, "canceled") {
							t.status = "cancelled"
						} else {
							t.status = "done"
						}
						if !ts.IsZero() {
							t.ended = ts
						}
					} else if t.kind == "subagent" {
						t.status = "done"
						if !ts.IsZero() {
							t.ended = ts
						}
					}
				}
			}
		}
	}

	now := bgNow()
	out := make([]bgTask, 0, len(order))
	for _, id := range order {
		t := *byID[id]
		if t.kind == "subagent" && t.status == "running" && t.logPath != "" {
			steps, finished := inspectSubagentLog(t.logPath, parentSessionID)
			t.steps = steps
			if finished {
				t.status = "done"
			}
		}
		// One-shot timers cancelled early via TimerCondition do not emit a
		// completion SYSTEM_MESSAGE; expire them once past duration + grace.
		if t.kind == "shell" && t.status == "running" && t.timerDur > 0 && !t.started.IsZero() {
			if now.Sub(t.started) > t.timerDur+30*time.Second {
				t.status = "cancelled"
				t.ended = t.started.Add(t.timerDur)
			}
		}
		out = append(out, t)
	}
	return out
}

func inspectSubagentLog(path, parentSessionID string) (steps int, finished bool) {
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return 0, false
	}
	steps = bytes.Count(data, []byte{'\n'})
	if steps == 0 && len(data) > 0 {
		steps = 1
	}
	if parentSessionID != "" && bytes.Contains(data, []byte(`Message sent to "`+parentSessionID+`"`)) {
		finished = true
	}
	return steps, finished
}

func fileURIToPath(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "file://") {
		if u, err := url.Parse(s); err == nil && u.Path != "" {
			return u.Path
		}
	}
	return s
}

func shortTaskID(id string) string {
	if i := strings.LastIndex(id, "/"); i >= 0 && i+1 < len(id) {
		return id[i+1:]
	}
	return shortID(id)
}

func cleanBgCommand(cmd string) string {
	s := strings.TrimSpace(cmd)
	// Strip leading `cd <dir> && ` so the actual command is immediately readable.
	if strings.HasPrefix(s, "cd ") {
		if idx := strings.Index(s, "&&"); idx >= 0 {
			rest := strings.TrimSpace(s[idx+2:])
			if rest != "" {
				s = rest
			}
		}
	}
	return singleLine(s, 48)
}

// ---------- model integration ----------

// activeBackground returns all currently running subagents and background shells
// across Antigravity's session transcript, local `!cmd` shells, and ACP client terminals.
func (m *model) activeBackground() []bgTask {
	var out []bgTask
	seen := map[string]bool{}

	for _, t := range m.bgTasks {
		if t.status == "running" {
			out = append(out, t)
			seen[t.id] = true
		}
	}
	// Local `!cmd` shells currently executing.
	for _, b := range m.blocks {
		if b.kind == bkTool && strings.HasPrefix(b.id, "shell-") && b.status == "in_progress" && !seen[b.id] {
			lbl := strings.TrimPrefix(b.title, "$ ")
			out = append(out, bgTask{
				id:      b.id,
				kind:    "shell",
				label:   cleanBgCommand(lbl),
				status:  "running",
				started: b.started,
			})
			seen[b.id] = true
		}
	}
	// ACP client-managed terminal/* commands currently running.
	if m.c != nil {
		for _, term := range m.c.ActiveTerminals() {
			if !seen[term.ID] {
				out = append(out, bgTask{
					id:      term.ID,
					kind:    "shell",
					label:   cleanBgCommand(term.Command),
					status:  "running",
					started: term.Started,
				})
				seen[term.ID] = true
			}
		}
	}
	return out
}

func (m *model) hasActiveBackground() bool {
	return len(m.activeBackground()) > 0
}

func bgCounts(tasks []bgTask) (subagents, shells int) {
	for _, t := range tasks {
		if t.kind == "subagent" {
			subagents++
		} else {
			shells++
		}
	}
	return subagents, shells
}

func formatBgSummary(tasks []bgTask) string {
	subs, shells := bgCounts(tasks)
	var parts []string
	if subs > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", subs, plural(subs, "subagent", "subagents")))
	}
	if shells > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", shells, plural(shells, "shell", "shells")))
	}
	return strings.Join(parts, " · ")
}

// bgStripView renders a pinned live indicator strip above the composer whenever
// one or more subagents or background shell commands are running.
func (m *model) bgStripView(outerPad, cardW int) []string {
	active := m.activeBackground()
	if len(active) == 0 {
		return nil
	}
	w := m.width
	margin := strings.Repeat(" ", outerPad)
	subs, _ := bgCounts(active)
	rail := stCyan.Render("┃")
	badgeStyle := stPanelCyan.Bold(true)
	if subs > 0 {
		rail = stPurple.Render("┃")
		badgeStyle = stPanelPurple.Bold(true)
	}
	bodyW := max(cardW-1, 10)

	badge := badgeStyle.Render(" ⚙ " + formatBgSummary(active))
	hint := ""
	if bodyW >= 58 {
		hint = " /tasks "
	}

	var items []string
	for _, t := range active {
		icon := stPanelCyan.Render(spin())
		if t.kind == "subagent" {
			icon = stPanelPurple.Render(spin())
		}
		meta := ""
		var mparts []string
		if t.steps > 0 {
			mparts = append(mparts, fmt.Sprintf("%d %s", t.steps, plural(t.steps, "step", "steps")))
		}
		if !t.started.IsZero() {
			if d := time.Since(t.started); d >= time.Second {
				mparts = append(mparts, shortDur(d))
			}
		}
		if len(mparts) > 0 {
			meta = stPanelFaint.Render(" (" + strings.Join(mparts, " · ") + ")")
		}
		items = append(items, icon+" "+stPanelText.Render(truncateTo(t.label, 28))+meta)
	}

	left := badge + stPanelFaint.Render(":  ") + strings.Join(items, stPanelFaint.Render("  ·  "))
	room := max(bodyW-ansi.StringWidth(hint)-1, 12)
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

// tasksSummary formats a crisp overview for the `/tasks` command.
func (m *model) tasksSummary() string {
	active := m.activeBackground()
	var lines []string
	if len(active) == 0 && len(m.bgTasks) == 0 {
		return "no active subagents or background shells in this session"
	}
	if len(active) > 0 {
		lines = append(lines, "running ("+formatBgSummary(active)+")")
		for _, t := range active {
			dur := ""
			if !t.started.IsZero() {
				dur = " · " + shortDur(time.Since(t.started))
			}
			steps := ""
			if t.steps > 0 {
				steps = fmt.Sprintf(" · %d steps", t.steps)
			}
			lines = append(lines, fmt.Sprintf("  %s [%s] %s%s%s  (%s)", spin(), t.kind, t.label, steps, dur, shortTaskID(t.id)))
		}
	}
	// Show up to 8 most recent finished tasks for context.
	var recent []bgTask
	for i := len(m.bgTasks) - 1; i >= 0 && len(recent) < 8; i-- {
		if m.bgTasks[i].status != "running" {
			recent = append(recent, m.bgTasks[i])
		}
	}
	if len(recent) > 0 {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, "recent")
		for _, t := range recent {
			mark := "✓"
			if t.status == "cancelled" {
				mark = "✕"
			}
			dur := ""
			if !t.started.IsZero() && !t.ended.IsZero() && t.ended.After(t.started) {
				dur = " · " + shortDur(t.ended.Sub(t.started))
			}
			lines = append(lines, fmt.Sprintf("  %s [%s] %s%s  (%s)", mark, t.kind, t.label, dur, shortTaskID(t.id)))
		}
	}
	return strings.Join(lines, "\n")
}
