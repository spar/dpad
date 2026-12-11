// Package compose updates discovered projects using their original Compose files.
package compose

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/api/types/container"
	"go.yaml.in/yaml/v3"

	"github.com/spar/dpad/internal/debuglog"
	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/sortslice"
)

const projectLabel = docker.ComposeProjectLabel

// podmanLabel is set on containers podman-compose created. Docker Compose
// can't manage them: it names containers differently and doesn't see them as
// part of the project.
const podmanLabel = "io.podman.compose.version"

// podmanCompose is the command for projects podman-compose created.
var podmanCompose = []string{"podman-compose"}

// Project is an immutable update preview; Issue makes a row ineligible.
type Project struct {
	Name, Directory   string
	Files, EnvFiles   []string
	Members, Services []string
	Images            []string
	// ServiceImages maps each of Services to its image, when it has one.
	ServiceImages map[string]string
	Remote        bool
	Location      string // empty detects available files; "local" and "ssh" are explicit choices
	CLI           []string
	ConfigHash    [32]byte
	Issue         string
	// Env holds KEY=VALUE pairs Compose needs for interpolation that a wrapper
	// script would normally export, from config.yaml or a Lookup.
	Env []string
	// EnvSources says where each Env value came from, for the preview.
	EnvSources []string
	// Unset lists variables Compose replaced with a blank string.
	Unset []string
	// JSONProgress is set when the Compose CLI can report progress as JSON
	// lines, which name each layer's image.
	JSONProgress bool
	// Podman is set when podman-compose created the project, so it also runs
	// the project's updates.
	Podman bool
}

// Tool names the Compose command that manages the project.
func (p Project) Tool() string {
	if p.Podman {
		return "podman-compose"
	}
	return "docker compose"
}

// Lookup finds a value for a variable a project's Compose files need but the
// environment lacks. source describes where the value came from.
type Lookup func(project, name string) (value, source string, ok bool)

// MissingVariableError is a variable Compose requires (${NAME:?hint}) that
// is not set, typically because a wrapper script normally exports it.
type MissingVariableError struct{ Name, Hint string }

func (e *MissingVariableError) Error() string {
	if e.Hint != "" {
		return "needs " + e.Name + ": " + e.Hint
	}
	return "needs " + e.Name + ", which is not set"
}

