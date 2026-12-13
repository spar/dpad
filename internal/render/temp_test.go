package render

import (
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestTempColorsFollowTheChipLimit(t *testing.T) {
	for _, tc := range []struct {
		c, limit float64
		want     paint
	}{
		{54, 80, usagePaint().low},
		{65, 80, usagePaint().medium},
		{80, 80, usagePaint().high},
		{88, 100, usagePaint().medium},
	} {
		if got := Temp(tc.c, tc.limit); got != tc.want.wrap(ansi.Strip(got)) {
			t.Errorf("Temp(%v, %v) = %q, wrong color", tc.c, tc.limit, got)
		}
	}
	if got := ansi.Strip(Temp(53.6, 80)); got != "54°C" {
		t.Errorf("Temp text = %q", got)
	}
	if got := ansi.Strip(TempGauge(54, 80, 8)); got != "■■■■■■■■" || ansi.StringWidth(TempGauge(140, 80, 8)) != 8 {
		t.Errorf("TempGauge = %q", got)
	}
}
