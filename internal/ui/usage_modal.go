package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Esquire-gh/agytui/internal/acp"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	ansi "github.com/charmbracelet/x/ansi"
)

type usageTab int

const (
	usageTabQuota usageTab = iota
	usageTabContext
)

type quotaBucket struct {
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	Description       string  `json:"description"`
	Window            string  `json:"window"`
	RemainingFraction float64 `json:"remaining_fraction"`
	ResetTime         string  `json:"reset_time"`
}

type quotaGroup struct {
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Buckets     []quotaBucket `json:"buckets"`
}

type quotaData struct {
	Description string       `json:"description"`
	Groups      []quotaGroup `json:"groups"`
}

type usageFetchMsg struct {
	data      *quotaData
	err       error
	fetchedAt time.Time
}

type usageModal struct {
	open       bool
	tab        usageTab
	loading    bool
	refreshing bool
	err        string
	data       *quotaData
	fetchedAt  time.Time
	scroll     int
}

// Hookable fetchers and clock for deterministic unit tests.
var (
	fetchUsageFn    = fetchAgyUsage
	fetchACPUsageFn = fetchACPUsage
	usageNow        = time.Now
)

const usageFreshTTL = 15 * time.Second

func fetchACPUsage(ctx context.Context, c *acp.Client, cwd string) (*quotaData, error) {
	if c == nil {
		return nil, fmt.Errorf("no active ACP client")
	}
	raw, err := c.FetchUsage(ctx, cwd)
	if err != nil {
		return nil, err
	}
	return parseACPUsageMarkdown(raw)
}

var (
	reACPQuotaGroup  = regexp.MustCompile(`^-\s+\*\*([^*]+)\*\*\s*$`)
	reACPQuotaBucket = regexp.MustCompile(`^-\s+([^:]+):\s*([0-9]+(?:\.[0-9]+)?)%(?:\s*\(resets\s+([^)]+)\))?`)
)

// parseACPUsageMarkdown parses the markdown summary returned by `agy acp`'s
// built-in `/usage` slash command.
func parseACPUsageMarkdown(raw string) (*quotaData, error) {
	out := &quotaData{}
	inQuota := false
	curGroup := -1
	for _, line := range strings.Split(raw, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" {
			continue
		}
		if strings.HasPrefix(trim, "###") {
			inQuota = strings.Contains(strings.ToLower(trim), "quota")
			curGroup = -1
			continue
		}
		if !inQuota {
			continue
		}
		if m := reACPQuotaGroup.FindStringSubmatch(trim); len(m) == 2 {
			out.Groups = append(out.Groups, quotaGroup{Name: strings.TrimSpace(m[1])})
			curGroup = len(out.Groups) - 1
			continue
		}
		if curGroup >= 0 {
			if m := reACPQuotaBucket.FindStringSubmatch(trim); len(m) >= 3 {
				pct, err := strconv.ParseFloat(m[2], 64)
				if err != nil {
					continue
				}
				reset := ""
				if len(m) >= 4 {
					reset = strings.TrimSpace(m[3])
				}
				out.Groups[curGroup].Buckets = append(out.Groups[curGroup].Buckets, quotaBucket{
					Name:              strings.TrimSpace(m[1]),
					RemainingFraction: pct / 100.0,
					ResetTime:         reset,
				})
			}
		}
	}
	if len(out.Groups) == 0 {
		return nil, fmt.Errorf("no quota groups in ACP usage response")
	}
	return out, nil
}

func agyBinaryFromAgentCmd(agentCmd string) string {
	fields := strings.Fields(agentCmd)
	if len(fields) > 0 && fields[0] != "" {
		return fields[0]
	}
	return "agy"
}

func fetchAgyUsage(ctx context.Context, agentCmd string) (*quotaData, error) {
	bin := agyBinaryFromAgentCmd(agentCmd)
	cmd := exec.CommandContext(ctx, bin, "usage", "--json")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("%s usage: %s", bin, msg)
	}
	return parseAgyUsageOutput(stdout.Bytes())
}

type agyUsageEnvelope struct {
	Status   string `json:"status"`
	Response string `json:"response"`
	Error    string `json:"error"`
	Command  *struct {
		Name string     `json:"name"`
		Data *quotaData `json:"data"`
	} `json:"command"`
}

