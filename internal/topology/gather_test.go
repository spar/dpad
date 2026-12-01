package topology

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
)

type fakeSource struct {
	specs []spec
	// output answers Output by container name and the command's first word.
	output map[string]string
	execs  []string
}

func (f *fakeSource) Containers(context.Context, bool) ([]container.Summary, error) {
	var out []container.Summary
	for _, s := range f.specs {
		in := s.inspect()
		out = append(out, container.Summary{ID: in.ID})
	}
	return out, nil
}

func (f *fakeSource) Inspect(_ context.Context, id string) (container.InspectResponse, error) {
	for _, s := range f.specs {
		if in := s.inspect(); in.ID == id {
			return in, nil
		}
	}
	return container.InspectResponse{}, errors.New("no such container")
}

func (f *fakeSource) Networks(context.Context) ([]network.Summary, error) {
	return []network.Summary{{Network: network.Network{Name: "edge"}}}, nil
}

func (f *fakeSource) Output(_ context.Context, id string, cmd []string) ([]byte, error) {
	name := strings.TrimSuffix(id, "000000000000")
	f.execs = append(f.execs, name+": "+strings.Join(cmd, " "))
	if out, ok := f.output[name+" "+cmd[0]]; ok {
		return []byte(out), nil
	}
	return nil, errors.New(cmd[0] + ": not found")
}

func TestGatherReadsProxyConfig(t *testing.T) {
	src := &fakeSource{
		specs: []spec{
			{name: "caddy", image: "caddy:2", nets: map[string]string{"edge": "10.0.0.2"}},
			{name: "grafana", image: "grafana/grafana", nets: map[string]string{"edge": "10.0.0.3"}},
			{name: "web", image: "nginx:alpine"},
			{name: "npm", image: "jc21/nginx-proxy-manager", state: container.StateExited},
		},
		output: map[string]string{
			// the admin API is off, so the Caddyfile is adapted
			"caddy caddy": `{"apps":{"http":{"servers":{"s":{"routes":[{"match":[{"host":["g.lan"]}],"handle":[{"handler":"reverse_proxy","upstreams":[{"dial":"grafana:3000"}]}]}]}}}}}`,
			"web nginx":   "# configuration file /etc/nginx/nginx.conf:\nserver { server_name _; root /srv; }\n",
		},
	}
	m, err := Gather(context.Background(), src, Host{}, Options{ReadProxyConfig: true})
	if err != nil {
		t.Fatal(err)
	}
	want := []Route{{Domain: "g.lan", Proxy: "caddy", Upstream: "grafana:3000", Target: "grafana", Port: "3000", Source: "Caddyfile"}}
	if !slices.Equal(m.Routes, want) {
		t.Errorf("routes = %+v", m.Routes)
	}
	var names []string
	for _, p := range m.Proxies {
		names = append(names, p.Name)
	}
	// web serves files, and the stopped npm is never exec'd into
	if !slices.Equal(names, []string{"caddy", "npm"}) {
		t.Errorf("proxies = %q", names)
	}
	if slices.ContainsFunc(src.execs, func(e string) bool { return strings.HasPrefix(e, "npm:") }) {
		t.Errorf("ran a command in a stopped container: %q", src.execs)
	}
}

func TestGatherWithoutProxyConfig(t *testing.T) {
	src := &fakeSource{specs: []spec{{name: "caddy", image: "caddy:2"}}}
	m, err := Gather(context.Background(), src, Host{}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(src.execs) != 0 {
		t.Errorf("ran %q with proxy config reading off", src.execs)
	}
	if len(m.Proxies) != 1 || len(m.Notes) != 0 {
		t.Errorf("proxies %+v, notes %q", m.Proxies, m.Notes)
	}
}

func TestGatherNotesFailures(t *testing.T) {
	src := &fakeSource{specs: []spec{{name: "caddy", image: "caddy:2"}}}
	m, err := Gather(context.Background(), src, Host{}, Options{ReadProxyConfig: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Notes) != 1 || !strings.HasPrefix(m.Notes[0], "caddy: could not read its routes") {
		t.Errorf("notes = %q", m.Notes)
	}
}
