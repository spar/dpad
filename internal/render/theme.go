// Package render holds colors, formatting helpers and the ANSI-aware table
// renderer shared by the CLI commands and the TUI.
package render

import (
	"image/color"
	"io"
	"os"
	"regexp"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/spar/dpad/internal/theme"
)

// Styles derived from the active theme; ApplyTheme sets them.
var (
	Header   lipgloss.Style
	Dim      lipgloss.Style
	Bold     = lipgloss.NewStyle().Bold(true)
	Selected = lipgloss.NewStyle().Reverse(true)
	Match    lipgloss.Style
	Error    lipgloss.Style
	Warn     lipgloss.Style
	Accent   lipgloss.Style
	Success  lipgloss.Style
	Brand    lipgloss.Style
)

var (
	active          *theme.Theme
	generation      int
	defaultHeader   lipgloss.Style
	defaultSelected = Selected
	// barOn and barOff wrap a usage bar inside the selected row so the bar
	// keeps its own colors; barBg is laid under the bar's styled runs.
	barOn, barOff, barBg = "\x1b[27m", "\x1b[7m", ""
	// termFg and termBg are the terminal's own colors, when it reports them.
	termFg, termBg color.Color
	// rowTint opens a selected table row with a faint background when the
	// colors under it are known; empty means rows use Selected instead.
	rowTint, gutterMark string
)

// TableGutter gives tables a one-column left margin, where the selected row
// shows an accent mark. The TUI sets it; CLI output stays flush.
var TableGutter bool

// SetTerminalForeground and SetTerminalBackground record the colors the
// terminal reports, so a selected row can be a faint blend of the two.
func SetTerminalForeground(c color.Color) { termFg = c }
func SetTerminalBackground(c color.Color) { termBg = c }

// selectionTint is 16% of the way from the background to the foreground,
// from the theme's own colors or else the terminal's.
func selectionTint() color.Color {
	fgc, bgc := active.Terminal.Foreground.C(), active.Terminal.Background.C()
	if fgc == nil {
		fgc = termFg
	}
	if bgc == nil {
		bgc = termBg
	}
	if fgc == nil || bgc == nil {
		return nil
	}
	fr, fg, fb, _ := fgc.RGBA()
	br, bg, bb, _ := bgc.RGBA()
	mix := func(f, b uint32) uint8 { return uint8((b*84 + f*16) / 100 >> 8) }
	return color.RGBA{mix(fr, br), mix(fg, bg), mix(fb, bb), 0xff}
}

func init() { ApplyTheme(theme.Default()) }

// ApplyTheme makes t the theme every style is drawn from.
func ApplyTheme(t *theme.Theme) {
	active = t
	generation++
	ui := t.UI
	defaultHeader = fg(ui.Header.C()).Bold(true)
	Header = defaultHeader
	Dim = fg(ui.Dim.C())
	Match = fg(ui.MatchText.C()).Background(ui.MatchBackground.C())
	Error = fg(ui.Error.C()).Bold(true)
	Warn = fg(ui.Warning.C())
	Accent = fg(ui.Accent.C()).Bold(true)
	Success = fg(ui.Success.C())
	Brand = fg(ui.Brand.C()).Bold(true)
}

// Theme returns the active theme.
func Theme() *theme.Theme { return active }

// ThemeGeneration changes whenever the theme does, so views can tell when
// text they cached was styled with an older theme.
func ThemeGeneration() int { return generation }

// SetAccent tints table headers and the selected row with c, or restores the
// defaults when c is nil. The selected row keeps reverse video when color is
// off, since a background alone would vanish.
func SetAccent(c color.Color) {
	Header, Selected = defaultHeader, defaultSelected
	barOn, barOff, barBg = "\x1b[27m", "\x1b[7m", ""
	if c == nil {
		return
	}
	Header = lipgloss.NewStyle().Bold(true).Foreground(c)
	if colorDisabled {
		return
	}
	Selected = OnAccent(c)
	barBg = sgrPrefix(lipgloss.NewStyle().Background(c))
	barOn, barOff = "\x1b[m"+barBg, sgrPrefix(Selected)
	// SetAccent runs every frame; the tint only changes with its inputs.
	if key := (tintKey{c, termFg, termBg, generation}); key != lastTint {
		lastTint, rowTint, gutterMark = key, "", ""
		if tint := selectionTint(); tint != nil {
			rowTint = sgrPrefix(lipgloss.NewStyle().Background(tint).Bold(true))
			gutterMark = lipgloss.NewStyle().Foreground(c).Background(tint).Render("▌")
		}
	}
}