// parseAgyUsageOutput parses the JSON payload returned by `agy usage --json`,
// falling back to tab-separated lines in `response` if structured groups are absent.
func parseAgyUsageOutput(raw []byte) (*quotaData, error) {
	raw = bytes.TrimSpace(raw)
	if idx := bytes.IndexByte(raw, '{'); idx > 0 {
		raw = raw[idx:]
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("empty usage response")
	}
	var env agyUsageEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("invalid usage json: %w", err)
	}
	if env.Error != "" {
		return nil, fmt.Errorf("%s", env.Error)
	}
	if env.Command != nil && env.Command.Data != nil && len(env.Command.Data.Groups) > 0 {
		return env.Command.Data, nil
	}
	if strings.TrimSpace(env.Response) != "" {
		if parsed := parseTabUsageFallback(env.Response); len(parsed.Groups) > 0 {
			return parsed, nil
		}
	}
	return &quotaData{}, nil
}

func parseTabUsageFallback(resp string) *quotaData {
	byGroup := map[string]*quotaGroup{}
	var order []string
	for _, line := range strings.Split(resp, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 3 {
			continue
		}
		gName := strings.TrimSpace(parts[0])
		bName := strings.TrimSpace(parts[1])
		pctStr := strings.TrimSuffix(strings.TrimSpace(parts[2]), "%")
		pct, err := strconv.ParseFloat(pctStr, 64)
		if err != nil {
			continue
		}
		reset := ""
		if len(parts) >= 4 {
			reset = strings.TrimSpace(parts[3])
		}
		g, ok := byGroup[gName]
		if !ok {
			g = &quotaGroup{Name: gName}
			byGroup[gName] = g
			order = append(order, gName)
		}
		g.Buckets = append(g.Buckets, quotaBucket{
			Name:              bName,
			RemainingFraction: pct / 100.0,
			ResetTime:         reset,
		})
	}
	out := &quotaData{}
	for _, name := range order {
		out.Groups = append(out.Groups, *byGroup[name])
	}
	return out
}

func fetchUsageCmd(agentCmd string) tea.Cmd {
	return fetchUsageWithClientCmd(nil, "", agentCmd)
}

func fetchUsageWithClientCmd(c *acp.Client, cwd, agentCmd string) tea.Cmd {
	return func() tea.Msg {
		if c != nil {
			acpCtx, acpCancel := context.WithTimeout(context.Background(), 5*time.Second)
			data, err := fetchACPUsageFn(acpCtx, c, cwd)
			acpCancel()
			if err == nil && data != nil && len(data.Groups) > 0 {
				return usageFetchMsg{
					data:      data,
					fetchedAt: usageNow(),
				}
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		data, err := fetchUsageFn(ctx, agentCmd)
		return usageFetchMsg{
			data:      data,
			err:       err,
			fetchedAt: usageNow(),
		}
	}
}

func (m *model) prefetchUsage() tea.Cmd {
	if m.c == nil || m.usageModal.data != nil || m.usageModal.loading || m.usageModal.refreshing {
		return nil
	}
	m.usageModal.loading = true
	return fetchUsageWithClientCmd(m.c, m.cwd, m.agentCmd)
}

func (m *model) openUsageModal(tab usageTab) tea.Cmd {
	m.closeModals()
	m.usageModal.open = true
	m.usageModal.tab = tab
	m.usageModal.scroll = 0

	if tab == usageTabQuota {
		// If recently warmed, render immediately without triggering a redundant fetch.
		if m.usageModal.data != nil && !m.usageModal.fetchedAt.IsZero() && usageNow().Sub(m.usageModal.fetchedAt) < usageFreshTTL {
			return nil
		}
		return m.refreshUsageQuota()
	}
	// If opened on Context tab without cached quota yet, warm quota silently so
	// switching to Usage via Tab is instant.
	if m.usageModal.data == nil && !m.usageModal.loading && !m.usageModal.refreshing {
		m.usageModal.loading = true
		return fetchUsageWithClientCmd(m.c, m.cwd, m.agentCmd)
	}
	return nil
}

func (m *model) refreshUsageQuota() tea.Cmd {
	if m.usageModal.loading || m.usageModal.refreshing {
		return tick()
	}
	if m.usageModal.data == nil {
		m.usageModal.loading = true
	} else {
		m.usageModal.refreshing = true
	}
	m.usageModal.err = ""
	return tea.Batch(tick(), fetchUsageWithClientCmd(m.c, m.cwd, m.agentCmd))
}

func (m *model) applyUsageFetchMsg(msg usageFetchMsg) {
	m.usageModal.loading = false
	m.usageModal.refreshing = false
	if msg.err != nil {
		m.usageModal.err = msg.err.Error()
		return
	}
	m.usageModal.err = ""
	m.usageModal.data = msg.data
	m.usageModal.fetchedAt = msg.fetchedAt
}

func (m *model) usageModalMoveScroll(delta int) {
	m.usageModal.scroll += delta
	if m.usageModal.scroll < 0 {
		m.usageModal.scroll = 0
	}
}

func (m *model) handleUsageModalKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "q":
		m.usageModal.open = false
		return m, nil
	case "ctrl+c":
		m.usageModal.open = false
		return m, m.handleCtrlC()
	case "tab", "left", "right", "h", "l":
		if m.usageModal.tab == usageTabQuota {
			m.usageModal.tab = usageTabContext
		} else {
			m.usageModal.tab = usageTabQuota
		}
		m.usageModal.scroll = 0
		if m.usageModal.tab == usageTabQuota && m.usageModal.data == nil && !m.usageModal.loading {
			return m, m.refreshUsageQuota()
		}
		return m, nil
	case "r":
		if m.usageModal.tab == usageTabQuota {
			return m, m.refreshUsageQuota()
		}
		return m, nil
	case "up", "k", "ctrl+p":
		m.usageModalMoveScroll(-1)
		return m, nil
	case "down", "j", "ctrl+n":
		m.usageModalMoveScroll(1)
		return m, nil
	case "pgup", "ctrl+u":
		m.usageModalMoveScroll(-6)
		return m, nil
	case "pgdown", "ctrl+d":
		m.usageModalMoveScroll(6)
		return m, nil
	}
	return m, nil
}

