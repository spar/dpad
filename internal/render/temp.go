package render

import (
	"fmt"
	"strings"
)

// tempLevel maps a temperature onto the usage colors: low until 15°C below
// the limit where the chip says it runs hot, medium up to it, high past it.
func tempLevel(c, limit float64) float64 {
	switch {
	case c >= limit:
		return 100
	case c >= limit-15:
		return 60
	}
	return 0
}

// TempGauge draws a temperature on a 0–100°C scale, colored by how close it
// is to limit.
func TempGauge(c, limit float64, width int) string {
	n := int(min(max(c, 0), 100)/100*float64(width) + 0.5)
	track := "■"
	if ColorDisabled() {
		track = "·"
	}
	return percentPaint(tempLevel(c, limit)).wrap(strings.Repeat("■", n)) + usagePaint().track.wrap(strings.Repeat(track, width-n))
}

// Temp formats a temperature such as 54°C in its level's color.
func Temp(c, limit float64) string {
	st := PercentStyle(tempLevel(c, limit))
	if c < limit {
		st = st.UnsetBold()
	}
	return st.Render(fmt.Sprintf("%.0f°C", c))
}
