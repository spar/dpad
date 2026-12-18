// Package config loads the optional dpad configuration file.
package config

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Config is the contents of config.yaml. A missing file is the zero Config
// with Mouse on.
type Config struct {
	Mouse           *bool                     `yaml:"mouse"`
	CustomCommands  []CustomCommand           `yaml:"customCommands"`
	ComposeProjects map[string]ComposeProject `yaml:"composeProjects"`
	// Theme names the color theme; see docs/themes.md.
	Theme string `yaml:"theme"`
	// Editor is the command that edits Compose files, such as "nano" or
	// "code --wait", or "builtin" for dpad's own editor. Empty means
	// $VISUAL, then $EDITOR, then the built-in editor.
	Editor string `yaml:"editor"`
	// CPUGraph is how the Containers tab draws CPU: braille, bars, meter, or
	// off to hide the CPU and memory columns. Empty means braille.
	CPUGraph string `yaml:"cpuGraph"`
	// Icons puts a Nerd Font icon before container names: auto (only in
	// terminals that ship the glyphs), nerd, or off. Empty means auto.
	Icons string `yaml:"icons"`
	// HostPanel is off to hide the host and Docker usage rows on the
	// Containers tab. Empty means on.
	HostPanel string `yaml:"hostPanel"`
	// ProxyConfig is off to stop the Map screen and dp graph from running
	// read-only commands in reverse proxy containers to read their routes.
	// Empty means on.
	ProxyConfig string `yaml:"proxyConfig"`
	// UpdateCheck is off to stop the TUI from asking registries in the
	// background whether images have newer versions. Empty means on.
	UpdateCheck string `yaml:"updateCheck"`
	// LogsDir is where the log viewer saves logs; a leading ~ is the home
	// directory. Empty means the directory dp was started in.
	LogsDir string `yaml:"logsDir"`
	// Alerts is how the TUI signals a container turning unhealthy, running
	// out of memory or crash looping: on (bell and status line), notify
	// (also a desktop notification), or off. Empty means on.
	Alerts string `yaml:"alerts"`
	// AlertProjects limits alerts to these Compose projects. Empty means
	// every container.
	AlertProjects []string `yaml:"alertProjects"`
	// Tips is off to hide the welcome on the first run and the tips at the
	// right of the status line. Empty means on.
	Tips string `yaml:"tips"`
	// Hosts are the daemons the TUI watches at once when dp is started
	// without -H, DOCKER_HOST or DOCKER_CONTEXT.
	Hosts []Host `yaml:"hosts"`
}

// Host is one daemon in hosts: a saved Docker context or an endpoint such
// as ssh://me@server, with the name the HOST column shows.
type Host struct {
	Name    string `yaml:"name"`
	Context string `yaml:"context"`
	Host    string `yaml:"host"`
}

// ComposeProject holds per-project settings for Compose updates, keyed by
// Compose project name.
type ComposeProject struct {
	// Env is set while dpad runs Compose for the project, for variables a
	// wrapper script would normally export.
	Env map[string]string `yaml:"env"`
}

// MouseEnabled reports whether the TUI should capture the mouse.
func (c Config) MouseEnabled() bool { return c.Mouse == nil || *c.Mouse }

// CustomCommand is a user command bound to a key in the TUI.
type CustomCommand struct {
	Name    string `yaml:"name"`
	Key     string `yaml:"key"`
	Scope   string `yaml:"scope"`
	Command string `yaml:"command"`
	Attach  bool   `yaml:"attach"`
	Confirm bool   `yaml:"confirm"`

	// parts is Command split at its placeholders: literal text at even
	// indexes, a Vars field name at odd ones.
	parts []string
}

const (
	ScopeContainer = "container"
	ScopeProject   = "project"
)

// ReservedKeys are bound by the TUI and cannot be used by custom commands.
var ReservedKeys = []string{
	"q", "ctrl+c", "tab", "shift+tab", "left", "right", "up", "down", "h", "j", "k", "l",
	"/", "esc", "?", ":", "ctrl+p", "ctrl+r", "enter", "space", "pgup", "pgdown", "ctrl+u", "ctrl+d", "ctrl+a", "home", "end", "g", "G",
	"d", "e", "S", "x", "X", "R", "P", "K", "D", "u", "U", "N", "c", "C", "o", "I", "M", "y", "T", "F", "w", "L", "H", "J",
	"s", "r", "t", "v", "m", "n", "i", "p", "a",
	"1", "2", "3", "4", "5", "6", "7", "8", "9",
}