// ---------- progress bar & formatting ----------

// renderProgressBar draws a real horizontal progress bar on the Night Owl modal
// panel using full blocks (█), half-block precision (▌), and light-shade (░) track.
func renderProgressBar(fraction float64, width int, fillStyle lipgloss.Style) string {
	if width < 4 {
		width = 4
	}
	if fraction < 0 {
		fraction = 0
	}
	if fraction > 1 {
		fraction = 1
	}

	halfUnits := int(math.Round(fraction * float64(width*2)))
	if fraction > 0 && halfUnits == 0 {
		halfUnits = 1
	}
	full := halfUnits / 2
	half := halfUnits % 2
	empty := width - full - half
	if empty < 0 {
		empty = 0
	}

	var sb strings.Builder
	if full > 0 {
		sb.WriteString(fillStyle.Render(strings.Repeat("█", full)))
	}
	if half > 0 {
		sb.WriteString(fillStyle.Render("▌"))
	}
	if empty > 0 {
		sb.WriteString(stPanelFaint.Render(strings.Repeat("░", empty)))
	}
	return sb.String()
}

func quotaBarStyle(remaining float64) lipgloss.Style {
	switch {
	case remaining < 0.20:
		return stPanelRed
	case remaining < 0.50:
		return stPanelYellow
	default:
		return stPanelGreen
	}
}

func contextBarStyle(usedFrac float64) lipgloss.Style {
	switch {
	case usedFrac >= 0.85:
		return stPanelRed
	case usedFrac >= 0.65:
		return stPanelYellow
	default:
		return stPanelAccent
	}
}

