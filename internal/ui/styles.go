package ui

import "charm.land/lipgloss/v2"

var (
	accentColor  = lipgloss.Color("#5FD7FF")
	dimColor     = lipgloss.Color("#777777")
	textColor    = lipgloss.Color("#E8E8E8")
	errColor     = lipgloss.Color("#FF5F87")
	titleFocused = lipgloss.NewStyle().Bold(true).Foreground(accentColor)
	titleBlur    = lipgloss.NewStyle().Bold(true).Foreground(dimColor)
	selectedRow  = lipgloss.NewStyle().Foreground(accentColor)
	selectedDim  = lipgloss.NewStyle().Foreground(lipgloss.Color("#9A9A9A"))
	normalRow    = lipgloss.NewStyle().Foreground(textColor)
	tabOn        = lipgloss.NewStyle().Bold(true).Foreground(accentColor)
	tabOff       = lipgloss.NewStyle().Foreground(dimColor)
	statusStyle  = lipgloss.NewStyle().Foreground(textColor).Background(lipgloss.Color("#1C1C1C"))
	bannerStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#1A1A1A")).Background(errColor)
	overlayStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(accentColor).
			Padding(1, 2)
)

func borderStyle(focused bool) lipgloss.Style {
	color := lipgloss.Color("#3A3A3A")
	if focused {
		color = accentColor
	}
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(color)
}
