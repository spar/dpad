//go:build wincontainers

package docker

import (
	"context"
	"slices"
	"testing"
	"time"
)

// TestWindowsContainerTop reads docker top from a running Windows container
// named win-top, which the windows-top workflow starts. Run it with
// go test -tags wincontainers.
func TestWindowsContainerTop(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	procs, err := c.Processes(ctx, "win-top")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("titles: %q", procs.Titles)
	for _, row := range procs.Rows {
		t.Logf("row: %q", row)
		if len(row) != len(procs.Titles) {
			t.Errorf("row has %d fields for %d titles", len(row), len(procs.Titles))
		}
	}
	if len(procs.Rows) == 0 || !slices.Contains(procs.Titles, "PID") {
		t.Fatalf("unexpected top: %+v", procs)
	}
}
