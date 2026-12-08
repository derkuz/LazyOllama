package ui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// placeOverlay centers fg on top of bg. Both strings may contain ANSI styles.
func placeOverlay(bg, fg string) string {
	bgLines := strings.Split(bg, "\n")
	fgLines := strings.Split(fg, "\n")
	if len(bgLines) == 0 {
		return fg
	}
	bgW := 0
	for _, line := range bgLines {
		if w := ansi.StringWidth(line); w > bgW {
			bgW = w
		}
	}
	fgW := 0
	for _, line := range fgLines {
		if w := ansi.StringWidth(line); w > fgW {
			fgW = w
		}
	}
	x := max(0, (bgW-fgW)/2)
	y := max(0, (len(bgLines)-len(fgLines))/2)
	for i, line := range fgLines {
		row := y + i
		if row < 0 || row >= len(bgLines) {
			continue
		}
		bgLines[row] = spliceLine(bgLines[row], line, x)
	}
	return strings.Join(bgLines, "\n")
}

func spliceLine(line, frag string, x int) string {
	left := ansi.Cut(line, 0, x)
	if ansi.StringWidth(left) < x {
		left += strings.Repeat(" ", x-ansi.StringWidth(left))
	}
	fragW := ansi.StringWidth(frag)
	right := ansi.Cut(line, x+fragW, ansi.StringWidth(line))
	return left + frag + right
}

func clipBox(s string, w, h int) string {
	if w < 1 || h < 1 {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) > h {
		lines = lines[:h]
	}
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, w, "")
	}
	return strings.Join(lines, "\n")
}

func fitWidth(s string, w int) string {
	if w < 1 {
		return ""
	}
	s = ansi.Truncate(s, w, "…")
	if gap := w - ansi.StringWidth(s); gap > 0 {
		s += strings.Repeat(" ", gap)
	}
	return s
}
