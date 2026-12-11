package topology

import (
	"cmp"
	"net"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"

	"github.com/spar/dpad/internal/sortslice"
)

const (
	composeProject = "com.docker.compose.project"
	composeService = "com.docker.compose.service"
)

// builtinNetworks are left off the map: every container that isn't on a
// user network is on bridge, which connects nothing by name.
var builtinNetworks = []string{"bridge", "host", "none"}

// Build makes a Map from inspected containers and the network list, with the
// routes that labels and environment variables declare. Routes kept in a
// proxy's own config are added by Gather.
func Build(host Host, inspected []container.InspectResponse, networks []network.Summary) Map {
	m := Map{Host: host}
	used := map[string]bool{}
	for _, in := range inspected {
		c := containerOf(in)
		for _, e := range c.Endpoints {
			used[e.Network] = true
		}
		m.Containers = append(m.Containers, c)
		if kind, ok := detect(in); ok {
			m.Proxies = append(m.Proxies, Proxy{Name: c.Name, Kind: kind})
		}
	}
	sortslice.Func(m.Containers, func(a, b Container) int {
		if (a.Project == "") != (b.Project == "") {
			if a.Project == "" {
				return 1
			}
			return -1
		}
		return cmp.Or(cmp.Compare(a.Project, b.Project), cmp.Compare(a.Name, b.Name))
	})
	sortslice.Func(m.Proxies, func(a, b Proxy) int { return cmp.Compare(a.Name, b.Name) })
	for _, n := range networks {
		if !used[n.Name] {
			continue
		}
		subnet := ""
		if len(n.IPAM.Config) > 0 && n.IPAM.Config[0].Subnet.IsValid() {
			subnet = n.IPAM.Config[0].Subnet.String()
		}
		m.Networks = append(m.Networks, Network{Name: n.Name, Driver: n.Driver, Subnet: subnet, Project: n.Labels[composeProject], Internal: n.Internal})
	}
	sortslice.Func(m.Networks, func(a, b Network) int { return cmp.Compare(a.Name, b.Name) })
	swagURL := ""
	if p, ok := m.proxyOf(SWAG); ok {
		for _, in := range inspected {
			if strings.TrimPrefix(in.Name, "/") == p.Name && in.Config != nil {
				swagURL = envMap(in.Config.Env)["URL"]
			}
		}
	}
	for _, in := range inspected {
		m.addLabelRoutes(in, swagURL)
	}
	m.sortRoutes()
	return m
}

func containerOf(in container.InspectResponse) Container {
	c := Container{ID: in.ID, Name: strings.TrimPrefix(in.Name, "/")}
	if in.Config != nil {
		c.Image = in.Config.Image
		c.Project, c.Service = in.Config.Labels[composeProject], in.Config.Labels[composeService]
	}
	if st := in.State; st != nil {
		c.State, c.ExitCode = string(st.Status), st.ExitCode
		if st.Health != nil && st.Status == container.StateRunning {
			c.Health = string(st.Health.Status)
		}
	}
	if ns := in.NetworkSettings; ns != nil {
		for port, bindings := range ns.Ports {
			for _, b := range bindings {
				if b.HostPort == "" {
					continue
				}
				ip := ""
				if b.HostIP.IsValid() && !b.HostIP.IsUnspecified() {
					ip = b.HostIP.String()
				}
				p := Port{HostIP: ip, Host: b.HostPort, Container: port.String()}
				if !slices.ContainsFunc(c.Ports, func(q Port) bool { return q.Host == p.Host && q.HostIP == p.HostIP }) {
					c.Ports = append(c.Ports, p)
				}
			}
		}
		sortslice.Func(c.Ports, func(a, b Port) int {
			return cmp.Or(cmp.Compare(len(a.Host), len(b.Host)), cmp.Compare(a.Host, b.Host), cmp.Compare(a.HostIP, b.HostIP))
		})
		for name, ep := range ns.Networks {
			if slices.Contains(builtinNetworks, name) || ep == nil {
				continue
			}
			e := Endpoint{Network: name}
			if ep.IPAddress.IsValid() {
				e.IP = ep.IPAddress.String()
			}
			for _, n := range append(slices.Clone(ep.DNSNames), ep.Aliases...) {
				if !slices.Contains(e.DNSNames, n) && !isShortID(n, in.ID) {
					e.DNSNames = append(e.DNSNames, n)
				}
			}
			c.Endpoints = append(c.Endpoints, e)
		}
		sortslice.Func(c.Endpoints, func(a, b Endpoint) int { return cmp.Compare(a.Network, b.Network) })
	}
	return c
}