// Path returns where the config file is read from: $DPAD_CONFIG, else
// $XDG_CONFIG_HOME/dpad/config.yaml, else ~/.config/dpad/config.yaml
// (%AppData%\dpad\config.yaml on Windows).
func Path() (string, error) {
	if p := os.Getenv("DPAD_CONFIG"); p != "" {
		return p, nil
	}
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "dpad", "config.yaml"), nil
	}
	if runtime.GOOS == "windows" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(dir, "dpad", "config.yaml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "dpad", "config.yaml"), nil
}

// Load reads the config file. Invalid custom commands are left out and
// reported in the error, so the rest of the file still applies.
func Load() (Config, error) {
	path, err := Path()
	if err != nil {
		return Config{}, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, err
	}
	cfg, err := Parse(data)
	if err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

// Parse decodes and validates a config file's contents.
func Parse(data []byte) (Config, error) {
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return Config{}, err
	}
	var problems []error
	seen := map[string]string{}
	valid := cfg.CustomCommands[:0]
	for i, c := range cfg.CustomCommands {
		c.Scope = cmp.Or(c.Scope, ScopeContainer)
		label := c.Name
		if label == "" {
			label = fmt.Sprintf("custom command %d", i+1)
		}
		scopeKey := c.Scope + " " + c.Key
		switch {
		case c.Name == "":
			problems = append(problems, fmt.Errorf("%s: name is required", label))
			continue
		case c.Key == "":
			problems = append(problems, fmt.Errorf("%s: key is required", label))
			continue
		case slices.Contains(ReservedKeys, c.Key):
			problems = append(problems, fmt.Errorf("%s: key %q is already used by dpad", label, c.Key))
			continue
		case c.Scope != ScopeContainer && c.Scope != ScopeProject:
			problems = append(problems, fmt.Errorf("%s: scope must be %q or %q", label, ScopeContainer, ScopeProject))
			continue
		case strings.TrimSpace(c.Command) == "":
			problems = append(problems, fmt.Errorf("%s: command is required", label))
			continue
		case seen[scopeKey] != "":
			problems = append(problems, fmt.Errorf("%s: key %q is already used by %s", label, c.Key, seen[scopeKey]))
			continue
		}
		parts, err := parsePlaceholders(c.Command)
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", label, err))
			continue
		}
		c.parts = parts
		seen[scopeKey] = c.Name
		valid = append(valid, c)
	}
	cfg.CustomCommands = valid
	hosts := cfg.Hosts[:0]
	for i, h := range cfg.Hosts {
		if (h.Context == "") == (h.Host == "") {
			problems = append(problems, fmt.Errorf("hosts entry %d: set one of context or host", i+1))
			continue
		}
		hosts = append(hosts, h)
	}
	cfg.Hosts = hosts
	return cfg, errors.Join(problems...)
}

// Vars are the values a command can use, e.g. {{.ID}}. Each is inserted
// already quoted for the shell that runs the command.
type Vars struct {
	ID, Name, Image, Project, Service, WorkingDir string
}

func (v Vars) field(name string) string {
	switch name {
	case "ID":
		return v.ID
	case "Name":
		return v.Name
	case "Image":
		return v.Image
	case "Project":
		return v.Project
	case "Service":
		return v.Service
	}
	return v.WorkingDir
}

var placeholderNames = []string{"ID", "Name", "Image", "Project", "Service", "WorkingDir"}

// placeholder matches {{.Field}}, with optional spaces inside the braces.
var placeholder = regexp.MustCompile(`\{\{\s*\.([A-Za-z]+)\s*\}\}`)

// parsePlaceholders splits command at its placeholders. Only the plain
// {{.Field}} form is supported, not Go template actions: text/template's
// method lookup keeps every exported method in the binary, about 3 MB.
func parsePlaceholders(command string) ([]string, error) {
	var parts []string
	rest := command
	for {
		loc := placeholder.FindStringSubmatchIndex(rest)
		if loc == nil {
			break
		}
		name := rest[loc[2]:loc[3]]
		if !slices.Contains(placeholderNames, name) {
			return nil, fmt.Errorf("unknown placeholder {{.%s}}; use one of {{.%s}}", name, strings.Join(placeholderNames, "}}, {{."))
		}
		parts = append(parts, rest[:loc[0]], name)
		rest = rest[loc[1]:]
	}
	parts = append(parts, rest)
	for i := 0; i < len(parts); i += 2 {
		if strings.Contains(parts[i], "{{") {
			return nil, errors.New("only placeholders such as {{.ID}} can go inside {{ }}")
		}
	}
	return parts, nil
}

