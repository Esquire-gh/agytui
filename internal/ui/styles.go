package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
	ansi "github.com/charmbracelet/x/ansi"
)

// Theme: OpenCode's exact Night Owl dark surface ramp (#011627 -> #0b253a -> #122e47)
// matching ~/.config/opencode/cli.json ("theme": {"name": "nightowl"}).
var (
	colBg           = lipgloss.Color("#011627") // nightOwlBg: full-screen midnight canvas
	colPanel        = lipgloss.Color("#0B253A") // nightOwlPanel: header, composer, modals, code blocks
	colRaised       = lipgloss.Color("#122E47") // elevated card: user message bubble, chips
	colHover        = lipgloss.Color("#163552") // subtle highlight surface
	colBorderSubtle = lipgloss.Color("#1D3B53") // hairline dividers on midnight/panel
	colBorder       = lipgloss.Color("#5F7E97") // nightOwlMuted: dialog & card borders
	colBorderActive = lipgloss.Color("#82AAFF") // nightOwlBlue: active border
	colFaint        = lipgloss.Color("#5F7E97") // nightOwlMuted: hints, timestamps, disclosure
	colDim          = lipgloss.Color("#89A4BB") // nightOwlLightGray: secondary labels
	colText         = lipgloss.Color("#D6DEEB") // nightOwlFg: primary foreground
	colOnAccent     = lipgloss.Color("#011627") // high-contrast dark ink on #82aaff fill

	colAccent     = lipgloss.Color("#82AAFF") // nightOwlBlue: primary accent
	colAccentSoft = lipgloss.Color("#A8C5FF") // shimmer highlight
	colSecondary  = lipgloss.Color("#7FDBCA") // nightOwlCyan: secondary, plan, links
	colPurple     = lipgloss.Color("#C792EA") // nightOwlPurple: thinking / reasoning
	colGreen      = lipgloss.Color("#C5E478") // nightOwlGreen: done, inline code, diff +
	colRed        = lipgloss.Color("#EF5350") // nightOwlRed: error, failed, diff -
	colOrange     = lipgloss.Color("#F78C6C") // nightOwlOrange: numbers, warm accent
	colYellow     = lipgloss.Color("#ECC48D") // nightOwlYellow: warning, strong, strings
	colCyan       = lipgloss.Color("#7FDBCA") // nightOwlCyan: enumeration, link text

	colDiffAdd   = lipgloss.Color("#C5E478")
	colDiffAddBg = lipgloss.Color("#0A2E1A")
	colDiffDel   = lipgloss.Color("#EF5350")
	colDiffDelBg = lipgloss.Color("#2D1B1B")
	colDiffCtx   = lipgloss.Color("#7791A6")

	colSelBg = lipgloss.Color("#234E70") // Night Owl text selection highlight
	colSelFg = lipgloss.Color("#FFFFFF") // crisp white text on selection
)

const (
	canvasBgSeq = "\x1b[48;2;1;22;39m"  // #011627
	panelBgSeq  = "\x1b[48;2;11;37;58m" // #0B253A
	raisedBgSeq = "\x1b[48;2;18;46;71m" // #122E47
)