// isShortID reports whether name is the 12-character ID Docker adds as a DNS
// name, which says nothing a reader can use.
func isShortID(name, id string) bool { return len(name) == 12 && strings.HasPrefix(id, name) }

// DetectKind tells which reverse proxy an image runs, from its repository
// name without registry or tag.
func DetectKind(image string) (Kind, bool) {
	repo := image
	if i := strings.IndexAny(repo, "@"); i >= 0 {
		repo = repo[:i]
	}
	if i := strings.LastIndex(repo, ":"); i > strings.LastIndex(repo, "/") {
		repo = repo[:i]
	}
	repo = strings.ToLower(repo)
	last := repo[strings.LastIndex(repo, "/")+1:]
	switch {
	case strings.Contains(repo, "caddy-docker-proxy"):
		return CaddyDockerProxy, true
	case last == "caddy":
		return Caddy, true
	case last == "traefik":
		return Traefik, true
	case last == "nginx-proxy-manager":
		return NginxProxyManager, true
	case last == "swag" || last == "letsencrypt" && strings.Contains(repo, "linuxserver"):
		return SWAG, true
	case last == "nginx-proxy":
		return NginxProxy, true
	case last == "nginx" || last == "nginx-unprivileged" || last == "openresty":
		return Nginx, true
	}
	// Custom builds such as caddy-cloudflare or a Compose project's
	// caddy-caddy keep the name as one word of theirs.
	words := strings.FieldsFunc(last, func(r rune) bool { return r == '-' || r == '_' || r == '.' })
	switch {
	case slices.Contains(words, "caddy"):
		return Caddy, true
	case slices.Contains(words, "traefik"):
		return Traefik, true
	}
	return "", false
}

// detect tells which reverse proxy a container runs: by image name, else
// by the image's OCI title, else by the program it runs. Images built
// locally or referenced by ID have no telling name but keep the base
// image's label and command.
func detect(in container.InspectResponse) (Kind, bool) {
	if in.Config == nil {
		return "", false
	}
	if kind, ok := DetectKind(in.Config.Image); ok {
		return kind, true
	}
	switch strings.ToLower(in.Config.Labels["org.opencontainers.image.title"]) {
	case "caddy":
		return Caddy, true
	case "traefik":
		return Traefik, true
	}
	prog := in.Path
	if strings.HasSuffix(prog, ".sh") && len(in.Args) > 0 {
		prog = in.Args[0] // an entrypoint script handing over to the program
	}
	switch path.Base(prog) {
	case "caddy":
		return Caddy, true
	case "traefik":
		return Traefik, true
	case "nginx", "openresty":
		return Nginx, true
	}
	return "", false
}

// proxyOf returns the first proxy of kind, preferring a running one.
func (m *Map) proxyOf(kinds ...Kind) (Proxy, bool) {
	var found Proxy
	ok := false
	for _, p := range m.Proxies {
		if !slices.Contains(kinds, p.Kind) {
			continue
		}
		if c, _ := m.Container(p.Name); c.State == "running" {
			return p, true
		}
		if !ok {
			found, ok = p, true
		}
	}
	return found, ok
}

func (m *Map) markSource(proxy, source string) {
	for i := range m.Proxies {
		if m.Proxies[i].Name == proxy && m.Proxies[i].Source == "" {
			m.Proxies[i].Source = source
		}
	}
}

