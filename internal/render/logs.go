package render

import (
	"regexp"
	"strings"
	"sync"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/spar/dpad/internal/docker"
)

// StableNameStyle keeps dynamic source colors stable without retaining names.
func StableNameStyle(name string) lipgloss.Style {
	hash := uint32(2166136261)
	for i := range len(name) {
		hash = (hash ^ uint32(name[i])) * 16777619
	}
	return paletteStyle(int(hash % uint32(len(active.Names))))
}

const logTimeLayout = "2006-01-02T15:04:05.000"

type Level int

const (
	LevelNone Level = iota
	LevelDebug
	LevelInfo
	LevelWarn
	LevelError
)

var levelPatterns = []*regexp.Regexp{
	regexp.MustCompile(`"(?:level|severity|lvl)"\s*:\s*"(\w+)"`),              // JSON
	regexp.MustCompile(`\b(?:level|severity|lvl)=["']?(\w+)`),                 // logfmt
	regexp.MustCompile(`\[(emerg|alert|crit|error|warn|notice|info|debug)\]`), // nginx/apache
	regexp.MustCompile(`\b(FATAL|PANIC|CRITICAL|CRIT|ERROR|ERR|WARNING|WARN|INFO|NOTICE|DEBUG|TRACE)\b`),
}

// logKey finds "key=" at the start of a line or after a space.
var logKey = regexp.MustCompile(`(?:^|\s)([A-Za-z_][\w.-]*=)`)

// logClock finds the time a restructured JSON line starts with.
var logClock = regexp.MustCompile(`^\d\d:\d\d:\d\d\.\d{3} `)

// DetectLevel finds the log level of a line and the byte span of the token
// that indicated it (start == end == -1 if none).
func DetectLevel(line string) (Level, int, int) {
	for _, re := range levelPatterns {
		if m := re.FindStringSubmatchIndex(line); m != nil {
			if lvl := parseLevel(line[m[2]:m[3]]); lvl != LevelNone {
				return lvl, m[2], m[3]
			}
		}
	}
	return LevelNone, -1, -1
}

func parseLevel(s string) Level {
	switch strings.ToLower(s) {
	case "fatal", "panic", "critical", "crit", "error", "err", "emerg", "alert":
		return LevelError
	case "warning", "warn":
		return LevelWarn
	case "info", "notice", "information":
		return LevelInfo
	case "debug", "trace":
		return LevelDebug
	}
	return LevelNone
}

func levelStyles(l Level) (token, text lipgloss.Style) {
	switch l {
	case LevelError:
		return fg(active.Logs.Error.C()).Bold(true), lipgloss.NewStyle()
	case LevelWarn:
		return fg(active.Logs.Warn.C()).Bold(true), lipgloss.NewStyle()
	case LevelInfo:
		return fg(active.Logs.Info.C()).Bold(true), lipgloss.NewStyle()
	case LevelDebug:
		return fg(active.Logs.Debug.C()), Dim
	}
	return lipgloss.NewStyle(), lipgloss.NewStyle()
}

// LogLine renders a log line with level highlighting and grep matches.
// prefixWidth > 0 adds an aligned container-name prefix in nameStyle.
func LogLine(l docker.LogLine, nameStyle lipgloss.Style, prefixWidth int, timestamps bool, grep *regexp.Regexp) string {
	var b strings.Builder
	if prefixWidth > 0 {
		b.WriteString(nameStyle.Render(l.Container + strings.Repeat(" ", max(0, prefixWidth-len(l.Container)))))
		sep := Dim.Render(" │ ")
		if l.Stderr {
			sep = fg(active.Logs.Error.C()).Render(" ┃ ")
		}
		b.WriteString(sep)
	} else if l.Stderr {
		b.WriteString(fg(active.Logs.Error.C()).Render("┃ "))
	}
	if timestamps && !l.Time.IsZero() {
		b.WriteString(Dim.Render(l.Time.Local().Format(logTimeLayout)) + " ")
	}
	b.WriteString(highlight(l.Text, grep))
	return b.String()
}

// PlainLogLine is LogLine without styling, for saving logs to a file. The
// container's own escape sequences are dropped too.
func PlainLogLine(l docker.LogLine, prefixWidth int, timestamps bool) string {
	var b strings.Builder
	if prefixWidth > 0 {
		b.WriteString(l.Container + strings.Repeat(" ", max(0, prefixWidth-len(l.Container))) + " | ")
	}
	if timestamps && !l.Time.IsZero() {
		b.WriteString(l.Time.Local().Format(logTimeLayout) + " ")
	}
	b.WriteString(ansi.Strip(l.Text))
	return b.String()
}

// LogLineWidth is the display width LogLine gives l, where textWidth is the
// width of l.Text. It lets callers lay lines out without styling them.
func LogLineWidth(l docker.LogLine, prefixWidth int, timestamps bool, textWidth int) int {
	w := textWidth
	if prefixWidth > 0 {
		w += max(prefixWidth, ansi.StringWidth(l.Container)) + 3
	} else if l.Stderr {
		w += 2
	}
	if timestamps && !l.Time.IsZero() {
		w += len(logTimeLayout) + 1
	}
	return w
}

// prefixCache holds, per level, the escape sequences highlight opens each
// kind of run with, for the theme generation they were made from.
var prefixCache struct {
	sync.Mutex
	generation int
	byLevel    [LevelError + 1][4]string
	made       [LevelError + 1]bool
}

func highlightPrefixes(l Level) [4]string {
	prefixCache.Lock()
	defer prefixCache.Unlock()
	if prefixCache.generation != generation {
		prefixCache.generation, prefixCache.made = generation, [LevelError + 1]bool{}
	}
	if !prefixCache.made[l] {
		token, text := levelStyles(l)
		prefixCache.byLevel[l] = [4]string{sgrPrefix(text), sgrPrefix(Dim), sgrPrefix(token), sgrPrefix(Match)}
		prefixCache.made[l] = true
	}
	return prefixCache.byLevel[l]
}

// highlight styles text by priority: grep match > level token > line tint.
func highlight(text string, grep *regexp.Regexp) string {
	const (
		base = iota
		key
		token
		match
	)
	lvl, ts, te := DetectLevel(text)
	marks := make([]byte, len(text))
	// logfmt keys are dimmed so the values stand out.
	for _, m := range logKey.FindAllStringSubmatchIndex(text, -1) {
		for i := m[2]; i < m[3]; i++ {
			marks[i] = key
		}
	}
	if m := logClock.FindStringIndex(text); m != nil {
		for i := m[0]; i < m[1]; i++ {
			marks[i] = key
		}
	}
	for i := ts; i >= 0 && i < te; i++ {
		marks[i] = token
	}
	if grep != nil {
		for _, m := range grep.FindAllStringIndex(text, -1) {
			for i := m[0]; i < m[1]; i++ {
				marks[i] = match
			}
		}
	}
	pre := highlightPrefixes(lvl)

	var b strings.Builder
	for start := 0; start < len(text); {
		end := start
		for end < len(text) && marks[end] == marks[start] {
			end++
		}
		// The same output as Style.Render, tabs included, without rendering
		// a style for each of a line's many runs.
		seg := strings.ReplaceAll(text[start:end], "\t", "    ")
		if p := pre[marks[start]]; p != "" {
			b.WriteString(p + seg + "\x1b[m")
		} else {
			b.WriteString(seg)
		}
		start = end
	}
	return b.String()
}