var (
	stText      = lipgloss.NewStyle().Foreground(colText)
	stDim       = lipgloss.NewStyle().Foreground(colDim)
	stFaint     = lipgloss.NewStyle().Foreground(colFaint)
	stAccent    = lipgloss.NewStyle().Foreground(colAccent)
	stAccSoft   = lipgloss.NewStyle().Foreground(colAccentSoft)
	stSecondary = lipgloss.NewStyle().Foreground(colSecondary)
	stPurple    = lipgloss.NewStyle().Foreground(colPurple)
	stGreen     = lipgloss.NewStyle().Foreground(colGreen)
	stRed       = lipgloss.NewStyle().Foreground(colRed)
	stYellow    = lipgloss.NewStyle().Foreground(colYellow)
	stOrange    = lipgloss.NewStyle().Foreground(colOrange)
	stCyan      = lipgloss.NewStyle().Foreground(colCyan)
	stRule      = lipgloss.NewStyle().Foreground(colBorderSubtle)

	stBoldText = lipgloss.NewStyle().Foreground(colText).Bold(true)
	stBoldAcc  = lipgloss.NewStyle().Foreground(colAccent).Bold(true)

	// User message card: Night Owl accent rail + raised #122e47 fill.
	stUserRail = lipgloss.NewStyle().Foreground(colAccent).Background(colBg)
	stUserText = lipgloss.NewStyle().Foreground(colText).Background(colRaised)
	stUserPad  = lipgloss.NewStyle().Background(colRaised)

	// Tool & thinking rows.
	stToolTitle = lipgloss.NewStyle().Foreground(colDim)
	stToolMeta  = lipgloss.NewStyle().Foreground(colFaint)
	stToolLive  = lipgloss.NewStyle().Foreground(colText)
	stDisclose  = lipgloss.NewStyle().Foreground(colFaint)

	// Diff & code output inside expanded tool panels.
	stDiffAdd = lipgloss.NewStyle().Foreground(colDiffAdd).Background(colDiffAddBg)
	stDiffDel = lipgloss.NewStyle().Foreground(colDiffDel).Background(colDiffDelBg)
	stDiffHdr = lipgloss.NewStyle().Foreground(colDiffCtx).Background(colPanel).Bold(true)
	stCode    = lipgloss.NewStyle().Foreground(colDim).Background(colPanel)

	// Composer rails and panel text.
	stRailIdle = lipgloss.NewStyle().Foreground(colBorderActive).Background(colBg)
	stRailBusy = lipgloss.NewStyle().Foreground(colAccent).Background(colBg)
	stRailDim  = lipgloss.NewStyle().Foreground(colBorderSubtle).Background(colBg)

	stPanelText   = lipgloss.NewStyle().Foreground(colText).Background(colPanel)
	stPanelDim    = lipgloss.NewStyle().Foreground(colDim).Background(colPanel)
	stPanelFaint  = lipgloss.NewStyle().Foreground(colFaint).Background(colPanel)
	stPanelAccent = lipgloss.NewStyle().Foreground(colAccent).Background(colPanel)
	stPanelBold   = lipgloss.NewStyle().Foreground(colText).Background(colPanel).Bold(true)
	stPanelBoldAc = lipgloss.NewStyle().Foreground(colAccent).Background(colPanel).Bold(true)
	stPanelGreen  = lipgloss.NewStyle().Foreground(colGreen).Background(colPanel)
	stPanelRed    = lipgloss.NewStyle().Foreground(colRed).Background(colPanel)
	stPanelYellow = lipgloss.NewStyle().Foreground(colYellow).Background(colPanel)
	stPanelPurple = lipgloss.NewStyle().Foreground(colPurple).Background(colPanel)
	stPanelCyan   = lipgloss.NewStyle().Foreground(colCyan).Background(colPanel)
	stPanelRule   = lipgloss.NewStyle().Foreground(colBorderSubtle).Background(colPanel)
	stPanelCap    = lipgloss.NewStyle().Foreground(colPanel).Background(colBg)
	stPanelBadge  = lipgloss.NewStyle().Foreground(colAccent).Background(colRaised).Bold(true)
	stPanelChip   = lipgloss.NewStyle().Foreground(colDim).Background(colRaised)

	// Thought rail & inline activity indicator.
	stThoughtRail  = lipgloss.NewStyle().Foreground(colPurple)
	stThoughtMuted = lipgloss.NewStyle().Foreground(colDim).Italic(true)
	stCmdLine      = lipgloss.NewStyle().Foreground(colCyan).Background(colPanel)
	stLocPath      = lipgloss.NewStyle().Foreground(colFaint)
	stActivityDot  = lipgloss.NewStyle().Foreground(colAccent).Bold(true)
	stActivityLit  = lipgloss.NewStyle().Foreground(colText).Bold(true)
	stPurpleLit    = lipgloss.NewStyle().Foreground(lipgloss.Color("#E2B8FF")).Bold(true)

	stFocus      = lipgloss.NewStyle().Foreground(colAccent).Bold(true)
	stSelection  = lipgloss.NewStyle().Foreground(colSelFg).Background(colSelBg)
	stToast      = lipgloss.NewStyle().Foreground(colGreen).Bold(true)
	stNoticeText = lipgloss.NewStyle().Foreground(colFaint).Italic(true)

	// Dialogs: OpenCode DialogSelect surface (#0b253a panel, subtle border,
	// full-width #82aaff selected bar with dark ink).
	stModalBox = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colBorder).
			BorderBackground(colBg).
			Background(colPanel).
			Padding(1, 2)
	stModalTitle = lipgloss.NewStyle().Foreground(colText).Background(colPanel).Bold(true)
	stModalHint  = lipgloss.NewStyle().Foreground(colFaint).Background(colPanel)
	stSelected   = lipgloss.NewStyle().
			Foreground(colOnAccent).
			Background(colAccent).
			Bold(true)
	stChoice    = lipgloss.NewStyle().Foreground(colText).Background(colPanel)
	stChoiceDim = lipgloss.NewStyle().Foreground(colDim).Background(colPanel)

	// Dimmed backdrop behind modals.
	stBackdrop = lipgloss.NewStyle().Foreground(lipgloss.Color("#2C455B")).Background(colBg)
)

// paintBg fills a rendered line to exact cell width under bgSeq, re-applying
// bgSeq after any embedded SGR reset so nested styles never punch terminal-
// default background holes into the canvas or panels.
func paintBg(line string, width int, bgSeq string) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(line) > width {
		line = ansi.Truncate(line, width, "…")
	}
	vis := ansi.StringWidth(line)
	pad := width - vis
	if pad < 0 {
		pad = 0
	}
	// Restore bgSeq after resets so spaces between styled spans stay painted.
	patched := strings.ReplaceAll(line, "\x1b[0m", "\x1b[0m"+bgSeq)
	patched = strings.ReplaceAll(patched, "\x1b[m", "\x1b[m"+bgSeq)
	patched = strings.ReplaceAll(patched, "\x1b[49m", bgSeq)
	if pad > 0 {
		return bgSeq + patched + bgSeq + strings.Repeat(" ", pad) + "\x1b[0m"
	}
	return bgSeq + patched + "\x1b[0m"
}

func paintCanvas(line string, width int) string { return paintBg(line, width, canvasBgSeq) }
func paintPanel(line string, width int) string  { return paintBg(line, width, panelBgSeq) }
func paintRaised(line string, width int) string { return paintBg(line, width, raisedBgSeq) }

// dimBackdropLine strips colors from a line and paints it muted on the canvas
// so floating dialogs stand out cleanly.
func dimBackdropLine(line string, width int) string {
	plain := ansi.Strip(line)
	if ansi.StringWidth(plain) > width {
		plain = ansi.Truncate(plain, width, "")
	}
	pad := width - ansi.StringWidth(plain)
	if pad < 0 {
		pad = 0
	}
	return stBackdrop.Render(plain + strings.Repeat(" ", pad))
}