func (m *Map) addRoute(r Route) {
	r.Path = strings.TrimSuffix(r.Path, "/")
	if r.Target == "" {
		r.Target = m.resolve(r.Proxy, r.Upstream)
	}
	if slices.ContainsFunc(m.Routes, func(o Route) bool {
		return o.Domain == r.Domain && o.Path == r.Path && o.Proxy == r.Proxy && o.Target == r.Target
	}) {
		return
	}
	m.Routes = append(m.Routes, r)
}

func (m *Map) sortRoutes() {
	sortslice.Stable(m.Routes, func(a, b Route) int {
		return cmp.Or(cmp.Compare(a.Proxy, b.Proxy), cmp.Compare(a.Domain, b.Domain), cmp.Compare(a.Path, b.Path))
	})
}

var (
	hostRule = regexp.MustCompile(`Host\(([^)]*)\)`)
	pathRule = regexp.MustCompile("PathPrefix\\(\\s*`([^`]*)`")
	quoted   = regexp.MustCompile("`([^`]*)`")
	// upstreamsPort reads the port from caddy-docker-proxy's
	// {{upstreams 8080}} or {{upstreams http 8080}}.
	upstreamsPort = regexp.MustCompile(`\{\{\s*upstreams\b[^}]*?(\d+)\s*\}\}`)
	// caddySiteLabel matches caddy-docker-proxy's site labels: caddy, caddy_0, caddy_1…
	caddySiteLabel = regexp.MustCompile(`^caddy(_\d+)?$`)
)

func (m *Map) addLabelRoutes(in container.InspectResponse, swagURL string) {
	if in.Config == nil {
		return
	}
	name := strings.TrimPrefix(in.Name, "/")
	labels := in.Config.Labels
	if p, ok := m.proxyOf(Traefik); ok && labels["traefik.enable"] != "false" {
		for k, rule := range labels {
			router, ok := strings.CutPrefix(k, "traefik.http.routers.")
			if !ok || !strings.HasSuffix(router, ".rule") {
				continue
			}
			router = strings.TrimSuffix(router, ".rule")
			service := cmp.Or(labels["traefik.http.routers."+router+".service"], router)
			port := labels["traefik.http.services."+service+".loadbalancer.server.port"]
			if port == "" {
				port = soleServicePort(labels)
			}
			if port == "" {
				port = soleExposedPort(in)
			}
			path := ""
			if pm := pathRule.FindStringSubmatch(rule); pm != nil {
				path = pm[1]
			}
			for _, hm := range hostRule.FindAllStringSubmatch(rule, -1) {
				for _, q := range quoted.FindAllStringSubmatch(hm[1], -1) {
					m.addRoute(Route{Domain: q[1], Path: path, Proxy: p.Name, Upstream: joinHostPort(name, port), Target: name, Port: port, Source: "labels"})
					m.markSource(p.Name, "labels")
				}
			}
		}
	}
	if p, ok := m.proxyOf(CaddyDockerProxy); ok {
		for k, site := range labels {
			if !caddySiteLabel.MatchString(k) {
				continue
			}
			port := ""
			if pm := upstreamsPort.FindStringSubmatch(labels[k+".reverse_proxy"]); pm != nil {
				port = pm[1]
			}
			for _, addr := range strings.FieldsFunc(site, func(r rune) bool { return r == ',' || r == ' ' }) {
				domain, path := siteAddress(addr)
				if domain == "" {
					continue
				}
				m.addRoute(Route{Domain: domain, Path: path, Proxy: p.Name, Upstream: joinHostPort(name, port), Target: name, Port: port, Source: "labels"})
				m.markSource(p.Name, "labels")
			}
		}
	}
	if p, ok := m.proxyOf(NginxProxy); ok {
		env := envMap(in.Config.Env)
		port := cmp.Or(env["VIRTUAL_PORT"], soleExposedPort(in), "80")
		for host := range strings.SplitSeq(env["VIRTUAL_HOST"], ",") {
			if host = strings.TrimSpace(host); host != "" {
				m.addRoute(Route{Domain: host, Path: env["VIRTUAL_PATH"], Proxy: p.Name, Upstream: joinHostPort(name, port), Target: name, Port: port, Source: "env"})
				m.markSource(p.Name, "env")
			}
		}
	}
	if p, ok := m.proxyOf(SWAG); ok && labels["swag"] == "enable" {
		port := cmp.Or(labels["swag_port"], soleExposedPort(in), "80")
		for host := range strings.SplitSeq(cmp.Or(labels["swag_url"], name+".*"), ",") {
			if host = strings.TrimSpace(host); host != "" {
				m.addRoute(Route{Domain: swagDomain(host, swagURL), Proxy: p.Name, Upstream: joinHostPort(cmp.Or(labels["swag_address"], name), port), Port: port, Source: "labels"})
				m.markSource(p.Name, "labels")
			}
		}
	}
}

