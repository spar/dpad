package topology

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
)

// Source is what Gather reads from the daemon; docker.Client implements it.
type Source interface {
	Containers(ctx context.Context, all bool) ([]container.Summary, error)
	Inspect(ctx context.Context, id string) (container.InspectResponse, error)
	Networks(ctx context.Context) ([]network.Summary, error)
	// Output runs a command in a running container and returns its
	// standard output.
	Output(ctx context.Context, id string, cmd []string) ([]byte, error)
}

// Options says how much Gather may do.
type Options struct {
	// ReadProxyConfig runs read-only commands in proxy containers to read
	// routes kept in their own config (Caddyfile, nginx files, Traefik's
	// API). Off, only labels and environment variables are read.
	ReadProxyConfig bool
}

// execTimeout bounds each command run in a proxy container.
const execTimeout = 5 * time.Second

// Gather inspects every container and reads the proxies' routes.
func Gather(ctx context.Context, src Source, host Host, opts Options) (Map, error) {
	list, err := src.Containers(ctx, true)
	if err != nil {
		return Map{}, err
	}
	nets, err := src.Networks(ctx)
	if err != nil {
		return Map{}, err
	}
	inspected := make([]container.InspectResponse, len(list))
	errs := make([]error, len(list))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i, c := range list {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			inspected[i], errs[i] = src.Inspect(ctx, c.ID)
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return Map{}, err
	}
	var ok []container.InspectResponse
	for i, in := range inspected {
		if errs[i] == nil { // removed while we looked: leave it out
			ok = append(ok, in)
		}
	}
	m := Build(host, ok, nets)
	if opts.ReadProxyConfig {
		m.readProxyConfigs(ctx, src, ok)
		m.sortRoutes()
	}
	// Plenty of nginx containers serve files rather than proxy: one is a
	// proxy only once its config shows a proxy_pass.
	m.Proxies = slices.DeleteFunc(m.Proxies, func(p Proxy) bool { return p.Kind == Nginx && p.Source == "" })
	return m, nil
}

func (m *Map) readProxyConfigs(ctx context.Context, src Source, inspected []container.InspectResponse) {
	byName := map[string]container.InspectResponse{}
	for _, in := range inspected {
		byName[strings.TrimPrefix(in.Name, "/")] = in
	}
	for _, p := range slices.Clone(m.Proxies) {
		c, _ := m.Container(p.Name)
		if c.State != "running" {
			continue
		}
		in := byName[p.Name]
		run := func(cmd ...string) ([]byte, error) {
			ctx, cancel := context.WithTimeout(ctx, execTimeout)
			defer cancel()
			return src.Output(ctx, c.ID, cmd)
		}
		var routes []siteRoute
		source := ""
		var err error
		switch p.Kind {
		case Caddy:
			routes, source, err = readCaddy(run, in)
		case Traefik:
			if !traefikAPIEnabled(in) {
				continue
			}
			routes, err = readTraefikAPI(run)
			source = "API"
		case NginxProxyManager, SWAG, Nginx:
			var out []byte
			out, err = run("nginx", "-T")
			if err == nil {
				swagURL := ""
				if p.Kind == SWAG && in.Config != nil {
					swagURL = envMap(in.Config.Env)["URL"]
				}
				routes, source = parseNginxDump(string(out), swagURL), "nginx -T"
			}
		default:
			continue
		}
		if err != nil {
			m.Notes = append(m.Notes, fmt.Sprintf("%s: could not read its routes: %s", p.Name, oneLine(err.Error())))
			continue
		}
		for _, r := range routes {
			m.addRoute(Route{Domain: r.Domain, Path: r.Path, Proxy: p.Name, Upstream: r.Upstream, Port: portOf(r.Upstream), Source: source})
		}
		if len(routes) > 0 {
			m.markSource(p.Name, source)
		}
	}
}

// readCaddy asks Caddy's admin API for the running config, and when that
// is off or wget is missing, has Caddy adapt its Caddyfile.
func readCaddy(run func(...string) ([]byte, error), in container.InspectResponse) ([]siteRoute, string, error) {
	admin := "localhost:2019"
	if in.Config != nil {
		if a := envMap(in.Config.Env)["CADDY_ADMIN"]; a != "" && a != "off" && !strings.HasPrefix(a, "unix") {
			admin = strings.TrimPrefix(a, "tcp/")
			if strings.HasPrefix(admin, ":") || strings.HasPrefix(admin, "0.0.0.0:") {
				admin = "localhost" + admin[strings.LastIndex(admin, ":"):]
			}
		}
	}
	if out, err := run("wget", "-qO-", "http://"+admin+"/config/"); err == nil {
		routes, err := parseCaddyConfig(out)
		return routes, "admin API", err
	}
	out, err := run("caddy", "adapt", "--config", caddyfilePath(in))
	if err != nil {
		return nil, "", err
	}
	routes, err := parseCaddyConfig(out)
	return routes, "Caddyfile", err
}

// caddyfilePath is the --config given to caddy run, or the image's default.
func caddyfilePath(in container.InspectResponse) string {
	var args []string
	if in.Config != nil {
		args = append(args, in.Config.Cmd...)
	}
	args = append(args, in.Args...)
	for i, a := range args {
		if a == "--config" && i+1 < len(args) {
			return args[i+1]
		}
		if v, ok := strings.CutPrefix(a, "--config="); ok {
			return v
		}
	}
	return "/etc/caddy/Caddyfile"
}

func traefikAPIEnabled(in container.InspectResponse) bool {
	var args []string
	if in.Config != nil {
		args = append(args, in.Config.Cmd...)
		if envMap(in.Config.Env)["TRAEFIK_API_INSECURE"] == "true" {
			return true
		}
	}
	args = append(args, in.Args...)
	return slices.ContainsFunc(args, func(a string) bool {
		return a == "--api.insecure" || a == "--api.insecure=true"
	})
}

func readTraefikAPI(run func(...string) ([]byte, error)) ([]siteRoute, error) {
	routers, err := run("wget", "-qO-", "http://localhost:8080/api/http/routers")
	if err != nil {
		return nil, err
	}
	services, err := run("wget", "-qO-", "http://localhost:8080/api/http/services")
	if err != nil {
		return nil, err
	}
	return parseTraefikAPI(routers, services)
}

func portOf(upstream string) string {
	if i := strings.LastIndex(upstream, ":"); i >= 0 && !strings.HasSuffix(upstream, "]") {
		return upstream[i+1:]
	}
	return ""
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
