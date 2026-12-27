package ui

import "github.com/charmbracelet/lipgloss"

var (
	liveColor     = lipgloss.AdaptiveColor{Light: "#B00020", Dark: "#FF5555"}
	matchdayColor = lipgloss.AdaptiveColor{Light: "#946200", Dark: "#F5C542"}
	idleColor     = lipgloss.AdaptiveColor{Light: "#0060DF", Dark: "#7AA2F7"}

	fgColor   = lipgloss.AdaptiveColor{Light: "#000000", Dark: "#FFFFFF"}
	dimColor  = lipgloss.AdaptiveColor{Light: "#666666", Dark: "#888888"}
	winColor  = lipgloss.AdaptiveColor{Light: "#0A6B0A", Dark: "#5FD75F"}
	teamColor = lipgloss.AdaptiveColor{Light: "#0A6B0A", Dark: "#5FD75F"}

	bannerStyle = lipgloss.NewStyle().
			Bold(true).
			Padding(0, 2)

	headingStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(fgColor)

	// The squad table header of the column it's sorted by.
	sortedColumnStyle = lipgloss.NewStyle().
				Bold(true).
				Underline(true).
				Foreground(fgColor)

	// The box around today on the scores tab, and the help page's headings.
	todayBorderStyle = lipgloss.NewStyle().Foreground(matchdayColor)
	todayLabelStyle  = lipgloss.NewStyle().Bold(true).Foreground(matchdayColor)

	dimStyle = lipgloss.NewStyle().
			Foreground(dimColor)

	scoreStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(fgColor)

	teamRowStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(teamColor)

	errorStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(liveColor)

	warnStyle = lipgloss.NewStyle().
			Foreground(matchdayColor)

	winStyle  = lipgloss.NewStyle().Foreground(winColor)
	lossStyle = lipgloss.NewStyle().Foreground(liveColor)

	tabStyle       = lipgloss.NewStyle().Padding(0, 1).Foreground(dimColor)
	activeTabStyle = lipgloss.NewStyle().Padding(0, 1).Bold(true).Reverse(true)
	selectedStyle  = lipgloss.NewStyle().Bold(true).Reverse(true)
)