// swagDomain fills in SWAG's "name.*" server names with the domain from the
// SWAG container's URL setting.
func swagDomain(host, url string) string {
	if strings.HasSuffix(host, ".*") && url != "" {
		return strings.TrimSuffix(host, "*") + url
	}
	return host
}

// siteAddress splits a Caddy site address such as "https://app.example.com/api"
// into its host and path; a bare port such as ":8080" has no host.
func siteAddress(addr string) (string, string) {
	addr = strings.TrimPrefix(strings.TrimPrefix(addr, "https://"), "http://")
	host, path, _ := strings.Cut(addr, "/")
	if path != "" {
		path = "/" + strings.TrimSuffix(path, "*")
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return host, path
}

func soleServicePort(labels map[string]string) string {
	port := ""
	for k, v := range labels {
		if strings.HasPrefix(k, "traefik.http.services.") && strings.HasSuffix(k, ".loadbalancer.server.port") {
			if port != "" && port != v {
				return ""
			}
			port = v
		}
	}
	return port
}

func soleExposedPort(in container.InspectResponse) string {
	if in.Config == nil || len(in.Config.ExposedPorts) != 1 {
		return ""
	}
	for p := range in.Config.ExposedPorts {
		return p.Port()
	}
	return ""
}

func envMap(env []string) map[string]string {
	out := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		out[k] = v
	}
	return out
}

func joinHostPort(host, port string) string {
	if port == "" {
		return host
	}
	return net.JoinHostPort(host, port)
}

// resolve finds the container a proxy reaches as upstream, a "host:port"
// or a bare host. Names are looked up on the networks the proxy shares with
// the container first, the way Docker's DNS would answer them.
func (m *Map) resolve(proxy, upstream string) string {
	host := upstream
	if h, _, err := net.SplitHostPort(upstream); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return ""
	}
	if net.ParseIP(host) != nil {
		for _, c := range m.Containers {
			if slices.ContainsFunc(c.Endpoints, func(e Endpoint) bool { return e.IP == host }) {
				return c.Name
			}
		}
		return ""
	}
	var proxyNets []string
	if p, ok := m.Container(proxy); ok {
		for _, e := range p.Endpoints {
			proxyNets = append(proxyNets, e.Network)
		}
	}
	fallback := ""
	for _, c := range m.Containers {
		if c.Name == proxy {
			continue
		}
		for _, e := range c.Endpoints {
			if c.Name != host && !slices.Contains(e.DNSNames, host) {
				continue
			}
			if len(proxyNets) == 0 || slices.Contains(proxyNets, e.Network) {
				return c.Name
			}
			if fallback == "" {
				fallback = c.Name
			}
		}
		if c.Name == host && fallback == "" {
			fallback = c.Name
		}
	}
	if fallback != "" {
		return fallback
	}
	// A stopped container keeps no DNS names, but Compose would give it its
	// service name again; containers on the host network have none at all.
	for _, c := range m.Containers {
		if c.Name != proxy && c.Service == host {
			return c.Name
		}
	}
	return ""
}
