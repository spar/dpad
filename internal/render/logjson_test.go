package render

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func TestStructuredLogReadsLikeAPlainLine(t *testing.T) {
	at := time.Date(2026, 12, 13, 9, 3, 44, 68_000_000, time.Local)
	ts := float64(at.UnixNano()) / 1e9
	for _, c := range []struct{ in, want string }{
		{`{"ts": ` + strings.TrimRight(strings.TrimRight(ftoa(ts), "0"), ".") + `, "level": "error", "msg": "payment gateway timeout", "order_id": 97, "amount": 322.87}`,
			"09:03:44.068 ERROR payment gateway timeout  order_id=97 amount=322.87"},
		{`{"time":"2026-12-13T09:03:44.068Z","level":"info","message":"ok","user":{"id":1},"note":"two words"}`,
			time.Date(2026, 12, 13, 9, 3, 44, 68_000_000, time.UTC).Local().Format("15:04:05.000") + ` INFO  ok  user={"id":1} note="two words"`},
		{`{"severity":"WARN","msg":"slow","ts":"yesterday"}`, `WARN  slow  ts=yesterday`},
	} {
		got, ok := StructuredLog(c.in)
		if !ok || got != c.want {
			t.Errorf("StructuredLog(%s) = %q, %v; want %q", c.in, got, ok, c.want)
		}
	}
	for _, in := range []string{`not json`, `{"a": 1}`, `{"msg": "cut`, `["msg"]`, `{}`} {
		if got, ok := StructuredLog(in); ok || got != in {
			t.Errorf("StructuredLog(%q) = %q, %v; want it unchanged", in, got, ok)
		}
	}
}

func ftoa(f float64) string { return strconv.FormatFloat(f, 'f', 6, 64) }

func TestLogLineColorsOnlyTheLevelWord(t *testing.T) {
	text := "time=12:00 level=error msg=boom"
	got := highlight(text, nil)
	if ansi.Strip(got) != text {
		t.Fatalf("highlight changed the text: %q", ansi.Strip(got))
	}
	token, _ := levelStyles(LevelError)
	if !strings.Contains(got, token.Render("error")) || strings.Contains(got, fg(active.Logs.Error.C()).Render(" msg=")) {
		t.Errorf("want only the level word in the error color: %q", got)
	}
	if !strings.Contains(got, Dim.Render("msg=")) {
		t.Errorf("logfmt keys should be dim: %q", got)
	}
}
