package ui

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

// Theme is every colour and text style the UI draws with. The palette is
// defined only here, so a new look changes this file and nothing else.
type Theme struct {
	Brand, Focus, Border, BorderFocus color.Color
	Text, Sub, Dim, Muted, Faint      color.Color
	Running, Suspended, Stopped       color.Color
	Unknown, Good, Warn, Caution      color.Color
	Danger                            color.Color
	SelBg, RowBg, Track, OnAccent     color.Color
}

// theme is the palette in use.
var theme = defaultTheme()

// defaultTheme is Catppuccin Macchiato (https://catppuccin.com/palette).
func defaultTheme() Theme {
	var (
		mauve    = lipgloss.Color("#c6a0f6")
		red      = lipgloss.Color("#ed8796")
		peach    = lipgloss.Color("#f5a97f")
		yellow   = lipgloss.Color("#eed49f")
		green    = lipgloss.Color("#a6da95")
		blue     = lipgloss.Color("#8aadf4")
		text     = lipgloss.Color("#cad3f5")
		subtext1 = lipgloss.Color("#b8c0e0")
		subtext0 = lipgloss.Color("#a5adcb")
		overlay1 = lipgloss.Color("#8087a2")
		overlay0 = lipgloss.Color("#6e738d")
		surface2 = lipgloss.Color("#5b6078")
		surface1 = lipgloss.Color("#494d64")
		surface0 = lipgloss.Color("#363a4f")
		base     = lipgloss.Color("#24273a")
	)
	return Theme{
		Brand:       mauve,
		Focus:       blue,
		Border:      surface2,
		BorderFocus: blue,
		Text:        text,
		Sub:         subtext1,
		Dim:         subtext0,
		Muted:       overlay1,
		Faint:       overlay0,
		Running:     green,
		Suspended:   yellow,
		Stopped:     overlay1,
		Unknown:     red,
		Good:        green,
		Warn:        peach,
		Caution:     yellow,
		Danger:      red,
		SelBg:       surface1,
		RowBg:       surface0,
		Track:       surface1,
		OnAccent:    base,
	}
}

// paint styles text. A nil background leaves the terminal's own.
func paint(s string, fg, bg color.Color, bold bool) string {
	st := lipgloss.NewStyle().Foreground(fg)
	if bg != nil {
		st = st.Background(bg)
	}
	if bold {
		st = st.Bold(true)
	}
	return st.Render(s)
}

// pill is a short label on a coloured background.
func pill(text string, bg color.Color) string {
	return lipgloss.NewStyle().Bold(true).Foreground(theme.OnAccent).Background(bg).Padding(0, 1).Render(text)
}

// stateColor colours a VM's state.
func stateColor(state string) color.Color {
	switch state {
	case "running":
		return theme.Running
	case "suspended":
		return theme.Suspended
	case "stopped":
		return theme.Stopped
	}
	return theme.Unknown
}

// actionColor colours a menu entry by what it does.
func actionColor(a string) color.Color {
	switch a {
	case actKill:
		return theme.Danger
	case actStop, actSuspend, actRestart:
		return theme.Warn
	case actStart, actUnsuspend:
		return theme.Good
	case actBack:
		return theme.Muted
	}
	return theme.Text
}
