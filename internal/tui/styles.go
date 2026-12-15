package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

var (
	// Neutral slate/charcoal palette with clear contrast across terminals.
	colorSurface = lipgloss.Color("236")
	colorOverlay = lipgloss.Color("239")
	colorSubtext = lipgloss.Color("244")
	colorAccent  = lipgloss.Color("67")  // Steel blue
	colorGreen   = lipgloss.Color("108") // Muted green
	colorRed     = lipgloss.Color("167") // Muted coral red
	colorWarn    = lipgloss.Color("179") // Muted amber

	styleHeader = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("231")).
			Background(colorAccent).
			Padding(0, 1)

	styleSelected = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("232")).
			Background(colorAccent)

	styleDim    = lipgloss.NewStyle().Foreground(colorSubtext)
	styleAccent = lipgloss.NewStyle().Foreground(colorAccent).Bold(true)
	styleErr    = lipgloss.NewStyle().Foreground(colorRed)
	styleOK     = lipgloss.NewStyle().Foreground(colorGreen)
	styleWarn   = lipgloss.NewStyle().Foreground(colorWarn).Bold(true)
	styleHeart  = lipgloss.NewStyle().Foreground(colorRed)

	styleTab = lipgloss.NewStyle().
			Foreground(colorSubtext).
			Background(colorSurface).
			Padding(0, 1)

	styleTabActive = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("232")).
			Background(colorAccent).
			Padding(0, 1)

	styleBarFilled = lipgloss.NewStyle().Foreground(colorAccent)
	styleBarEmpty  = lipgloss.NewStyle().Foreground(colorOverlay)
)

func truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= w {
		return s
	}
	var b strings.Builder
	width := 0
	for _, r := range s {
		rw := lipgloss.Width(string(r))
		if width+rw > w-1 {
			break
		}
		b.WriteRune(r)
		width += rw
	}
	if width < w {
		b.WriteString("…")
	}
	return b.String()
}

func fit(s string, w int) string {
	if w <= 1 {
		return ""
	}
	s = truncate(s, w-1)
	if gap := w - 1 - lipgloss.Width(s); gap > 0 {
		s += strings.Repeat(" ", gap)
	}
	return s
}

func fitBoth(left, right string, w int) string {
	if w <= 1 {
		return ""
	}
	if right == "" {
		return fit(left, w)
	}
	maxRight := (w - 1) / 2
	if maxRight < 12 {
		maxRight = w - 1
	}
	right = truncate(right, maxRight)
	avail := w - 1 - lipgloss.Width(right)
	if avail < 0 {
		avail = 0
	}
	left = truncate(left, avail)
	gap := w - 1 - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 0 {
		gap = 0
	}
	return left + strings.Repeat(" ", gap) + right
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
