package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
	ansi "github.com/charmbracelet/x/ansi"
)

// Theme: OpenCode's exact dark surface ramp (#0a0a0a -> #141414 -> #1e1e1e)
// with one warm accent (#fab283) and muted semantic colours.
var (
	colBg           = lipgloss.Color("#0A0A0A") // darkStep1: full-screen canvas
	colPanel        = lipgloss.Color("#141414") // darkStep2: header, composer, modals, code blocks
	colRaised       = lipgloss.Color("#1E1E1E") // darkStep3: user message card, active chips
	colHover        = lipgloss.Color("#282828") // darkStep4: subtle hairline dividers
	colBorderSubtle = lipgloss.Color("#282828") // darkStep4: inactive rules
	colBorder       = lipgloss.Color("#3C3C3C") // darkStep6: dialog & card borders
	colBorderActive = lipgloss.Color("#606060") // darkStep8: active border
	colFaint        = lipgloss.Color("#606060") // darkStep8: hints, timestamps, disclosure
	colDim          = lipgloss.Color("#808080") // darkStep11: secondary labels
	colText         = lipgloss.Color("#EEEEEE") // darkStep12: primary foreground
	colOnAccent     = lipgloss.Color("#0A0A0A") // high-contrast ink on accent fill

	colAccent     = lipgloss.Color("#FAB283") // darkStep9: primary warm peach
	colAccentSoft = lipgloss.Color("#FFC09F") // darkStep10: shimmer highlight
	colSecondary  = lipgloss.Color("#5C9CF5") // darkSecondary: links, plan
	colPurple     = lipgloss.Color("#9D7CD8") // darkAccent: thinking / reasoning
	colGreen      = lipgloss.Color("#7FD88F") // darkGreen: done, inline code, diff +
	colRed        = lipgloss.Color("#E06C75") // darkRed: error, failed, diff -
	colOrange     = lipgloss.Color("#F5A742") // darkOrange: strong / warning
	colYellow     = lipgloss.Color("#E5C07B") // darkYellow: quote, emph
	colCyan       = lipgloss.Color("#56B6C2") // darkCyan: enumeration, link text

	colDiffAdd   = lipgloss.Color("#4FD6BE")
	colDiffAddBg = lipgloss.Color("#162624")
	colDiffDel   = lipgloss.Color("#E06C75")
	colDiffDelBg = lipgloss.Color("#37222C")
	colDiffCtx   = lipgloss.Color("#828BB8")
)

const (
	canvasBgSeq = "\x1b[48;2;10;10;10m" // #0A0A0A
	panelBgSeq  = "\x1b[48;2;20;20;20m" // #141414
	raisedBgSeq = "\x1b[48;2;30;30;30m" // #1E1E1E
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

	// User message card: warm accent rail + raised #1e1e1e fill.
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
	stPanelRule   = lipgloss.NewStyle().Foreground(colBorderSubtle).Background(colPanel)
	stPanelCap    = lipgloss.NewStyle().Foreground(colPanel).Background(colBg)
	stPanelBadge  = lipgloss.NewStyle().Foreground(colAccent).Background(colRaised).Bold(true)
	stPanelChip   = lipgloss.NewStyle().Foreground(colDim).Background(colRaised)

	stFocus = lipgloss.NewStyle().Foreground(colAccent).Bold(true)

	// Dialogs: OpenCode DialogSelect surface (#141414 panel, subtle border,
	// full-width #fab283 selected bar with dark ink).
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
	stBackdrop = lipgloss.NewStyle().Foreground(lipgloss.Color("#3A3A3A")).Background(colBg)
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