type tintKey struct {
	accent, fg, bg color.Color
	generation     int
}

var lastTint tintKey

// DimLine dims s and keeps it dim after any styled text inside it, whose
// reset would otherwise switch the dimming off for the rest of the line.
func DimLine(s string) string {
	if pre := sgrPrefix(Dim); pre != "" {
		s = strings.ReplaceAll(s, "\x1b[m", "\x1b[m"+pre)
	}
	return Dim.Render(s)
}

// StatusLine dims s like DimLine, but sets its numbers in bold, so counts
// and totals stand out from the words around them. Numbers inside text
// that is already styled keep that style.
func StatusLine(s string) string {
	pre := sgrPrefix(Dim)
	if pre != "" {
		s = strings.ReplaceAll(s, "\x1b[m", "\x1b[m"+pre)
	}
	var b strings.Builder
	styled := false
	for s != "" {
		if loc := sgrSeq.FindStringIndex(s); loc != nil && loc[0] == 0 {
			seq := s[:loc[1]]
			switch seq {
			case "\x1b[m", "\x1b[0m":
				styled = false
			case pre:
			default:
				styled = true
			}
			b.WriteString(seq)
			s = s[loc[1]:]
			continue
		}
		text := s
		if loc := sgrSeq.FindStringIndex(s); loc != nil {
			text = s[:loc[0]]
		}
		if styled {
			b.WriteString(text)
		} else {
			b.WriteString(boldNumbers(text, pre))
		}
		s = s[len(text):]
	}
	return Dim.Render(b.String())
}

// StatusKey sets a key in bold in the terminal's own foreground, so it stands
// out from the dimmed StatusLine around it.
func StatusKey(k string) string {
	if ColorDisabled() {
		return Bold.Render(k)
	}
	return "\x1b[39m" + Bold.Render(k)
}

var (
	sgrSeq     = regexp.MustCompile(`\x1b\[[0-9;:]*m`)
	statusNums = regexp.MustCompile(`[0-9]+(?:\.[0-9]+)*(?:%|[KMGTP]?i?B|[kKMGT])?`)
)

// boldNumbers bolds the numbers in text that stand alone, such as 55, 9.5%,
// 3.8GiB or each side of 3/55, but not the digits in v29, a1b2 or 05:14.
func boldNumbers(text, dim string) string {
	var b strings.Builder
	last := 0
	for _, m := range statusNums.FindAllStringIndex(text, -1) {
		if !standsAlone(text, m[0], m[1]) {
			continue
		}
		b.WriteString(text[last:m[0]])
		b.WriteString("\x1b[m" + Bold.Render(text[m[0]:m[1]]) + dim)
		last = m[1]
	}
	b.WriteString(text[last:])
	return b.String()
}

func standsAlone(text string, start, end int) bool {
	if start > 0 && !strings.ContainsRune(" (/", rune(text[start-1])) {
		return false
	}
	return end == len(text) || strings.ContainsRune(" )/,", rune(text[end]))
}

// OnAccent is text on a filled accent background, as in the active tab.
func OnAccent(c color.Color) lipgloss.Style { return fg(active.UI.OnAccent.C()).Background(c) }

// sgrPrefix returns the escape sequence s opens a rendered string with.
func sgrPrefix(s lipgloss.Style) string {
	const mark = "\uE000"
	pre, _, _ := strings.Cut(s.Render(mark), mark)
	return pre
}

// Out is stdout for CLI output. Styles always render full ANSI; Out adapts
// it to the terminal, downsampling colors and stripping all styling when
// stdout isn't a terminal, so piped output stays plain.
var Out = colorprofile.NewWriter(os.Stdout, os.Environ())

// colorDisabled records that the user turned color off; see ColorDisabled.
var colorDisabled bool

// SetupColor turns styling off for CLI output when requested or when
// NO_COLOR is set.
func SetupColor(disable bool) {
	if disable || os.Getenv("NO_COLOR") != "" {
		Out.Profile = colorprofile.NoTTY
		colorDisabled = true
	}
}

