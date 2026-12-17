package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCountLaunchCountsNextToTheConfigFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dpad")
	t.Setenv("DPAD_CONFIG", filepath.Join(dir, "config.yaml"))
	for want := range 3 {
		n, err := CountLaunch()
		if err != nil || n != want {
			t.Fatalf("launch %d: CountLaunch() = %d, %v", want, n, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "config.yaml")); !os.IsNotExist(err) {
		t.Errorf("CountLaunch created config.yaml: %v", err)
	}
}

func TestCountLaunchTreatsADamagedFileAsNotTheFirstRun(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DPAD_CONFIG", filepath.Join(dir, "config.yaml"))
	if err := os.WriteFile(filepath.Join(dir, "state.yaml"), []byte("launches: [oops"), 0o644); err != nil {
		t.Fatal(err)
	}
	if n, err := CountLaunch(); err != nil || n == 0 {
		t.Fatalf("CountLaunch() = %d, %v; want a later run", n, err)
	}
}
