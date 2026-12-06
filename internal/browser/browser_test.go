package browser

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestCommand(t *testing.T) {
	const u = "http://192.168.50.214:8080/?a=1&b=2"
	for goos, want := range map[string][]string{
		"darwin":  {"open", u},
		"windows": {"rundll32", "url.dll,FileProtocolHandler", u},
		"linux":   {"xdg-open", u},
		"freebsd": {"xdg-open", u},
	} {
		c := command(goos, u)
		got := append([]string{strings.TrimSuffix(filepath.Base(c.Path), ".exe")}, c.Args[1:]...)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", goos, got, want)
		}
	}
}

// The handler has to exist where dp runs; CI covers Windows and macOS.
func TestHandlerIsInstalled(t *testing.T) {
	name := command(runtime.GOOS, "").Args[0]
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		t.Skip("xdg-open is optional on Linux")
	}
	if _, err := exec.LookPath(name); err != nil {
		t.Fatalf("%s not found: %v", name, err)
	}
}