// Discover includes stopped projects and ignores the dashboard's list filter.
func Discover(items []container.Summary, selected string) []Project {
	projects := map[string]*Project{}
	for _, c := range items {
		name := c.Labels[projectLabel]
		if name == "" || selected != "" && name != selected {
			continue
		}
		dir := c.Labels[docker.ComposeWorkingDirLabel]
		// podman-compose labels files as given on its command line, which
		// may be relative to dir.
		files := absolutePaths(dir, splitPaths(c.Labels[docker.ComposeConfigLabel]))
		envFiles := absolutePaths(dir, splitPaths(c.Labels[projectLabel+".environment_file"]))
		p := projects[name]
		if p == nil {
			p = &Project{Name: name, Directory: dir, Files: files, EnvFiles: envFiles}
			projects[name] = p
		} else if p.Directory != dir || !slices.Equal(p.Files, files) || !slices.Equal(p.EnvFiles, envFiles) {
			p.Issue = "containers disagree about the Compose directory, files, or environment files"
		}
		if c.Labels[podmanLabel] != "" {
			p.Podman = true
		}
		if dir == "" || len(files) == 0 {
			p.Issue = "missing Compose working-directory or config-file labels"
		}
		active := c.State == container.StateRunning || c.State == container.StatePaused || c.State == container.StateRestarting
		if service := c.Labels[docker.ComposeServiceLabel]; service != "" && active && !strings.EqualFold(c.Labels[docker.ComposeOneoffLabel], "true") {
			p.Members = append(p.Members, service)
		}
	}
	out := make([]Project, 0, len(projects))
	for _, p := range projects {
		slices.Sort(p.Members)
		p.Members = slices.Compact(p.Members)
		out = append(out, *p)
	}
	sortslice.Func(out, func(a, b Project) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

func splitPaths(raw string) []string {
	if raw == "" {
		return nil
	}
	return strings.Split(raw, ",")
}

// prepareWorkers bounds concurrent Compose CLI probes. Each project costs three
// CLI runs, so a serial preview of a few dozen projects took close to a minute.
const prepareWorkers = 4

// Prepare validates source files and resolved configuration without pulling or
// changing containers. Only configuration hashes and image names are retained.
func Prepare(ctx context.Context, env []string, projects []Project, lookup Lookup) []Project {
	out := slices.Clone(projects)
	jobs := make(chan int)
	var workers sync.WaitGroup
	for range min(prepareWorkers, len(out)) {
		workers.Go(func() {
			for i := range jobs {
				if err := prepare(ctx, env, &out[i], lookup); err != nil {
					out[i].Issue = err.Error()
				}
			}
		})
	}
	for i := range out {
		if out[i].Issue == "" {
			jobs <- i
		}
	}
	close(jobs)
	workers.Wait()
	return out
}

func prepare(ctx context.Context, env []string, p *Project, lookup Lookup) error {
	probeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := locate(probeCtx, env, p); err != nil {
		return err
	}
	return withLookup(p, lookup, func() error { return resolve(probeCtx, env, p) })
}

// locate decides where the project's Compose commands run and finds a Compose
// CLI there.
func locate(ctx context.Context, env []string, p *Project) error {
	p.Remote = false
	if !filepath.IsAbs(p.Directory) && !path.IsAbs(p.Directory) || strings.ContainsAny(p.Directory, "\x00\r\n") {
		return errors.New("compose directory must be an absolute path without control characters")
	}
	p.Files = absolutePaths(p.Directory, p.Files)
	p.EnvFiles = absolutePaths(p.Directory, p.EnvFiles)
	local := true
	for _, file := range append(append([]string{p.Directory}, p.Files...), p.EnvFiles...) {
		if _, err := os.Stat(file); err != nil {
			local = false
			break
		}
	}
	if p.Location == "local" && !local {
		return errors.New("compose files are unavailable on this machine")
	}
	if p.Location == "ssh" || !local {
		if _, err := docker.ParseSSHHost(envValue(env, "DOCKER_HOST")); err != nil {
			return errors.New("compose files are unavailable locally; remote execution requires an SSH Docker endpoint")
		}
		if !path.IsAbs(p.Directory) {
			return errors.New("remote Compose execution requires an absolute POSIX directory")
		}
		p.Remote = true
	}
	clis, supported := composeCLIs, composeV2
	if p.Podman {
		clis, supported = [][]string{podmanCompose}, podmanComposeVersion
	}
	for _, cli := range clis {
		p.CLI = cli
		cmd, err := command(ctx, env, *p, "version", "--short")
		if err != nil {
			continue
		}
		b, err := cmd.Output()
		if version, ok := supported(b); err == nil && ok {
			p.JSONProgress = !p.Podman && supportsJSONProgress(version)
			return nil
		}
	}
	p.CLI = nil
	if p.Podman {
		return errors.New("podman-compose created this project and is required on the execution host to update it; SSH also requires noninteractive authentication")
	}
	return errors.New("docker compose v2 or later is required on the execution host; SSH also requires noninteractive authentication")
}

// absolutePaths resolves files relative to dir, as podman-compose labels
// them. It returns a new slice, as Project values share theirs.
func absolutePaths(dir string, files []string) []string {
	if files == nil {
		return nil
	}
	out := make([]string, len(files))
	for i, file := range files {
		out[i] = absolute(dir, file)
	}
	return out
}

func absolute(dir, file string) string {
	if filepath.IsAbs(file) || path.IsAbs(file) {
		return file
	}
	return sourcePath(dir, file)
}

func sourcePath(dir, file string) string {
	if path.IsAbs(dir) {
		return path.Join(dir, file)
	}
	return filepath.Join(dir, file)
}

// withLookup runs read, which reads the Compose files and sets p.Unset, and
// fills in variables they need from lookup. Compose reports only the first
// missing required variable, so it retries until nothing more can be found.
func withLookup(p *Project, lookup Lookup, read func() error) error {
	tried := map[string]bool{}
	for {
		err := read()
		names := p.Unset
		var missing *MissingVariableError
		switch {
		case errors.As(err, &missing):
			names = []string{missing.Name}
		case err != nil:
			return err
		}
		found := false
		for _, name := range names {
			if lookup == nil || tried[name] || hasVariable(p.Env, name) {
				continue
			}
			tried[name] = true
			if value, source, ok := lookup(p.Name, name); ok {
				p.Env = append(p.Env, name+"="+value)
				p.EnvSources = append(p.EnvSources, name+"="+value+" from "+source)
				found = true
			}
		}
		if !found {
			return err
		}
	}
}

func hasVariable(env []string, name string) bool {
	for _, entry := range env {
		if key, _, _ := strings.Cut(entry, "="); key == name {
			return true
		}
	}
	return false
}

var (
	composeLogLine  = regexp.MustCompile(`^time="[^"]*" level=(\w+) msg="((?:[^"\\]|\\.)*)"`)
	requiredVarLine = regexp.MustCompile(`required variable (\S+) is missing a value(?::\s*(.*))?$`)
	unsetVarLine    = regexp.MustCompile(`^The "(\S+)" variable is not set\. Defaulting to a blank string\.$`)
)

// composeMessages turns Compose's stderr into distinct plain messages,
// dropping logrus timestamps, and collects variables it left blank.
func composeMessages(stderr string) (errs, warnings, unset []string) {
	for line := range strings.Lines(stderr) {
		line = strings.TrimSpace(line)
		level := "error"
		if m := composeLogLine.FindStringSubmatch(line); m != nil {
			level, line = m[1], m[2]
			if unquoted, err := strconv.Unquote(`"` + m[2] + `"`); err == nil {
				line = unquoted
			}
		}
		if m := unsetVarLine.FindStringSubmatch(line); m != nil {
			if !slices.Contains(unset, m[1]) {
				unset = append(unset, m[1])
			}
			continue
		}
		target := &errs
		if level == "warning" || level == "info" || level == "debug" {
			target = &warnings
		}
		if line != "" && !slices.Contains(*target, line) {
			*target = append(*target, line)
		}
	}
	return errs, warnings, unset
}

func configError(stderr string, err error) error {
	errs, warnings, unset := composeMessages(pythonError(stderr))
	for _, line := range errs {
		if m := requiredVarLine.FindStringSubmatch(line); m != nil {
			return &MissingVariableError{Name: m[1], Hint: strings.TrimSpace(m[2])}
		}
	}
	messages := errs
	if len(messages) == 0 {
		messages = warnings
	}
	if len(messages) == 0 {
		return fmt.Errorf("read Compose configuration: %w", err)
	}
	if len(unset) > 0 {
		messages = append(messages, "not set: "+strings.Join(unset, ", "))
	}
	return errors.New("invalid Compose configuration: " + strings.Join(messages, "; "))
}

// pythonError keeps only the exception from a Python traceback, which is how
// podman-compose reports errors.
func pythonError(stderr string) string {
	if !strings.Contains(stderr, "Traceback (most recent call last):") {
		return stderr
	}
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	return lines[len(lines)-1]
}

func resolvedConfig(ctx context.Context, env []string, p Project, allProfiles bool) ([]byte, []string, error) {
	args := baseArgs(p)
	if allProfiles {
		args = append(args, "--profile", "*")
	}
	args = append(args, "config", "--format", "json")
	if p.Podman {
		args = append(baseArgs(p), "config")
	}
	cmd, err := command(ctx, env, p, args...)
	if err != nil {
		return nil, nil, err
	}
	var config, stderr limitedOutput
	config.limit, stderr.limit = 4<<20, 8192
	cmd.Stdout, cmd.Stderr = &config, &stderr
	if err := cmd.Run(); err != nil {
		return nil, nil, configError(stderr.String(), err)
	}
	if config.overflow {
		return nil, nil, errors.New("resolved Compose configuration exceeds 4 MiB")
	}
	_, _, unset := composeMessages(stderr.String())
	if p.Podman {
		b, err := yamlToJSON([]byte(config.String()))
		return b, unset, err
	}
	return []byte(config.String()), unset, nil
}

// yamlToJSON converts podman-compose's YAML configuration, as it has no JSON
// output.
func yamlToJSON(b []byte) ([]byte, error) {
	var model any
	if err := yaml.Unmarshal(b, &model); err != nil {
		return nil, fmt.Errorf("parse Compose configuration: %w", err)
	}
	return json.Marshal(model)
}

func resolve(ctx context.Context, env []string, p *Project) error {
	active, unset, err := resolvedConfig(ctx, env, *p, false)
	if err != nil {
		return err
	}
	// podman-compose can't enable every profile, so a running service whose
	// profile is not active is left out.
	full := active
	if !p.Podman {
		if full, unset, err = resolvedConfig(ctx, env, *p, true); err != nil {
			return err
		}
	}
	p.Unset = unset
	var model struct {
		Services map[string]struct {
			Image     string
			DependsOn map[string]json.RawMessage `json:"depends_on"`
		}
	}
	if err := json.Unmarshal(full, &model); err != nil {
		return fmt.Errorf("parse Compose configuration: %w", err)
	}
	var enabled struct{ Services map[string]json.RawMessage }
	if err := json.Unmarshal(active, &enabled); err != nil {
		return fmt.Errorf("parse active Compose configuration: %w", err)
	}
	p.ConfigHash = sha256.Sum256(append(append(full, '\n'), active...))
	p.Services, p.Images, p.ServiceImages = nil, nil, nil
	for name := range model.Services {
		if _, ok := enabled.Services[name]; ok || slices.Contains(p.Members, name) {
			p.Services = append(p.Services, name)
		}
	}
	included := map[string]bool{}
	for _, name := range p.Services {
		included[name] = true
	}
	for i := 0; i < len(p.Services); i++ {
		for dependency := range model.Services[p.Services[i]].DependsOn {
			if _, ok := model.Services[dependency]; !ok {
				return fmt.Errorf("dependency %q is absent from Compose configuration", dependency)
			}
			if !included[dependency] {
				included[dependency] = true
				p.Services = append(p.Services, dependency)
			}
		}
	}
	p.ServiceImages = map[string]string{}
	for _, name := range p.Services {
		if image := model.Services[name].Image; image != "" {
			p.Images = append(p.Images, image)
			p.ServiceImages[name] = image
		}
	}
	slices.Sort(p.Services)
	slices.Sort(p.Images)
	p.Images = slices.Compact(p.Images)
	if len(p.Services) == 0 {
		return errors.New("no services selected by the current Compose configuration")
	}
	return nil
}

// supportsJSONProgress reports whether Compose has --progress json. It is in
// v2.32 (pkg/progress/json.go); older releases may also have it, but plain
// progress is the safe choice there.
func supportsJSONProgress(version string) bool {
	major, rest, _ := strings.Cut(version, ".")
	minor, _, _ := strings.Cut(rest, ".")
	ma, err1 := strconv.Atoi(major)
	mi, err2 := strconv.Atoi(minor)
	return err1 == nil && err2 == nil && (ma > 2 || ma == 2 && mi >= 32)
}

// composeCLIs are the Compose commands tried, in order.
var composeCLIs = [][]string{{"docker", "compose"}, {"docker-compose"}}

// composeV2 reads `compose version --short` output and reports whether it is
// Compose v2 or later, which dpad needs.
func composeV2(out []byte) (string, bool) {
	v := strings.TrimPrefix(strings.TrimSpace(string(out)), "v")
	return v, len(v) > 1 && v[0] >= '2' && v[0] <= '9' && v[1] == '.'
}

var podmanComposeVersionLine = regexp.MustCompile(`^v?(\d+)\.\d+`)

// podmanComposeVersion reads `podman-compose version --short` output. Its
// flags dpad uses are in 1.0.6, the version Debian and Ubuntu package.
func podmanComposeVersion(out []byte) (string, bool) {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	v := strings.TrimSpace(lines[len(lines)-1])
	return v, podmanComposeVersionLine.MatchString(v)
}

func baseArgs(p Project) []string {
	return progressArgs(p, "plain")
}

func progressArgs(p Project, progress string) []string {
	if p.Podman {
		return podmanArgs(p.Name, p.Files, p.EnvFiles)
	}
	args := []string{"--ansi", "never", "--progress", progress, "--project-directory", p.Directory, "--project-name", p.Name}
	for _, file := range p.Files {
		args = append(args, "--file", file)
	}
	for _, file := range p.EnvFiles {
		args = append(args, "--env-file", file)
	}
	return args
}

// podmanArgs are podman-compose's global flags for a project. It has no
// --project-directory, so commands run in the project's folder.
func podmanArgs(name string, files, envFiles []string) []string {
	args := []string{"--no-ansi", "--project-name", name}
	for _, file := range files {
		args = append(args, "--file", file)
	}
	for _, file := range envFiles {
		args = append(args, "--env-file", file)
	}
	return args
}

// podmanEnv points podman, which podman-compose runs, at the engine dpad
// uses: podman reads CONTAINER_HOST, not DOCKER_HOST.
func podmanEnv(env []string, host string) []string {
	if host == "" || envValue(env, "CONTAINER_HOST") != "" {
		return env
	}
	return append(slices.Clone(env), "CONTAINER_HOST="+host)
}

func envValue(env []string, key string) string {
	for _, entry := range env {
		name, value, _ := strings.Cut(entry, "=")
		if strings.EqualFold(name, key) {
			return value
		}
	}
	return ""
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }

func command(ctx context.Context, env []string, p Project, args ...string) (*exec.Cmd, error) {
	if !p.Remote {
		executable, err := exec.LookPath(p.CLI[0])
		if err != nil {
			return nil, err
		}
		cmd := exec.CommandContext(ctx, executable, append(slices.Clone(p.CLI[1:]), args...)...)
		cmd.Env, cmd.Dir = append(slices.Clone(env), p.Env...), p.Directory
		if p.Podman {
			cmd.Env = podmanEnv(cmd.Env, envValue(env, "DOCKER_HOST"))
		}
		configureCommand(cmd)
		debuglog.Info("compose command", "args", cmd.Args)
		return cmd, nil
	}
	target, err := docker.ParseSSHHost(envValue(env, "DOCKER_HOST"))
	if err != nil {
		return nil, errors.New("remote Compose execution requires the bound SSH endpoint")
	}
	remote := []string{"env", "DOCKER_HOST=unix://" + target.Socket, "DOCKER_CONTEXT=", "DOCKER_TLS=", "DOCKER_TLS_VERIFY=", "DOCKER_CERT_PATH="}
	if p.Podman {
		remote = append(remote, "CONTAINER_HOST=unix://"+target.Socket)
	}
	remote = append(remote, p.Env...)
	remote = append(remote, p.CLI...)
	remote = append(remote, args...)
	for i := range remote {
		remote[i] = quote(remote[i])
	}
	return sshScript(ctx, env, "cd "+quote(p.Directory)+" && exec "+strings.Join(remote, " "), false)
}

// sshScript runs a shell script on the SSH host of the bound endpoint. Only
// a script that reads stdin gets the caller's stdin; others get none.
func sshScript(ctx context.Context, env []string, script string, stdin bool) (*exec.Cmd, error) {
	target, err := docker.ParseSSHHost(envValue(env, "DOCKER_HOST"))
	if err != nil {
		return nil, errors.New("remote Compose execution requires the bound SSH endpoint")
	}
	sshArgs := append([]string{"-T"}, target.Options(true)...)
	if !stdin {
		sshArgs = append([]string{"-n"}, sshArgs...)
	}
	executable, err := exec.LookPath("ssh")
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, executable, append(sshArgs, "--", target.Host, script)...)
	cmd.Env = slices.Clone(env)
	configureCommand(cmd)
	// The script can carry composeProjects env values, so only its size is logged.
	debuglog.Info("ssh command", "args", cmd.Args[:len(cmd.Args)-1], "script bytes", len(script))
	return cmd, nil
}

// Same includes configuration and execution location so changed previews must
// be confirmed again before any image pull or container recreation.
func Same(a, b []Project) bool { return reflect.DeepEqual(a, b) }
