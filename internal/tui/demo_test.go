package tui

import "github.com/spar/dpad/internal/demo"

// The browser demo builds only for GOOS=js, so check here that its client
// still satisfies the TUI.
var _ dockerClient = (*demo.Client)(nil)
