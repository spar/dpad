// Package cmd defines the dp command line.
package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/spar/dpad/internal/config"
	"github.com/spar/dpad/internal/debuglog"
	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/passthrough"
	"github.com/spar/dpad/internal/render"
	"github.com/spar/dpad/internal/sortx"
	"github.com/spar/dpad/internal/tui"
)

// version is stamped by `make build`; see buildVersion for other builds.
var version = "dev"

// buildVersion returns the stamped version, else the module version Go
// recorded (e.g. by `go install ...@v1.2.0` or a build in a git checkout).
func buildVersion() string {
	if version != "dev" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return version
}

var (
	noColor   bool
	themeName string
	// themeErr is why the chosen theme could not be used; the TUI shows it.
	themeErr error
	// cfg is the config file, read once; the TUI reports cfgErr.
	cfg    config.Config
	cfgErr error
	// debugLog names the opt-in diagnostic log file; logFile is it, open.
	debugLog string
	logFile  io.Closer
	// hosts holds each docker -H/--host; the last becomes DOCKER_HOST so
	// passthrough commands and Compose reach the same daemon. The TUI
	// watches all of them when there are several.
	hosts []string
)

var (
	// errSilent signals failure when the details were already printed.
	errSilent = errors.New("")
	// errPassthrough asks run to hand the command to docker instead.
	errPassthrough = errors.New("passthrough to docker")
)

// Execute runs dp. Commands and flags dp doesn't know are forwarded to docker.
func Execute() { os.Exit(run(os.Args[1:])) }

// run executes dp with args and returns the process exit code.
func run(args []string) int {
	root := newRoot()
	setHost(hostArg(args, false))
	if shouldPassthrough(root, args) {
		return passthrough.Run(dockerArgs(args, false))
	}
	root.SetArgs(args)
	err := root.Execute()
	if logFile != nil {
		if err != nil {
			debuglog.Warn("exit", "err", err)
		}
		_ = logFile.Close()
	}
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errPassthrough):
		setHost(hostArg(args, true))
		return passthrough.Run(dockerArgs(args, true))
	case !errors.Is(err, errSilent):
		fmt.Fprintln(os.Stderr, "dp:", err)
		if u, ok := errors.AsType[*unreachableError](err); ok {
			writeEngineHints(os.Stderr, u.found, hintOS)
		}
	}
	return 1
}

func newRoot() *cobra.Command {
	root := &cobra.Command{
		Use:   "dp",
		Short: "dpad: stop juggling docker ps, stats and logs, for Docker and Podman.",
		Long: `dpad enhances common docker commands with colors and sorting,
and opens an interactive TUI when run without arguments. It works with
Docker and with Podman's Docker-compatible API socket.

Any command or flag dp doesn't handle itself is passed through to docker
(or to podman when docker isn't installed), so "dp network ls" or
"dp ps --format ..." behave exactly like docker.`,
		Version:       buildVersion(),
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		PersistentPreRun: func(cmd *cobra.Command, _ []string) {
			if len(hosts) > 0 {
				setHost(hosts[len(hosts)-1])
			}
			render.SetupColor(noColor)
			openDebugLog(cmd)
			cfg, cfgErr = config.Load()
			themeErr = setupTheme(themeName, cfg.Theme)
			if cfgErr != nil {
				debuglog.Warn("config", "err", cfgErr)
			}
			if themeErr != nil {
				debuglog.Warn("theme", "err", themeErr)
			}
			if themeErr != nil && cmd != cmd.Root() {
				fmt.Fprintf(os.Stderr, "dp: %v; using the default theme\n", themeErr)
			}
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			tui.Version = buildVersion()
			if specs := tuiHosts(); len(specs) > 0 {
				ctx := cmd.Context()
				if ctx == nil {
					ctx = context.Background()
				}
				ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
				defer stop()
				return tui.RunHosts(ctx, specs, cfg, cfgErr, themeErr)
			}
			return withClient(cmd.Context(), func(ctx context.Context, c *docker.Client) error {
				return tui.Run(ctx, c, cfg, cfgErr, themeErr)
			})
		},
	}
	root.PersistentFlags().BoolVar(&noColor, "no-color", false, "disable colored output (also honors NO_COLOR)")
	root.PersistentFlags().StringVar(&themeName, "theme", "", "color theme, by name or path to a .yaml file (also $DPAD_THEME; dp themes lists them)")
	root.PersistentFlags().StringArrayVarP(&hosts, "host", "H", nil, "daemon socket to connect to, e.g. unix:///run/podman/podman.sock (also $DOCKER_HOST); repeat it to watch several hosts in the TUI")
	root.PersistentFlags().StringVar(&debugLog, "debug-log", "", "append a diagnostic log to this file, for bug reports (also $DPAD_DEBUG_LOG); nothing is sent anywhere")
	root.AddCommand(newPsCmd(), newImagesCmd(), newStatsCmd(), newLogsCmd(), newThemesCmd(), newGraphCmd())
	// Cobra adds `completion` only when the root executes, which is too late
	// for shouldPassthrough: docker would answer with its own script.
	root.InitDefaultCompletionCmd()

	// Flags we don't implement (e.g. `ps --format`) mean the user wants docker's behavior.
	root.SetFlagErrorFunc(func(*cobra.Command, error) error { return errPassthrough })
	return root
}

