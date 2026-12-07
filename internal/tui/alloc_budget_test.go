//go:build !race

package tui

import (
	"testing"

	"github.com/spar/dpad/internal/render"
)

// Allocation budgets for the paths that run on every key press and every
// stats tick. Allocations per run barely depend on the machine, so these fail
// the same way everywhere. If a change needs more on purpose, raise the
// budget in the same pull request and say why; `make perf` shows the timing.
func TestAllocationBudgets(t *testing.T) {
	for _, tc := range []struct {
		name   string
		budget float64
		run    func() func()
	}{
		{"key press, Containers, 1,000 containers", 340, func() func() { return keyPress(t, 0) }},
		{"key press, Projects, 1,000 containers", 360, func() func() { return keyPress(t, 3) }},
		{"key press, Volumes, 1,000 containers", 290, func() func() { return keyPress(t, 5) }},
		{"stats tick, Containers, 1,000 containers, braille", 1320, func() func() {
			v := usageView(1000, render.GraphBraille)
			return func() { v.Update(statsTickMsg{}); v.View() }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := testing.AllocsPerRun(50, tc.run())
			if got > tc.budget {
				t.Errorf("%.0f allocations per run, budget %.0f", got, tc.budget)
			}
		})
	}
}

func keyPress(t *testing.T, tab int) func() {
	a := navigationApp(t, tab)
	for range 100 {
		a.handleKey(key("j"))
	}
	i := 0
	return func() {
		k := "j"
		if i%20 >= 10 {
			k = "k"
		}
		a.handleKey(key(k))
		a.View()
		i++
	}
}
