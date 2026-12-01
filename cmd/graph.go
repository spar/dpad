package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
	"github.com/spar/dpad/internal/topology"
)

func newGraphCmd() *cobra.Command {
	var (
		format  string
		output  string
		noProxy bool
	)
	cmd := &cobra.Command{
		Use:   "graph",
		Short: "Map projects, networks and proxy routes as a web page or a Mermaid, D2 or DOT graph",
		Long: `Map this host's Compose projects, containers, shared networks and reverse
proxy routes (Caddy, Traefik, Nginx Proxy Manager, SWAG, nginx-proxy and nginx).

The default is one self-contained web page. At a terminal it is saved to a
temporary file and opened in your browser; piped, it is written to stdout.

Routes kept in a proxy's own config are read by running read-only commands
in the proxy container (wget to Caddy's admin API, caddy adapt, nginx -T).
Pass --no-proxy-config, or set proxyConfig: off in config.yaml, to read only
labels and environment variables.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !validFormat(format) {
				return fmt.Errorf("unknown format %q: use one of %s", format, strings.Join(topology.Formats, ", "))
			}
			return withClient(cmd.Context(), func(ctx context.Context, c *docker.Client) error {
				read := !noProxy && cfg.ProxyConfig != "off"
				m, err := gatherTopology(ctx, c, read)
				if err != nil {
					return err
				}
				for _, n := range m.Notes {
					fmt.Fprintln(os.Stderr, render.Warn.Render("dp: "+n))
				}
				return writeGraph(m, format, output)
			})
		},
	}
	cmd.Flags().StringVarP(&format, "format", "f", "html", "output format: "+strings.Join(topology.Formats, ", "))
	cmd.Flags().StringVarP(&output, "output", "o", "", "write to this file instead of stdout")
	cmd.Flags().BoolVar(&noProxy, "no-proxy-config", false, "don't run commands in proxy containers; read only labels and environment")
	return cmd
}

func validFormat(f string) bool { return slices.Contains(topology.Formats, f) }

// gatherTopology maps the host c talks to.
func gatherTopology(ctx context.Context, c *docker.Client, readProxyConfig bool) (topology.Map, error) {
	var host topology.Host
	if info, err := c.SystemInfo(ctx); err == nil {
		i := info.Info
		host = topology.Host{Name: i.Name, OS: i.OperatingSystem, Docker: i.ServerVersion, CPUs: i.NCPU, Memory: i.MemTotal}
	}
	return topology.Gather(ctx, c, host, topology.Options{ReadProxyConfig: readProxyConfig})
}

func writeGraph(m topology.Map, format, output string) error {
	if output == "" && format == "html" && term.IsTerminal(int(os.Stdout.Fd())) {
		f, err := os.CreateTemp("", "dpad-graph-*.html")
		if err != nil {
			return err
		}
		output = f.Name()
		_ = f.Close()
		if err := writeGraphFile(m, format, output); err != nil {
			return err
		}
		fmt.Fprintln(render.Out, "Saved "+output)
		if err := openInBrowser(output); err != nil {
			fmt.Fprintln(render.Out, render.Dim.Render("Open it in a browser: "+err.Error()))
		}
		return nil
	}
	if output == "" {
		return topology.Write(os.Stdout, m, format)
	}
	return writeGraphFile(m, format, output)
}

func writeGraphFile(m topology.Map, format, path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := topology.Write(f, m, format); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// openInBrowser opens a local file with the desktop's default handler.
func openInBrowser(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	var c *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		c = exec.Command("open", abs)
	case "windows":
		c = exec.Command("rundll32", "url.dll,FileProtocolHandler", abs)
	default:
		c = exec.Command("xdg-open", abs)
	}
	c.Stdout, c.Stderr = io.Discard, io.Discard
	return c.Start()
}