// shouldPassthrough reports whether args target a docker command dp doesn't enhance.
func shouldPassthrough(root *cobra.Command, args []string) bool {
	// Leading dp flags don't decide anything: `dp --no-color network ls` is
	// still a docker command.
	for len(args) > 0 && dpFlagArgs(args) > 0 {
		args = args[dpFlagArgs(args):]
	}
	if len(args) == 0 {
		return false
	}
	if strings.HasPrefix(args[0], "-") {
		// Leading flags: ours (help/version) stay here, docker global
		// flags like --context or -H go to docker.
		switch strings.SplitN(args[0], "=", 2)[0] {
		case "-h", "--help", "-v", "--version":
			return false
		}
		return true
	}
	switch args[0] {
	case cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd:
		// The completion scripts call these hidden commands for every Tab.
		return false
	}
	cmd, _, err := root.Find(args)
	return err != nil || cmd == root
}

// dockerArgs removes dp's own flags from args bound for docker, which would
// reject them. With anywhere set (dp's own commands) they are dropped up to
// "--"; otherwise only before the command name, because later arguments may
// belong to a program run inside a container.
func dockerArgs(args []string, anywhere bool) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); {
		a := args[i]
		if a == "--" || !anywhere && !strings.HasPrefix(a, "-") {
			return append(out, args[i:]...)
		}
		if n := dpFlagArgs(args[i:]); n > 0 {
			i += n
			continue
		}
		out = append(out, a)
		i++
	}
	return out
}

// dpFlagArgs returns how many of args, from the first, are a flag dp takes
// out of docker's arguments, together with its value: 0 when args[0] isn't
// one. -H/--host is docker's too; dp passes it on as DOCKER_HOST.
func dpFlagArgs(args []string) int {
	switch a := args[0]; {
	case a == "--no-color" || strings.HasPrefix(a, "--no-color="), strings.HasPrefix(a, "--theme="), strings.HasPrefix(a, "--debug-log="),
		strings.HasPrefix(a, "--host="), strings.HasPrefix(a, "-H") && len(a) > 2:
		return 1
	case a == "--theme", a == "--debug-log", a == "--host", a == "-H":
		return min(2, len(args))
	}
	return 0
}

// hostArg returns the last -H/--host value in args, scanning them as
// dockerArgs does.
func hostArg(args []string, anywhere bool) string {
	value := ""
	for i := 0; i < len(args); {
		a := args[i]
		if a == "--" || !anywhere && !strings.HasPrefix(a, "-") {
			break
		}
		n := dpFlagArgs(args[i:])
		switch {
		case n == 2 && (a == "-H" || a == "--host"):
			value = args[i+1]
		case strings.HasPrefix(a, "--host="):
			value = strings.TrimPrefix(a, "--host=")
		case n == 1 && strings.HasPrefix(a, "-H"):
			value = strings.TrimPrefix(a[2:], "=")
		}
		i += max(n, 1)
	}
	return value
}

// tuiHosts are the daemons the TUI watches at once: every -H when there are
// several, else the hosts: setting unless -H, DOCKER_HOST or DOCKER_CONTEXT
// names one daemon.
func tuiHosts() []tui.HostSpec {
	if len(hosts) > 1 {
		return tui.HostsFromEndpoints(hosts)
	}
	if len(hosts) == 0 && os.Getenv("DOCKER_HOST") == "" && os.Getenv("DOCKER_CONTEXT") == "" {
		return tui.HostsFromConfig(cfg.Hosts)
	}
	return nil
}

func setHost(value string) {
	if value != "" {
		_ = os.Setenv("DOCKER_HOST", value)
	}
}

// openDebugLog opens the log named by --debug-log or $DPAD_DEBUG_LOG. A log
// that can't be opened is reported and skipped rather than stopping dp.
func openDebugLog(cmd *cobra.Command) {
	path := cmp.Or(debugLog, os.Getenv("DPAD_DEBUG_LOG"))
	if path == "" || logFile != nil {
		return
	}
	f, err := debuglog.Open(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "dp: debug log:", err)
		return
	}
	logFile = f
	debuglog.Info("start", "version", buildVersion(), "go", runtime.Version(), "os", runtime.GOOS, "arch", runtime.GOARCH, "command", cmd.CommandPath())
}

func withClient(ctx context.Context, fn func(context.Context, *docker.Client) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	c, err := docker.New()
	if err != nil {
		return err
	}
	defer c.Close()
	return withEngineHints(ctx, fn(ctx, c), c.Endpoint())
}

func addSortFlags(cmd *cobra.Command, key *string, reverse *bool, def sortx.Key, keys []sortx.Key) {
	cmd.Flags().StringVar(key, "sort", string(def), "sort by: "+sortx.Join(keys, ", "))
	cmd.Flags().BoolVarP(reverse, "reverse", "r", false, "reverse the sort order")
}