// Render fills in the command for the selected container or project.
func (c CustomCommand) Render(v Vars) string {
	var b strings.Builder
	for i, part := range c.parts {
		if i%2 == 0 {
			b.WriteString(part)
		} else {
			b.WriteString(quote(v.field(part)))
		}
	}
	return b.String()
}

// Shell returns the program and arguments that run a rendered command:
// sh on macOS and Linux, PowerShell on Windows.
func Shell(command string) []string {
	if runtime.GOOS == "windows" {
		return []string{"powershell.exe", "-NoProfile", "-Command", command}
	}
	return []string{"/bin/sh", "-c", command}
}

// quote makes s a single literal word. Both sh and PowerShell treat
// single-quoted text literally; only the quote itself needs escaping.
// PowerShell also ends a quoted string at typographic single quotes.
func quote(s string) string {
	if runtime.GOOS == "windows" {
		for _, q := range []string{"'", "\u2018", "\u2019", "\u201a", "\u201b"} {
			s = strings.ReplaceAll(s, q, q+q)
		}
		return "'" + s + "'"
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// SaveTheme sets theme: in the config file, creating the file if needed.
func SaveTheme(name string) error { return save("theme", name) }

// SaveEditor sets editor: in the config file; an empty command removes it.
func SaveEditor(command string) error { return save("editor", command) }

// SaveCPUGraph sets cpuGraph: in the config file.
func SaveCPUGraph(style string) error { return save("cpuGraph", style) }

// SaveHostPanel sets hostPanel: in the config file, or removes it when mode
// is empty.
func SaveHostPanel(mode string) error { return save("hostPanel", mode) }

// SaveProxyConfig sets proxyConfig: in the config file, or removes it when
// mode is empty.
func SaveProxyConfig(mode string) error { return save("proxyConfig", mode) }

// SaveUpdateCheck sets updateCheck: in the config file, or removes it when
// mode is empty.
func SaveUpdateCheck(mode string) error { return save("updateCheck", mode) }

// SaveIcons sets icons: in the config file.
func SaveIcons(mode string) error { return save("icons", mode) }

// SaveAlerts sets alerts: in the config file, or removes it when mode is
// empty.
func SaveAlerts(mode string) error { return save("alerts", mode) }

// SaveTips sets tips: in the config file, or removes it when mode is empty.
func SaveTips(mode string) error { return save("tips", mode) }

// SaveAlertProjects sets alertProjects: in the config file as a one-line
// list, or removes it when names is empty.
func SaveAlertProjects(names []string) error {
	if len(names) == 0 {
		return setKey("alertProjects", nil)
	}
	return setKey("alertProjects", names)
}

// save sets one top-level string key in the config file, or removes it when
// value is empty.
func save(key, value string) error {
	if value == "" {
		return setKey(key, nil)
	}
	return setKey(key, value)
}

// setKey sets one top-level key in the config file, or removes it when value
// is nil. It edits only that key's lines, so the rest of the file, comments
// included, stays as the user wrote it.
func setKey(key string, value any) error {
	path, err := Path()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var node yaml.Node
	if err := node.Encode(value); err != nil {
		return err
	}
	if node.Kind == yaml.SequenceNode {
		node.Style = yaml.FlowStyle
	}
	encoded, err := yaml.Marshal(&node)
	if err != nil {
		return err
	}
	line := key + ": " + strings.TrimSuffix(string(encoded), "\n")
	// The key's line and any indented or "- " lines under it, such as a
	// block list the user wrote.
	existing := regexp.MustCompile(`(?m)^` + key + `:.*(?:\n(?:[ \t]|-).*)*`)
	switch {
	case value == nil && !existing.Match(data):
		return nil
	case value == nil:
		data = regexp.MustCompile(existing.String()+`(\n|$)`).ReplaceAll(data, nil)
	case existing.Match(data):
		data = existing.ReplaceAllLiteral(data, []byte(line))
	default:
		if len(data) > 0 && data[len(data)-1] != '\n' {
			data = append(data, '\n')
		}
		data = append(data, line+"\n"...)
	}
	var check map[string]any
	err = yaml.Unmarshal(data, &check)
	if err != nil || fmt.Sprint(check[key]) != fmt.Sprint(value) {
		return fmt.Errorf("%s: could not set %s: %v; set it by hand", path, key, value)
	}
	mode := fs.FileMode(0o644)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.yaml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
