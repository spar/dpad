package topology

import (
	"maps"
	"net/netip"
	"slices"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
)

// spec describes a test container.
type spec struct {
	name, image, project string
	labels               map[string]string
	env                  []string
	nets                 map[string]string // network → IP
	aliases              []string
	ports                map[string]string // container port → host port
	exposed              []string
	state                container.ContainerState
}

func (s spec) inspect() container.InspectResponse {
	labels := maps.Clone(s.labels)
	if labels == nil {
		labels = map[string]string{}
	}
	if s.project != "" {
		labels[composeProject] = s.project
		labels[composeService] = s.name
	}
	name := s.name
	if s.project != "" {
		name = s.project + "-" + s.name + "-1"
	}
	cfg := &container.Config{Image: s.image, Labels: labels, Env: s.env, ExposedPorts: network.PortSet{}}
	for _, p := range s.exposed {
		cfg.ExposedPorts[network.MustParsePort(p)] = struct{}{}
	}
	ns := &container.NetworkSettings{Ports: network.PortMap{}, Networks: map[string]*network.EndpointSettings{}}
	for n, ip := range s.nets {
		ep := &network.EndpointSettings{DNSNames: []string{name, s.name}, Aliases: s.aliases}
		if ip != "" {
			ep.IPAddress = netip.MustParseAddr(ip)
		}
		ns.Networks[n] = ep
	}
	for c, h := range s.ports {
		ns.Ports[network.MustParsePort(c)] = []network.PortBinding{{HostPort: h}}
	}
	state := s.state
	if state == "" {
		state = container.StateRunning
	}
	return container.InspectResponse{
		ID: name + "000000000000", Name: "/" + name, Config: cfg, NetworkSettings: ns,
		State: &container.State{Status: state},
	}
}

func build(specs ...spec) Map {
	var in []container.InspectResponse
	nets := map[string]bool{}
	for _, s := range specs {
		in = append(in, s.inspect())
		for n := range s.nets {
			nets[n] = true
		}
	}
	var list []network.Summary
	for n := range nets {
		list = append(list, network.Summary{Network: network.Network{Name: n, Driver: "bridge"}})
	}
	return Build(Host{Name: "test"}, in, list)
}

func TestDetectKind(t *testing.T) {
	cases := map[string]Kind{
		"caddy:2":                              Caddy,
		"lucaslorentz/caddy-docker-proxy:2.9":  CaddyDockerProxy,
		"traefik:v3.6":                         Traefik,
		"docker.io/library/traefik@sha256:abc": Traefik,
		"jc21/nginx-proxy-manager:latest":      NginxProxyManager,
		"lscr.io/linuxserver/swag":             SWAG,
		"linuxserver/letsencrypt":              SWAG,
		"nginxproxy/nginx-proxy:1.6":           NginxProxy,
		"nginx:alpine":                         Nginx,
		"registry.example.com:5000/nginx:1.27": Nginx,
		"nginxinc/nginx-unprivileged":          Nginx,
	}
	for image, want := range cases {
		if got, ok := DetectKind(image); !ok || got != want {
			t.Errorf("DetectKind(%q) = %q, %v; want %q", image, got, ok, want)
		}
	}
	for image, want := range map[string]Kind{"ghcr.io/caddybuilds/caddy-cloudflare:latest": Caddy, "caddy-caddy": Caddy, "my_traefik:3": Traefik} {
		if got, ok := DetectKind(image); !ok || got != want {
			t.Errorf("DetectKind(%q) = %q, %v; want %q", image, got, ok, want)
		}
	}
	for _, image := range []string{"postgres:16", "grafana/grafana", "caddybuilder", "nginxish", ""} {
		if k, ok := DetectKind(image); ok {
			t.Errorf("DetectKind(%q) = %q, want none", image, k)
		}
	}
}

