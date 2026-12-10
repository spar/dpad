package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestParseKeepsValidCommandsAndReportsTheRest(t *testing.T) {
	cfg, err := Parse([]byte(`
mouse: false
customCommands:
  - name: bash
    key: b
    command: docker exec -it {{.ID}} bash
    attach: true
  - name: compose ps
    key: b
    scope: project
    command: docker compose -p {{.Project}} ps
  - name: clash
    key: x
    command: echo
  - name: duplicate
    key: b
    command: echo
  - name: typo
    key: O
    command: echo {{.Bogus}}
  - name: wrong scope
    key: W
    scope: service
    command: echo
  - key: z
    command: echo
  - name: palette
    key: ":"
    command: echo
`))
	if cfg.MouseEnabled() {
		t.Error("mouse: false should turn the mouse off")
	}
	var names []string
	for _, c := range cfg.CustomCommands {
		names = append(names, c.Name+"/"+c.Scope)
	}
	if got := strings.Join(names, ","); got != "bash/container,compose ps/project" {
		t.Fatalf("valid commands = %s", got)
	}
	for _, want := range []string{`clash: key "x" is already used by dpad`, `duplicate: key "b" is already used by bash`, "typo:", "wrong scope: scope must be", "custom command 7: name is required", `palette: key ":" is already used by dpad`} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error %v should mention %q", err, want)
		}
	}
}

func TestMissingFileIsDefaults(t *testing.T) {
	t.Setenv("DPAD_CONFIG", filepath.Join(t.TempDir(), "none.yaml"))
	cfg, err := Load()
	if err != nil || !cfg.MouseEnabled() || len(cfg.CustomCommands) != 0 {
		t.Fatalf("cfg=%+v err=%v", cfg, err)
	}
}

func TestPathPrefersOverrideThenXDG(t *testing.T) {
	t.Setenv("DPAD_CONFIG", "/tmp/x.yaml")
	if p, _ := Path(); p != "/tmp/x.yaml" {
		t.Errorf("DPAD_CONFIG ignored: %s", p)
	}
	t.Setenv("DPAD_CONFIG", "")
	t.Setenv("XDG_CONFIG_HOME", "/xdg")
	if p, _ := Path(); p != filepath.Join("/xdg", "dpad", "config.yaml") {
		t.Errorf("XDG_CONFIG_HOME ignored: %s", p)
	}
}

func TestRenderQuotesValuesSoTheyStayOneWord(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	cfg, err := Parse([]byte("customCommands:\n  - {name: echo, key: O, command: 'printf %s {{.Service}}'}\n"))
	if err != nil {
		t.Fatal(err)
	}
	evil := `x'; touch pwned; echo '$(id)`
	line := cfg.CustomCommands[0].Render(Vars{Service: evil})
	args := Shell(line)
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = t.TempDir()
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != evil {
		t.Fatalf("output %q, want the value unchanged", out)
	}
	if _, err := os.Stat(filepath.Join(cmd.Dir, "pwned")); err == nil {
		t.Fatal("value was run as a command")
	}
}

func TestParseComposeProjectEnv(t *testing.T) {
	cfg, err := Parse([]byte(`
composeProjects:
  ci-runner:
    env:
      RUNNER_STACK: ci
`))
	if err != nil || cfg.ComposeProjects["ci-runner"].Env["RUNNER_STACK"] != "ci" {
		t.Fatal("per-project Compose env not parsed", cfg.ComposeProjects, err)
	}
}

func TestParseHosts(t *testing.T) {
	cfg, err := Parse([]byte(`
hosts:
  - context: colima
  - name: vps
    host: ssh://root@203.0.113.7
  - name: both
    context: x
    host: ssh://x
  - name: neither
`))
	want := []Host{{Context: "colima"}, {Name: "vps", Host: "ssh://root@203.0.113.7"}}
	if len(cfg.Hosts) != 2 || cfg.Hosts[0] != want[0] || cfg.Hosts[1] != want[1] {
		t.Errorf("hosts = %+v, want %+v", cfg.Hosts, want)
	}
	if err == nil || !strings.Contains(err.Error(), "hosts entry 3: set one of context or host") || !strings.Contains(err.Error(), "hosts entry 4") {
		t.Errorf("err = %v", err)
	}
}