func parseResetTime(raw string, loc *time.Location) (time.Time, bool) {
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, true
	}
	if loc == nil {
		loc = time.Local
	}
	for _, layout := range []string{"2006-01-02 15:04 MST", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, raw, loc); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func formatResetTime(raw string, now time.Time) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	t, ok := parseResetTime(raw, now.Location())
	if !ok {
		return raw
	}
	rem := t.Sub(now)
	var rel string
	switch {
	case rem <= 0:
		rel = "resetting soon"
	case rem >= 24*time.Hour:
		days := int(rem / (24 * time.Hour))
		hours := int((rem % (24 * time.Hour)) / time.Hour)
		if hours > 0 {
			rel = fmt.Sprintf("resets in %dd %dh", days, hours)
		} else {
			rel = fmt.Sprintf("resets in %dd", days)
		}
	case rem >= time.Hour:
		hours := int(rem / time.Hour)
		mins := int((rem % time.Hour) / time.Minute)
		if mins > 0 {
			rel = fmt.Sprintf("resets in %dh %dm", hours, mins)
		} else {
			rel = fmt.Sprintf("resets in %dh", hours)
		}
	default:
		mins := int(rem / time.Minute)
		if mins < 1 {
			mins = 1
		}
		rel = fmt.Sprintf("resets in %dm", mins)
	}

	loc := t.Local()
	nowLoc := now.Local()
	var ts string
	if loc.Year() == nowLoc.Year() && loc.YearDay() == nowLoc.YearDay() {
		ts = loc.Format("15:04")
	} else {
		ts = loc.Format("Jan 2 15:04")
	}
	return rel + " · " + ts
}

func shortGroupModels(desc string) string {
	s := strings.TrimSpace(desc)
	for _, prefix := range []string{"Models within this group:", "Models in this group:"} {
		if strings.HasPrefix(s, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(s, prefix))
		}
	}
	return s
}

func (m *model) usageModalView() string {
	bw := min(max(m.width-4, 24), 78)
	if m.width > 0 && bw > m.width {
		bw = m.width
	}
	inner := max(bw-stModalBox.GetHorizontalFrameSize(), 16)

	// Header row with tab pills
	var titleText string
	var tabBar string
	if m.usageModal.tab == usageTabQuota {
		titleText = "Usage & Quota"
		tabBar = stPanelBadge.Render(" Usage ") + stPanelFaint.Render(" ") + stPanelFaint.Render(" Context ")
	} else {
		titleText = "Session Context"
		tabBar = stPanelFaint.Render(" Usage ") + stPanelFaint.Render(" ") + stPanelBadge.Render(" Context ")
	}
	if inner < 34 {
		if m.usageModal.tab == usageTabQuota {
			titleText = "Usage"
			tabBar = stPanelBadge.Render("Quota")
		} else {
			titleText = "Context"
			tabBar = stPanelBadge.Render("Ctx")
		}
	}

	var lines []string
	lines = append(lines, paintPanel(spread(stModalTitle.Render(titleText), tabBar, inner), inner))

	// Subtitle row
	var subParts []string
	if m.tier != "" {
		subParts = append(subParts, m.tier)
	}
	if m.size > 0 && m.usageModal.tab == usageTabQuota {
		pct := (m.used * 100) / m.size
		subParts = append(subParts, fmt.Sprintf("ctx %s/%s (%d%%)", fmtTokens(m.used), fmtTokens(m.size), pct))
	}
	if m.usageModal.tab == usageTabContext {
		subParts = append(subParts, "session "+shortID(m.sessionID))
		if m.branch != "" {
			subParts = append(subParts, "⎇ "+m.branch)
		}
	} else {
		switch {
		case m.usageModal.loading:
			subParts = append(subParts, spin()+" fetching quota…")
		case m.usageModal.refreshing:
			subParts = append(subParts, spin()+" refreshing…")
		case !m.usageModal.fetchedAt.IsZero():
			subParts = append(subParts, "updated "+relTime(m.usageModal.fetchedAt))
		}
	}
	if len(subParts) == 0 {
		subParts = append(subParts, "account quota & token usage")
	}
	lines = append(lines, paintPanel(stPanelFaint.Render(truncateTo(strings.Join(subParts, " · "), inner)), inner))
	lines = append(lines, paintPanel(stPanelRule.Render(strings.Repeat("─", inner)), inner))

	// Build tab content lines
	var content []string
	if m.usageModal.tab == usageTabQuota {
		content = m.usageQuotaBody(inner)
	} else {
		content = m.usageContextBody(inner)
	}

	// Scrollable viewport inside modal
	maxRows := min(max(m.bodyHeight()-9, 5), 24)
	maxScroll := len(content) - maxRows
	if maxScroll < 0 {
		maxScroll = 0
	}
	if m.usageModal.scroll > maxScroll {
		m.usageModal.scroll = maxScroll
	}
	if m.usageModal.scroll < 0 {
		m.usageModal.scroll = 0
	}
	end := min(m.usageModal.scroll+maxRows, len(content))
	lines = append(lines, content[m.usageModal.scroll:end]...)

	// Bottom divider + hint bar
	lines = append(lines, paintPanel(stPanelRule.Render(strings.Repeat("─", inner)), inner))
	var hint string
	if m.usageModal.tab == usageTabQuota {
		hint = "tab context · r refresh · esc close"
		if maxScroll > 0 {
			hint = "tab context · r refresh · ↑↓ scroll · esc close"
		}
	} else {
		hint = "tab usage · esc close"
		if maxScroll > 0 {
			hint = "tab usage · ↑↓ scroll · esc close"
		}
	}
	rightMeta := ""
	if maxScroll > 0 {
		rightMeta = stPanelFaint.Render(fmt.Sprintf("%d–%d/%d", m.usageModal.scroll+1, end, len(content)))
	}
	if rightMeta != "" && ansi.StringWidth(hint)+ansi.StringWidth(rightMeta)+2 <= inner {
		lines = append(lines, paintPanel(spread(stModalHint.Render(hint), rightMeta, inner), inner))
	} else {
		lines = append(lines, paintPanel(stModalHint.Render(truncateTo(hint, inner)), inner))
	}

	return stModalBox.Render(strings.Join(lines, "\n"))
}