func TestTraefikLabelRoutes(t *testing.T) {
	m := build(
		spec{name: "traefik", image: "traefik:v3.6", nets: map[string]string{"edge": "10.0.0.2"}},
		spec{name: "grafana", image: "grafana/grafana", project: "monitoring", nets: map[string]string{"edge": "10.0.0.3"}, labels: map[string]string{
			"traefik.http.routers.graf.rule":                      "Host(`grafana.home.arpa`) && PathPrefix(`/dash`)",
			"traefik.http.services.graf.loadbalancer.server.port": "3000",
		}},
		spec{name: "hidden", image: "nginx", labels: map[string]string{
			"traefik.enable":                   "false",
			"traefik.http.routers.hidden.rule": "Host(`hidden.home.arpa`)",
		}},
	)
	want := []Route{{Domain: "grafana.home.arpa", Path: "/dash", Proxy: "traefik", Upstream: "monitoring-grafana-1:3000", Target: "monitoring-grafana-1", Port: "3000", Source: "labels"}}
	if !slices.Equal(m.Routes, want) {
		t.Errorf("routes = %+v\nwant %+v", m.Routes, want)
	}
	if p, _ := m.Proxy("traefik"); p.Source != "labels" {
		t.Errorf("traefik source = %q", p.Source)
	}
}

func TestLabelRoutesNeedTheirProxy(t *testing.T) {
	m := build(spec{name: "app", image: "whoami", labels: map[string]string{"traefik.http.routers.app.rule": "Host(`app.local`)"}})
	if len(m.Routes) != 0 {
		t.Errorf("routes without a Traefik container: %+v", m.Routes)
	}
}

func TestCaddyDockerProxyLabels(t *testing.T) {
	m := build(
		spec{name: "cdp", image: "lucaslorentz/caddy-docker-proxy:2.9"},
		spec{name: "whoami", image: "traefik/whoami", labels: map[string]string{
			"caddy":               "who.example.com, https://alt.example.com/api/*",
			"caddy.reverse_proxy": "{{upstreams 8080}}",
			"caddy_1":             ":9000",
		}},
	)
	var got []string
	for _, r := range m.Routes {
		got = append(got, r.Domain+r.Path+" "+r.Upstream)
	}
	want := []string{"alt.example.com/api whoami:8080", "who.example.com whoami:8080"}
	if !slices.Equal(got, want) {
		t.Errorf("routes = %q, want %q", got, want)
	}
}

func TestNginxProxyEnv(t *testing.T) {
	m := build(
		spec{name: "np", image: "nginxproxy/nginx-proxy"},
		spec{name: "wiki", image: "wiki", env: []string{"VIRTUAL_HOST=wiki.local, docs.local"}, exposed: []string{"3000/tcp"}},
	)
	if len(m.Routes) != 2 || m.Routes[0].Domain != "docs.local" || m.Routes[0].Upstream != "wiki:3000" || m.Routes[0].Target != "wiki" {
		t.Errorf("routes = %+v", m.Routes)
	}
}

func TestSwagLabels(t *testing.T) {
	m := build(
		spec{name: "swag", image: "lscr.io/linuxserver/swag", env: []string{"URL=example.com"}, nets: map[string]string{"proxy": "10.1.0.2"}},
		spec{name: "jellyfin", image: "jellyfin/jellyfin", labels: map[string]string{"swag": "enable", "swag_port": "8096"}, nets: map[string]string{"proxy": "10.1.0.3"}},
	)
	want := Route{Domain: "jellyfin.example.com", Proxy: "swag", Upstream: "jellyfin:8096", Target: "jellyfin", Port: "8096", Source: "labels"}
	if len(m.Routes) != 1 || m.Routes[0] != want {
		t.Errorf("routes = %+v", m.Routes)
	}
}