func TestSaveTheme(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dpad", "config.yaml")
	t.Setenv("DPAD_CONFIG", path)
	if err := SaveTheme("amber"); err != nil {
		t.Fatal(err)
	}
	original := "# my settings\nmouse: false # keep the terminal's\ntheme: amber\ncustomCommands:\n  - name: top\n    key: T\n    command: docker top {{.ID}}\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveTheme("nord"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if want := strings.Replace(original, "theme: amber", "theme: nord", 1); string(got) != want {
		t.Errorf("file = %q, want %q", got, want)
	}
	if fi, _ := os.Stat(path); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600 kept", fi.Mode().Perm())
	}
	if err := os.WriteFile(path, []byte("mouse: false"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := SaveTheme("mono"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "mouse: false\ntheme: mono\n" {
		t.Errorf("appended file = %q", got)
	}
}

func TestSaveEditorQuotesWhenNeededAndRemoves(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("DPAD_CONFIG", path)
	if err := SaveEditor(""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("clearing an unset editor created the file")
	}
	if err := os.WriteFile(path, []byte("theme: nord\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"code --wait", "my-edit --title: dpad #1"} {
		if err := SaveEditor(command); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(path)
		if cfg, err := Parse(data); err != nil || cfg.Editor != command || cfg.Theme != "nord" {
			t.Fatalf("file %q parsed as %+v, %v", data, cfg, err)
		}
	}
	if err := SaveEditor(""); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "theme: nord\n" {
		t.Errorf("file = %q, want the editor line removed", got)
	}
}

func TestPlaceholders(t *testing.T) {
	for _, tc := range []struct{ command, want, err string }{
		{command: "docker top {{.ID}}", want: "docker top 'abc'"},
		{command: "cd {{ .WorkingDir }} && make {{.Service}}", want: "cd '/srv/shop' && make 'web'"},
		{command: "echo {{.Name}}{{.Image}} {{.Project}}", want: "echo 'web''nginx' 'shop'"},
		{command: "awk '{print $1}}' x", want: "awk '{print $1}}' x"},
		{command: "echo {{.Names}}", err: "unknown placeholder {{.Names}}"},
		{command: "echo {{if .ID}}x{{end}}", err: "only placeholders"},
		{command: "docker inspect -f '{{.State.Status}}' {{.ID}}", err: "only placeholders"},
		{command: "echo {{.ID}", err: "only placeholders"},
	} {
		parts, err := parsePlaceholders(tc.command)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%q: error %v, want %q", tc.command, err, tc.err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%q: %v", tc.command, err)
		}
		if runtime.GOOS == "windows" {
			continue
		}
		got := CustomCommand{parts: parts}.Render(Vars{ID: "abc", Name: "web", Image: "nginx", Project: "shop", Service: "web", WorkingDir: "/srv/shop"})
		if got != tc.want {
			t.Errorf("%q rendered %q, want %q", tc.command, got, tc.want)
		}
	}
}

func TestSaveAlertProjectsReplacesABlockList(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("DPAD_CONFIG", path)
	original := "theme: nord\nalertProjects:\n  - old\n  - older # gone\nmouse: false\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := SaveAlertProjects([]string{"bookshop", "my: app"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	cfg, err := Parse(data)
	if err != nil || !slices.Equal(cfg.AlertProjects, []string{"bookshop", "my: app"}) || cfg.Theme != "nord" || cfg.MouseEnabled() {
		t.Fatalf("file %q parsed as %+v, %v", data, cfg, err)
	}
	if strings.Count(string(data), "\n") != 3 {
		t.Errorf("file = %q, want the list on one line", data)
	}
	if err := SaveAlertProjects(nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "theme: nord\nmouse: false\n" {
		t.Errorf("file = %q, want alertProjects removed", got)
	}
}
