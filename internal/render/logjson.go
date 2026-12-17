package render

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"
)

var (
	jsonLevelKeys = []string{"level", "severity", "lvl", "levelname"}
	jsonMsgKeys   = []string{"msg", "message"}
	jsonTimeKeys  = []string{"ts", "time", "timestamp", "@timestamp"}
)

// StructuredLog rewrites a JSON object log line as "time LEVEL message
// key=value ...", keeping the other keys in their order, so a JSON logger
// reads like a plain one. ok is false when text isn't a JSON object.
func StructuredLog(text string) (string, bool) {
	trimmed := strings.TrimSpace(text)
	if len(trimmed) < 2 || trimmed[0] != '{' || trimmed[len(trimmed)-1] != '}' {
		return text, false
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return text, false
	}
	type field struct{ key, value string }
	var fields []field
	var level, msg, when string
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return text, false
		}
		key, _ := t.(string)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return text, false
		}
		value := jsonValue(raw)
		lower := strings.ToLower(key)
		switch {
		case level == "" && contains(jsonLevelKeys, lower):
			level = strings.ToUpper(value)
		case msg == "" && contains(jsonMsgKeys, lower):
			if json.Unmarshal(raw, &msg) != nil {
				msg = value
			}
		case when == "" && contains(jsonTimeKeys, lower) && logTime(raw) != "":
			when = logTime(raw)
		default:
			fields = append(fields, field{key, value})
		}
	}
	if level == "" && msg == "" {
		return text, false
	}
	var b strings.Builder
	if when != "" {
		b.WriteString(when + " ")
	}
	if level != "" {
		b.WriteString(level + strings.Repeat(" ", max(5-len(level), 0)) + " ")
	}
	b.WriteString(msg)
	for i, f := range fields {
		sep := " "
		if i == 0 {
			sep = "  "
		}
		b.WriteString(sep + f.key + "=" + f.value)
	}
	return strings.TrimRight(b.String(), " "), true
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// jsonValue shows a string bare unless it has spaces, and anything else as
// compact JSON.
func jsonValue(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if s == "" || strings.ContainsAny(s, " \t\"=") {
			return strconv.Quote(s)
		}
		return s
	}
	var out bytes.Buffer
	if json.Compact(&out, raw) == nil {
		return out.String()
	}
	return string(raw)
}

// logTime turns an epoch number (seconds or milliseconds) or an RFC 3339
// string into local "15:04:05.000", or "" when it is neither.
func logTime(raw json.RawMessage) string {
	const layout = "15:04:05.000"
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		f, err := n.Float64()
		if err != nil {
			return ""
		}
		switch {
		case f > 1e11 && f < 1e14:
			f /= 1000
		case f < 1e9 || f >= 1e11:
			return ""
		}
		sec, frac := math.Modf(f)
		return time.Unix(int64(sec), int64(frac*1e9)).Local().Format(layout)
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t.Local().Format(layout)
		}
	}
	return ""
}
