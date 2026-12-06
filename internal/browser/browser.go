// Package browser opens a URL or local file with the desktop's default handler.
package browser

import (
	"io"
	"os/exec"
	"runtime"
)

// command is the handler for goos. On Windows, rundll32's FileProtocolHandler
// opens URLs and paths without cmd /c start, whose parser treats & in a URL
// as a command separator.
func command(goos, target string) *exec.Cmd {
	switch goos {
	case "darwin":
		return exec.Command("open", target)
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	}
	return exec.Command("xdg-open", target)
}

// Open starts the handler and returns once it has started.
func Open(target string) error {
	c := command(runtime.GOOS, target)
	c.Stdout, c.Stderr = io.Discard, io.Discard
	if err := c.Start(); err != nil {
		return err
	}
	go func() { _ = c.Wait() }()
	return nil
}
