package tui

import (
	"os"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/spar/dpad/internal/render"
)

// Version is the dp version shown beside the logo; cmd sets it.
var Version = "dev"

// logoMock picks the look while the mockups are compared (prototype only).
var logoMock = os.Getenv("DPAD_LOGO_MOCK")

// logoRows is the dpad logo in braille: the ring and stem of the "d", with the
// green dot (logoDot) in its middle.
var logoRows = [4][3]string{
	{"    ⢸⣿", "", ""},
	{"⢠⣾⠿⠿⣿⣿", "", ""},
	{"⣿⡇", "⢾⡷", "⢸⣿"},
	{"⠘⠿⣶⣶⢿⣿", "", ""},
}

const logoWidth = 6

func logoLines() []string {
	text := []string{
		"",
		render.Bold.Render("dpad") + " " + render.Dim.Render(Version),
		render.Dim.Render("One screen for Docker and Podman"),
		render.Dim.Render("dpad.sh · github.com/spar/dpad"),
	}
	out := make([]string, len(logoRows))
	for i, r := range logoRows {
		s := render.Bold.Render(r[0])
		if r[1] != "" {
			s += render.Brand.Render(r[1]) + render.Bold.Render(r[2])
		}
		out[i] = s
		if text[i] != "" {
			out[i] += "   " + text[i]
		}
	}
	return out
}

func signature() string {
	return render.Brand.Render("●") + render.Bold.Render("dpad") + render.Dim.Render(" "+Version+" · dpad.sh")
}

// visibleWidth is the width of line without its trailing spaces.
func visibleWidth(line string) int {
	return ansi.StringWidth(strings.TrimRight(ansi.Strip(line), " "))
}

// withSignature puts the signature at the right end of the first line.
func withSignature(view string, width int) string {
	lines := strings.Split(view, "\n")
	used := visibleWidth(lines[0])
	sig := signature()
	if used+3+ansi.StringWidth(sig)+1 > width {
		return view
	}
	lines[0] = ansi.Truncate(lines[0], used, "") + strings.Repeat(" ", width-used-ansi.StringWidth(sig)-1) + sig
	return strings.Join(lines, "\n")
}

// withCorner draws the logo over the right of the first lines when they
// leave room, and falls back to the signature.
func withCorner(view string, width int) string {
	lines := strings.Split(view, "\n")
	block := logoLines()
	bw := 0
	for _, b := range block {
		bw = max(bw, ansi.StringWidth(b))
	}
	if len(lines) < len(block)+1 {
		return withSignature(view, width)
	}
	for i := range block {
		if visibleWidth(lines[i+1])+4+bw+1 > width {
			return withSignature(view, width)
		}
	}
	for i, b := range block {
		l := lines[i+1]
		used := visibleWidth(l)
		lines[i+1] = ansi.Truncate(l, used, "") + strings.Repeat(" ", width-used-bw-1) + b
	}
	return strings.Join(lines, "\n")
}

// withLogoBelow adds the logo under view when height leaves room for it.
func withLogoBelow(view string, height int) string {
	view = strings.TrimRight(view, "\n")
	block := logoLines()
	if strings.Count(view, "\n")+1+1+len(block) > height {
		return view
	}
	return view + "\n\n" + indent(block)
}

func indent(lines []string) string {
	for i := range lines {
		lines[i] = " " + lines[i]
	}
	return strings.Join(lines, "\n")
}

func (m *settingsMenu) View() string {
	v := m.list.View()
	switch logoMock {
	case "a":
		return withSignature(v, m.width)
	case "b":
		return withLogoBelow(v, m.height)
	case "c":
		return withCorner(v, m.width)
	}
	return v
}
