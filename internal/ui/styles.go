package ui

import "charm.land/lipgloss/v2"

// Theme: a near-monochrome grey ramp with one warm accent, taken from
// OpenCode's default palette so the chrome disappears and meaning keeps colour.
var (
	colText   = lipgloss.Color("#EEEEEE")
	colDim    = lipgloss.Color("#808080")
	colFaint  = lipgloss.Color("#606060")
	colAccent = lipgloss.Color("#FAB283")
	colGreen  = lipgloss.Color("#7FD88F")
	colRed    = lipgloss.Color("#E06C75")
	colYellow = lipgloss.Color("#F5A742")
	colBorder = lipgloss.Color("#484848")
	colPanel  = lipgloss.Color("#141414")
	colRaised = lipgloss.Color("#1E1E1E")

	colDiffAdd = lipgloss.Color("#4FD6BE")
	colDiffDel = lipgloss.Color("#C53B53")
	colDiffCtx = lipgloss.Color("#828BB8")
)

var (
	stText   = lipgloss.NewStyle().Foreground(colText)
	stDim    = lipgloss.NewStyle().Foreground(colDim)
	stFaint  = lipgloss.NewStyle().Foreground(colFaint)
	stAccent = lipgloss.NewStyle().Foreground(colAccent)
	stGreen  = lipgloss.NewStyle().Foreground(colGreen)
	stRed    = lipgloss.NewStyle().Foreground(colRed)
	stYellow = lipgloss.NewStyle().Foreground(colYellow)

	stBoldText = lipgloss.NewStyle().Foreground(colText).Bold(true)
	stBoldAcc  = lipgloss.NewStyle().Foreground(colAccent).Bold(true)

	// The person's own message: a rail plus a raised panel.
	stUserRail = lipgloss.NewStyle().Foreground(colAccent)
	stUserBG   = lipgloss.Color("#1E1E1E")
	stUserText = lipgloss.NewStyle().Foreground(colText).Background(colRaised)
	stUserPad  = lipgloss.NewStyle().Background(colRaised)

	stToolTitle = lipgloss.NewStyle().Foreground(colDim)
	stToolMeta  = lipgloss.NewStyle().Foreground(colFaint)
	stToolLive  = lipgloss.NewStyle().Foreground(colText)
	stDisclose  = lipgloss.NewStyle().Foreground(colFaint)

	stDiffAdd = lipgloss.NewStyle().Foreground(colDiffAdd)
	stDiffDel = lipgloss.NewStyle().Foreground(colDiffDel)
	stDiffHdr = lipgloss.NewStyle().Foreground(colDiffCtx)
	stCode    = lipgloss.NewStyle().Foreground(colDim)

	// Composer: left rail and a filled panel, no box.
	stComposer = lipgloss.NewStyle().
			Border(lipgloss.Border{Left: "┃"}, false, false, false, true).
			BorderLeftForeground(colBorder).
			Background(colPanel).
			Padding(1, 2, 0, 2)

	stComposerBusy = stComposer.BorderLeftForeground(colAccent)

	stFocus = lipgloss.NewStyle().Foreground(colAccent).Bold(true)

	// Dialog
	stModalBox = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colAccent).
			Padding(1, 2)
	stModalTitle = lipgloss.NewStyle().Foreground(colAccent).Bold(true)
	stModalHint  = lipgloss.NewStyle().Foreground(colDim)
	stSelected   = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#11151B")).
			Background(colAccent).
			Bold(true)
	stChoice = lipgloss.NewStyle().Foreground(colText).PaddingLeft(1)
)
