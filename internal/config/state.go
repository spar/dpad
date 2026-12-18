package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"go.yaml.in/yaml/v3"
)

// state is what dpad remembers between runs, kept in state.yaml next to the
// config file so that dotfiles holding config.yaml don't change on every run.
type state struct {
	Launches int `yaml:"launches"`
}

// CountLaunch records one more TUI launch and returns how many came before
// it: 0 on the first run.
func CountLaunch() (int, error) {
	path, err := Path()
	if err != nil {
		return 0, err
	}
	path = filepath.Join(filepath.Dir(path), "state.yaml")
	var s state
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return 0, err
	default:
		// A damaged file counts as a run that already happened, so it never
		// brings the welcome back.
		if yaml.Unmarshal(data, &s) != nil || s.Launches < 1 {
			s.Launches = 1
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return s.Launches, err
	}
	return s.Launches, os.WriteFile(path, []byte("launches: "+strconv.Itoa(s.Launches+1)+"\n"), 0o644)
}
