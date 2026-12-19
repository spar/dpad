package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/spar/dpad/internal/render"
)

// Version is the dp version shown beside the logo; cmd sets it.
var Version = "dev"

// logoRows draws docs/images/logo.svg in braille, which keeps the ring of
// the "d" round at this size. Each row is its ring and stem, then the green
// dot and the rest of the row, so the dot can take the brand color.
var logoRows = [...][3]string{
	{"    ⢸⣿"},
	{"⢠⣾⠿⠿⣿⣿"},
	{"⣿⡇", "⢾⡷", "⢸⣿"},
	{"⠘⠿⣶⣶⢿⣿"},
}

// logoHeight is the rows logoBlock takes, with the blank line above it.
const logoHeight = len(logoRows) + 1

// logoCache keeps the last block drawn, so moving through settings doesn't
// style it again every frame.
var logoCache struct {
	width, generation int
	version           string
	lines             []string
}

// logoBlock is the logo with the version and where to find dpad beside it,
// cut to width, after a blank line. Callers must not change the lines.
func logoBlock(width int) []string {
	c := &logoCache
	if c.lines != nil && c.width == width && c.generation == render.ThemeGeneration() && c.version == Version {
		return c.lines
	}
	text := [len(logoRows)]string{
		1: render.Bold.Render("dpad") + " " + render.Dim.Render(Version),
		2: render.Dim.Render("One screen for Docker and Podman"),
		3: render.Dim.Render("dpad.sh · github.com/spar/dpad"),
	}
	lines := []string{""}
	for i, r := range logoRows {
		line := " " + render.Bold.Render(r[0]) + render.Brand.Render(r[1]) + render.Bold.Render(r[2])
		if text[i] != "" {
			line += "   " + text[i]
		}
		lines = append(lines, ansi.Truncate(line, width, ""))
	}
	c.width, c.generation, c.version, c.lines = width, render.ThemeGeneration(), Version, lines
	return lines
}

// withLogo adds the logo under view when height leaves room for it.
func withLogo(view string, width, height int) string {
	if strings.Count(view, "\n")+1+logoHeight > height {
		return view
	}
	return view + "\n" + strings.Join(logoBlock(width), "\n")
}