func (m *model) usageQuotaBody(inner int) []string {
	var out []string
	now := usageNow()

	if m.usageModal.err != "" && m.usageModal.data == nil {
		out = append(out, paintPanel(stPanelRed.Render(truncateTo("Could not load quota: "+m.usageModal.err, inner)), inner))
		out = append(out, paintPanel(stPanelDim.Render("Press r to retry, or tab to inspect session context."), inner))
	} else if m.usageModal.loading && m.usageModal.data == nil {
		out = append(out, paintPanel("", inner))
		out = append(out, paintPanel(stPanelAccent.Render(spin())+" "+stPanelDim.Render("Fetching account quota from agy…"), inner))
		out = append(out, paintPanel("", inner))
	} else if m.usageModal.data == nil || len(m.usageModal.data.Groups) == 0 {
		out = append(out, paintPanel(stPanelDim.Render("No quota groups reported."), inner))
	} else {
		if m.usageModal.err != "" {
			out = append(out, paintPanel(stPanelYellow.Render(truncateTo("Refresh failed: "+m.usageModal.err, inner)), inner))
		}
		for gi, g := range m.usageModal.data.Groups {
			if gi > 0 {
				out = append(out, paintPanel("", inner))
			}
			// Group header row: group name + truncated model list on right
			name := stPanelBoldAc.Render(g.Name)
			models := shortGroupModels(g.Description)
			if models != "" && inner-ansi.StringWidth(g.Name) > 18 {
				room := inner - ansi.StringWidth(g.Name) - 3
				out = append(out, paintPanel(spread(name, stPanelFaint.Render(truncateTo(models, room)), inner), inner))
			} else {
				out = append(out, paintPanel(name, inner))
			}

			for _, b := range g.Buckets {
				frac := b.RemainingFraction
				if frac < 0 {
					frac = 0
				}
				if frac > 1 {
					frac = 1
				}
				pct := int(math.Round(frac * 100))
				barSt := quotaBarStyle(frac)

				// Line 1: bucket label left, reset info right
				reset := formatResetTime(b.ResetTime, now)
				if reset == "" && frac >= 0.999 {
					reset = "full"
				}
				if inner < 46 {
					// On narrow split panes keep only the short relative countdown.
					if cut, _, ok := strings.Cut(reset, " · "); ok {
						reset = cut
					}
				}
				lblRoom := max(inner-ansi.StringWidth(reset)-2, 10)
				lbl := stPanelText.Render(truncateTo(b.Name, lblRoom))
				if reset != "" && inner >= 36 {
					out = append(out, paintPanel(spread(lbl, stPanelFaint.Render(reset), inner), inner))
				} else {
					out = append(out, paintPanel(lbl, inner))
				}

				// Line 2: real horizontal progress bar + bold percentage label
				pctLabel := fmt.Sprintf("%3d%% left", pct)
				barW := max(inner-len(pctLabel)-2, 8)
				bar := renderProgressBar(frac, barW, barSt)
				out = append(out, paintPanel(bar+"  "+barSt.Bold(true).Render(pctLabel), inner))
			}
		}
	}

	// Compact session context progress bar underneath when context usage is known.
	if m.size > 0 {
		out = append(out, paintPanel("", inner))
		out = append(out, paintPanel(stPanelRule.Render(strings.Repeat("─", inner)), inner))
		usedFrac := float64(m.used) / float64(m.size)
		if usedFrac > 1 {
			usedFrac = 1
		}
		pct := int(math.Round(usedFrac * 100))
		barSt := contextBarStyle(usedFrac)
		hdrLeft := stPanelCyan.Bold(true).Render("Session Context")
		hdrRight := stPanelFaint.Render(fmt.Sprintf("%s / %s", fmtTokens(m.used), fmtTokens(m.size)))
		out = append(out, paintPanel(spread(hdrLeft, hdrRight, inner), inner))
		pctLabel := fmt.Sprintf("%3d%% used", pct)
		barW := max(inner-len(pctLabel)-2, 8)
		bar := renderProgressBar(usedFrac, barW, barSt)
		out = append(out, paintPanel(bar+"  "+barSt.Bold(true).Render(pctLabel), inner))
	}

	return out
}