// ColorDisabled reports whether SetupColor turned color off.
func ColorDisabled() bool { return colorDisabled }

// NewWriter returns a writer to w that adapts styling like Out. Write whole
// lines to it: escape sequences split across writes aren't recognized.
func NewWriter(w io.Writer) io.Writer {
	return &colorprofile.Writer{Forward: w, Profile: Out.Profile}
}

// fg is a style with foreground c; nil keeps the terminal's color.
func fg(c color.Color) lipgloss.Style {
	if c == nil {
		return lipgloss.NewStyle()
	}
	return lipgloss.NewStyle().Foreground(c)
}

// StateStyle colors a container state; exitCode only matters for "exited".
func StateStyle(state string, exitCode int) lipgloss.Style {
	st := active.States
	switch state {
	case "running":
		return fg(st.Running.C())
	case "exited":
		if exitCode != 0 {
			return fg(st.Failed.C())
		}
		return fg(st.Exited.C())
	case "paused":
		return fg(st.Paused.C())
	case "restarting":
		return fg(st.Restarting.C())
	case "created":
		return fg(st.Created.C())
	case "dead":
		return fg(st.Dead.C()).Bold(true)
	default:
		return fg(st.Exited.C())
	}
}

// HealthBadge renders a short health marker, or "" when there is no healthcheck.
func HealthBadge(status string) string {
	h := active.Health
	switch status {
	case "healthy":
		return fg(h.Healthy.C()).Render("♥ healthy")
	case "unhealthy":
		return fg(h.Unhealthy.C()).Bold(true).Render("✗ unhealthy")
	case "starting":
		return fg(h.Starting.C()).Render("… starting")
	}
	return ""
}

// HealthDot is a dot in the health color, or a space for a container
// without a healthcheck.
func HealthDot(status string) string {
	h := active.Health
	switch status {
	case "healthy":
		return fg(h.Healthy.C()).Render("●")
	case "unhealthy":
		return fg(h.Unhealthy.C()).Render("●")
	case "starting":
		return fg(h.Starting.C()).Render("●")
	}
	return " "
}

// PercentStyle colors a usage percentage: low <50, medium <80, high otherwise.
func PercentStyle(p float64) lipgloss.Style {
	u := active.Usage
	switch {
	case p < 50:
		return fg(u.Low.C())
	case p < 80:
		return fg(u.Medium.C())
	default:
		return fg(u.High.C()).Bold(true)
	}
}

// Sparkline is the style of the Stats history sparklines.
func Sparkline() lipgloss.Style { return fg(active.Usage.Sparkline.C()) }

func portsStyle() lipgloss.Style { return fg(active.Columns.Ports.C()) }
func tagStyle() lipgloss.Style   { return fg(active.Columns.Tag.C()) }

// Bar renders a fixed-width usage bar for a 0–100 percentage.
func Bar(p float64, width int) string {
	if p < 0 {
		p = 0
	}
	if p > 100 {
		p = 100
	}
	n := int(p/100*float64(width) + 0.5)
	return percentPaint(p).wrap(strings.Repeat("█", n)) + usagePaint().track.wrap(strings.Repeat("░", width-n))
}

func paletteStyle(i int) lipgloss.Style {
	names := active.Names
	return fg(names[i%len(names)].C())
}

// NameColors hands out palette colors in order of first use, so a handful of
// containers shown together never share a color (unlike hashing).
type NameColors map[string]int

func (n NameColors) Style(name string) lipgloss.Style {
	i, ok := n[name]
	if !ok {
		i = len(n)
		n[name] = i
	}
	return paletteStyle(i)
}

// Swatch previews t in a few cells: its tab accents, then success, warning
// and error.
func Swatch(t *theme.Theme) string {
	colors := append(t.TabAccents(), t.UI.Success.C(), t.UI.Warning.C(), t.UI.Error.C())
	var b strings.Builder
	for i, c := range colors {
		if i == len(colors)-3 {
			b.WriteByte(' ')
		}
		b.WriteString(fg(c).Render("██"))
	}
	return b.String()
}

// Foreground is a style with foreground c from the theme; nil keeps the
// terminal's color.
func Foreground(c color.Color) lipgloss.Style { return fg(c) }

// PortsStyle is the style of published ports.
func PortsStyle() lipgloss.Style { return portsStyle() }
