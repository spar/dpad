// Package topology builds a map of one Docker host: its Compose projects and
// containers, the networks that join them, and the reverse proxy routes that
// send a domain to a container.
package topology

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// Map is everything the Map screen and dp graph draw.
type Map struct {
	Host       Host        `json:"host"`
	Containers []Container `json:"containers"` // by project, then name
	Networks   []Network   `json:"networks"`   // user-defined networks some container joins, by name
	Proxies    []Proxy     `json:"proxies"`    // reverse proxies found, by name
	Routes     []Route     `json:"routes"`     // by proxy, then domain
	Notes      []string    `json:"notes"`      // what could not be read, one line each
}

// Host is the daemon's machine, from /info.
type Host struct {
	Name   string `json:"name"`
	OS     string `json:"os"`
	Docker string `json:"docker"`
	CPUs   int    `json:"cpus"`
	Memory int64  `json:"memory"`
}

// Container is one container and how it is reached.
type Container struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Image     string     `json:"image"`
	Project   string     `json:"project"`
	Service   string     `json:"service"`
	State     string     `json:"state"`
	Health    string     `json:"health"`
	ExitCode  int        `json:"exitCode"`
	Ports     []Port     `json:"ports"`     // published on the host, by host port
	Endpoints []Endpoint `json:"endpoints"` // user-defined networks only, by network
}

// Port is a container port published on the host.
type Port struct {
	HostIP    string `json:"hostIP"`
	Host      string `json:"host"`
	Container string `json:"container"` // "80/tcp"
}

// Endpoint is a container's place on one network.
type Endpoint struct {
	Network  string   `json:"network"`
	IP       string   `json:"ip"`
	DNSNames []string `json:"dnsNames"` // names peers on this network resolve to it
}

// Network is a user-defined network.
type Network struct {
	Name     string `json:"name"`
	Driver   string `json:"driver"`
	Subnet   string `json:"subnet"`
	Project  string `json:"project"` // the Compose project that created it, if any
	Internal bool   `json:"internal"`
}

// Kind is a family of reverse proxy, which decides where its routes live.
type Kind string

const (
	Caddy             Kind = "caddy"
	CaddyDockerProxy  Kind = "caddy-docker-proxy"
	Traefik           Kind = "traefik"
	NginxProxyManager Kind = "nginx-proxy-manager"
	SWAG              Kind = "swag"
	NginxProxy        Kind = "nginx-proxy"
	Nginx             Kind = "nginx"
)

// Proxy is a reverse proxy container.
type Proxy struct {
	Name string `json:"name"` // container name
	Kind Kind   `json:"kind"`
	// Source says where its routes came from: "labels", "env", "admin API",
	// "Caddyfile", "nginx -T" or "API". Empty when none were read.
	Source string `json:"source"`
}

// Route sends requests for a domain, and optionally a path, through a proxy
// to an upstream.
type Route struct {
	Domain   string `json:"domain"`
	Path     string `json:"path"`     // "" for the whole site
	Proxy    string `json:"proxy"`    // proxy container name
	Upstream string `json:"upstream"` // as the proxy names it, e.g. "grafana:3000"
	Target   string `json:"target"`   // container name, "" when the upstream is not a container here
	Port     string `json:"port"`
	Source   string `json:"source"`
}

// Container returns the container named name.
func (m *Map) Container(name string) (Container, bool) {
	i := slices.IndexFunc(m.Containers, func(c Container) bool { return c.Name == name })
	if i < 0 {
		return Container{}, false
	}
	return m.Containers[i], true
}

// Proxy returns the proxy named name.
func (m *Map) Proxy(name string) (Proxy, bool) {
	i := slices.IndexFunc(m.Proxies, func(p Proxy) bool { return p.Name == name })
	if i < 0 {
		return Proxy{}, false
	}
	return m.Proxies[i], true
}

// IsProxy reports whether the container named name is a reverse proxy.
func (m *Map) IsProxy(name string) bool {
	_, ok := m.Proxy(name)
	return ok
}

// Network returns the network named name.
func (m *Map) Network(name string) (Network, bool) {
	i := slices.IndexFunc(m.Networks, func(n Network) bool { return n.Name == name })
	if i < 0 {
		return Network{}, false
	}
	return m.Networks[i], true
}

// Members lists the containers on network name.
func (m *Map) Members(name string) []Container {
	var out []Container
	for _, c := range m.Containers {
		if slices.ContainsFunc(c.Endpoints, func(e Endpoint) bool { return e.Network == name }) {
			out = append(out, c)
		}
	}
	return out
}

// Shared reports whether containers from more than one project (standalone
// containers count as their own) use network name. These are the networks
// worth drawing on their own: a project's private networks go with it.
func (m *Map) Shared(name string) bool {
	seen := map[string]bool{}
	for _, c := range m.Members(name) {
		seen[c.group()] = true
	}
	return len(seen) > 1
}

// Projects lists the Compose project names in order, with "" last for
// containers outside Compose.
func (m *Map) Projects() []string {
	var out []string
	for _, c := range m.Containers {
		if !slices.Contains(out, c.Project) {
			out = append(out, c.Project)
		}
	}
	return out
}

// RoutesTo lists the routes that end at the container named name.
func (m *Map) RoutesTo(name string) []Route {
	var out []Route
	for _, r := range m.Routes {
		if r.Target == name {
			out = append(out, r)
		}
	}
	return out
}

// ShortName is a container's name without its Compose project prefix and
// replica suffix: "api" for bookshop-api-1.
func (c Container) ShortName() string {
	if c.Project != "" && c.Service != "" && strings.HasPrefix(c.Name, c.Project+"-"+c.Service+"-") {
		return c.Service
	}
	return c.Name
}

// Status is the container's state in one word: its health when running
// with a healthcheck, "exit N" when it stopped.
func (c Container) Status() string {
	switch {
	case c.State == "running" && c.Health != "":
		return c.Health
	case c.State == "exited":
		return "exit " + strconv.Itoa(c.ExitCode)
	}
	return c.State
}

func (c Container) group() string { return cmp.Or(c.Project, "/"+c.Name) }