func (m *model) usageContextBody(inner int) []string {
	var out []string

	// Context window progress bar
	out = append(out, paintPanel(stPanelCyan.Bold(true).Render("Context Window"), inner))
	if m.size > 0 {
		usedFrac := float64(m.used) / float64(m.size)
		if usedFrac > 1 {
			usedFrac = 1
		}
		pct := int(math.Round(usedFrac * 100))
		barSt := contextBarStyle(usedFrac)
		pctLabel := fmt.Sprintf("%3d%% used", pct)
		barW := max(inner-len(pctLabel)-2, 8)
		bar := renderProgressBar(usedFrac, barW, barSt)
		out = append(out, paintPanel(bar+"  "+barSt.Bold(true).Render(pctLabel), inner))
		out = append(out, paintPanel(stPanelFaint.Render(fmt.Sprintf("%s of %s tokens used", fmtTokens(m.used), fmtTokens(m.size))), inner))
	} else {
		out = append(out, paintPanel(stPanelFaint.Render("No context usage reported yet in this session."), inner))
	}

	// Last turn token breakdown
	if u := m.latestTurnUsage(); u != nil && !u.Empty() {
		out = append(out, paintPanel("", inner))
		out = append(out, paintPanel(stPanelBoldAc.Render("Last Turn Tokens"), inner))
		kv := func(k, v string) string {
			return stPanelFaint.Render(fmt.Sprintf("%-11s", k)) + stPanelText.Render(v)
		}
		out = append(out, paintPanel(kv("input", fmtTokens(u.InputTokens)), inner))
		out = append(out, paintPanel(kv("output", fmtTokens(u.OutputTokens)), inner))
		if u.ThoughtTokens > 0 {
			out = append(out, paintPanel(kv("thought", fmtTokens(u.ThoughtTokens)), inner))
		}
		if u.CachedReadTokens > 0 {
			cached := fmtTokens(u.CachedReadTokens)
			if u.InputTokens > 0 {
				pct := min((u.CachedReadTokens*100)/u.InputTokens, 100)
				cached += fmt.Sprintf(" (%d%% of input)", pct)
			}
			out = append(out, paintPanel(kv("cached", cached), inner))
		}
	}

	// Session details
	out = append(out, paintPanel("", inner))
	out = append(out, paintPanel(stPanelBoldAc.Render("Session"), inner))
	addKV := func(k, v string) {
		if v == "" {
			return
		}
		valW := max(inner-11, 10)
		out = append(out, paintPanel(stPanelFaint.Render(fmt.Sprintf("%-11s", k))+stPanelText.Render(truncateTo(v, valW)), inner))
	}
	addKV("model", m.cfgName("model"))
	addKV("mode", m.mode)
	addKV("effort", m.cfgValue("thought_level"))
	addKV("cost", m.cost)
	addKV("account", m.tier)
	if m.agentInfo.Name != "" {
		ag := m.agentInfo.Title
		if ag == "" {
			ag = m.agentInfo.Name
		}
		if m.agentInfo.Version != "" {
			ag += " " + m.agentInfo.Version
		}
		addKV("agent", ag)
	}
	addKV("session", m.sessionID)
	if m.cwd != "" {
		addKV("folder", shortPath(m.cwd, max(inner-11, 12)))
	}

	return out
}