func TestResolvePrefersSharedNetwork(t *testing.T) {
	m := build(
		spec{name: "caddy", image: "caddy", nets: map[string]string{"front": "10.2.0.2"}},
		spec{name: "web", image: "a", project: "one", nets: map[string]string{"one_default": "10.3.0.2"}},
		spec{name: "web", image: "b", project: "two", nets: map[string]string{"front": "10.2.0.3"}, aliases: []string{"shop"}},
		spec{name: "dockge", image: "louislam/dockge", project: "tools", state: container.StateExited},
	)
	cases := map[string]string{
		"web:80":      "two-web-1",
		"shop:80":     "two-web-1",
		"10.3.0.2:80": "one-web-1",
		"one-web-1":   "one-web-1",
		"10.9.9.9:80": "",
		"example.com": "",
	}
	for up, want := range cases {
		if got := m.resolve("caddy", up); got != want {
			t.Errorf("resolve(%q) = %q, want %q", up, got, want)
		}
	}
}

func TestSharedNetworks(t *testing.T) {
	m := build(
		spec{name: "caddy", image: "caddy", nets: map[string]string{"edge": ""}},
		spec{name: "web", image: "a", project: "shop", nets: map[string]string{"edge": "", "shop_default": ""}},
		spec{name: "db", image: "b", project: "shop", nets: map[string]string{"shop_default": ""}},
	)
	if !m.Shared("edge") || m.Shared("shop_default") {
		t.Errorf("Shared: edge %v, shop_default %v", m.Shared("edge"), m.Shared("shop_default"))
	}
	if got := m.Projects(); !slices.Equal(got, []string{"shop", ""}) {
		t.Errorf("Projects() = %q", got)
	}
	if c, _ := m.Container("shop-web-1"); c.ShortName() != "web" {
		t.Errorf("ShortName = %q", c.ShortName())
	}
}

func TestContainerStatus(t *testing.T) {
	cases := []struct {
		c    Container
		want string
	}{
		{Container{State: "running", Health: "healthy"}, "healthy"},
		{Container{State: "running"}, "running"},
		{Container{State: "exited", ExitCode: 137}, "exit 137"},
		{Container{State: "paused"}, "paused"},
	}
	for _, tc := range cases {
		if got := tc.c.Status(); got != tc.want {
			t.Errorf("Status(%+v) = %q, want %q", tc.c, got, tc.want)
		}
	}
}

func TestBuildPorts(t *testing.T) {
	m := build(spec{name: "web", image: "a", ports: map[string]string{"80/tcp": "8080", "443/tcp": "8443"}})
	c, _ := m.Container("web")
	if len(c.Ports) != 2 || c.Ports[0].Host != "8080" || c.Ports[0].Container != "80/tcp" {
		t.Errorf("ports = %+v", c.Ports)
	}
}

func TestDetectByLabelOrProgram(t *testing.T) {
	cases := []struct {
		in   container.InspectResponse
		want Kind
	}{
		{container.InspectResponse{Config: &container.Config{Image: "sha256:3123006362e0", Labels: map[string]string{"org.opencontainers.image.title": "Caddy"}}}, Caddy},
		{container.InspectResponse{Path: "caddy", Args: []string{"run"}, Config: &container.Config{Image: "home/proxy:v2"}}, Caddy},
		{container.InspectResponse{Path: "/entrypoint.sh", Args: []string{"traefik", "--api"}, Config: &container.Config{Image: "edge"}}, Traefik},
		{container.InspectResponse{Path: "/docker-entrypoint.sh", Args: []string{"nginx", "-g", "daemon off;"}, Config: &container.Config{Image: "site"}}, Nginx},
	}
	for _, tc := range cases {
		if got, ok := detect(tc.in); !ok || got != tc.want {
			t.Errorf("detect(%s %s) = %q, want %q", tc.in.Config.Image, tc.in.Path, got, tc.want)
		}
	}
	if k, ok := detect(container.InspectResponse{Path: "postgres", Config: &container.Config{Image: "db"}}); ok {
		t.Errorf("postgres detected as %q", k)
	}
}
