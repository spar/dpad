package tui

import (
	"context"
	"io"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/spar/dpad/internal/config"
)

// NewDemo builds the TUI for the browser demo, which reads keys from in and
// draws to out instead of a terminal.
func NewDemo(ctx context.Context, c dockerClient, cfg config.Config, in io.Reader, out io.Writer, width, height int) *tea.Program {
	app := newApp(ctx, c)
	app.terminal = "xterm.js"
	app.configure(cfg, nil)
	return tea.NewProgram(app,
		tea.WithContext(ctx), tea.WithFPS(60),
		tea.WithInput(in), tea.WithOutput(out),
		tea.WithEnvironment([]string{"TERM=xterm-256color", "COLORTERM=truecolor"}),
		tea.WithColorProfile(colorprofile.TrueColor),
		tea.WithWindowSize(width, height),
		tea.WithoutSignals(),
	)
}
