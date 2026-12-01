package topology

import (
	"encoding/json"
	"maps"
	"net"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// siteRoute is one route as a proxy's config states it, before the upstream
// is matched to a container.
type siteRoute struct {
	Domain, Path, Upstream string
}

// parseCaddyConfig reads the JSON that Caddy's admin API returns from
// /config/, which is also what caddy adapt prints for a Caddyfile.
func parseCaddyConfig(data []byte) ([]siteRoute, error) {
	var cfg struct {
		Apps struct {
			HTTP struct {
				Servers map[string]struct {
					Listen []string     `json:"listen"`
					Routes []caddyRoute `json:"routes"`
				} `json:"servers"`
			} `json:"http"`
		} `json:"apps"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	var out []siteRoute
	for _, s := range cfg.Apps.HTTP.Servers {
		catchAll := "*"
		if len(s.Listen) > 0 {
			catchAll = "*" + s.Listen[0][strings.LastIndex(s.Listen[0], ":"):]
		}
		out = walkCaddy(out, s.Routes, []string{catchAll}, "")
	}
	return out, nil
}

type caddyRoute struct {
	Match []struct {
		Host []string `json:"host"`
		Path []string `json:"path"`
	} `json:"match"`
	Handle []struct {
		Handler   string       `json:"handler"`
		Routes    []caddyRoute `json:"routes"`
		Upstreams []struct {
			Dial string `json:"dial"`
		} `json:"upstreams"`
	} `json:"handle"`
}

func walkCaddy(out []siteRoute, routes []caddyRoute, hosts []string, prefix string) []siteRoute {
	for _, r := range routes {
		hs, p := hosts, prefix
		for _, m := range r.Match {
			if len(m.Host) > 0 {
				hs = m.Host
			}
			if len(m.Path) > 0 {
				p = strings.TrimSuffix(m.Path[0], "*")
			}
		}
		for _, h := range r.Handle {
			switch h.Handler {
			case "subroute":
				out = walkCaddy(out, h.Routes, hs, p)
			case "reverse_proxy":
				for _, u := range h.Upstreams {
					for _, host := range hs {
						out = append(out, siteRoute{Domain: host, Path: p, Upstream: u.Dial})
					}
				}
			}
		}
	}
	return out
}

// nginxDirective is one directive of an nginx config, with its block.
type nginxDirective struct {
	name  string
	args  []string
	block []*nginxDirective
}

var nginxFileMarker = regexp.MustCompile(`(?m)^# configuration file (.+):$`)

// parseNginxDump reads the output of nginx -T: every loaded file, each after
// a "# configuration file <path>:" line, with include directives left as
// they are. Includes are followed into the files the dump holds. swagURL fills
// in SWAG's "name.*" server names.
func parseNginxDump(dump, swagURL string) []siteRoute {
	files := map[string][]*nginxDirective{}
	var order []string
	marks := nginxFileMarker.FindAllStringSubmatchIndex(dump, -1)
	for i, mk := range marks {
		end := len(dump)
		if i+1 < len(marks) {
			end = marks[i+1][0]
		}
		name := dump[mk[2]:mk[3]]
		files[name] = parseNginx(dump[mk[1]:end])
		order = append(order, name)
	}
	if len(order) == 0 {
		return nil
	}
	n := &nginxConf{files: files, swagURL: swagURL, upstreams: map[string]string{}}
	root := n.expand(files[order[0]], path.Dir(order[0]), 0)
	n.collectUpstreams(root)
	n.walk(root)
	return n.out
}

type nginxConf struct {
	files     map[string][]*nginxDirective
	swagURL   string
	upstreams map[string]string
	out       []siteRoute
}

// expand replaces include directives with the directives of the files they
// name, relative to prefix, the directory of the main config.
func (n *nginxConf) expand(ds []*nginxDirective, prefix string, depth int) []*nginxDirective {
	if depth > 10 {
		return nil
	}
	var out []*nginxDirective
	for _, d := range ds {
		if d.name == "include" && len(d.args) == 1 {
			pattern := d.args[0]
			if !path.IsAbs(pattern) {
				pattern = path.Join(prefix, pattern)
			}
			for name, inc := range n.files {
				if ok, _ := path.Match(pattern, name); ok {
					out = append(out, n.expand(inc, prefix, depth+1)...)
				}
			}
			continue
		}
		c := *d
		c.block = n.expand(d.block, prefix, depth+1)
		out = append(out, &c)
	}
	return out
}

func (n *nginxConf) collectUpstreams(ds []*nginxDirective) {
	for _, d := range ds {
		if d.name == "upstream" && len(d.args) == 1 {
			for _, s := range d.block {
				if s.name == "server" && len(s.args) > 0 {
					n.upstreams[d.args[0]] = s.args[0]
					break
				}
			}
			continue
		}
		n.collectUpstreams(d.block)
	}
}

func (n *nginxConf) walk(ds []*nginxDirective) {
	for _, d := range ds {
		switch d.name {
		case "server":
			n.server(d)
		case "stream":
		default:
			n.walk(d.block)
		}
	}
}

func (n *nginxConf) server(s *nginxDirective) {
	var names []string
	vars := map[string]string{}
	for _, d := range s.block {
		switch d.name {
		case "server_name":
			for _, name := range d.args {
				if name == "_" || name == "" || name == "localhost" || strings.HasPrefix(name, "~") {
					continue
				}
				names = append(names, swagDomain(name, n.swagURL))
			}
		case "set":
			if len(d.args) == 2 {
				vars[d.args[0]] = d.args[1]
			}
		}
	}
	if len(names) == 0 {
		return
	}
	n.locations(s.block, names, "", vars)
}

func (n *nginxConf) locations(ds []*nginxDirective, names []string, loc string, vars map[string]string) {
	local := maps.Clone(vars)
	for _, d := range ds {
		if d.name == "set" && len(d.args) == 2 {
			local[d.args[0]] = d.args[1]
		}
	}
	for _, d := range ds {
		switch d.name {
		case "location":
			p := loc
			if len(d.args) > 0 {
				p = d.args[len(d.args)-1]
				if len(d.args) > 1 && strings.HasPrefix(d.args[0], "~") {
					p = loc // a regex location says nothing readable about the path
				}
			}
			n.locations(d.block, names, p, local)
		case "proxy_pass":
			if len(d.args) == 1 {
				if up := n.upstream(expandVars(d.args[0], local)); up != "" {
					for _, name := range names {
						n.out = append(n.out, siteRoute{Domain: name, Path: strings.TrimSuffix(loc, "/"), Upstream: up})
					}
				}
			}
		}
	}
}

// upstream turns a proxy_pass target into "host:port", following upstream
// blocks. Loopback and unix socket targets are not containers and give "".
func (n *nginxConf) upstream(target string) string {
	if strings.HasPrefix(target, "unix:") || !strings.Contains(target, "://") {
		return ""
	}
	u, err := url.Parse(target)
	if err != nil || u.Host == "" {
		return ""
	}
	host := u.Host
	if s, ok := n.upstreams[u.Hostname()]; ok {
		host = s
	}
	h := host
	if hh, _, err := net.SplitHostPort(host); err == nil {
		h = hh
	}
	if h == "localhost" || strings.HasPrefix(h, "127.") || h == "::1" {
		return ""
	}
	return host
}

var nginxVar = regexp.MustCompile(`\$\{?([A-Za-z_][A-Za-z0-9_]*)\}?`)

func expandVars(s string, vars map[string]string) string {
	return nginxVar.ReplaceAllStringFunc(s, func(v string) string {
		name := "$" + strings.Trim(v[1:], "{}")
		return vars[name]
	})
}

// parseNginx splits nginx config text into directives. Quotes are removed
// and comments skipped; it accepts what nginx -T prints, not every corner of
// the grammar.
func parseNginx(text string) []*nginxDirective {
	toks := nginxTokens(text)
	ds, _ := nginxBlock(toks, 0)
	return ds
}

func nginxBlock(toks []string, i int) ([]*nginxDirective, int) {
	var out []*nginxDirective
	var cur *nginxDirective
	for i < len(toks) {
		t := toks[i]
		i++
		switch t {
		case "\x00;":
			if cur != nil {
				out = append(out, cur)
				cur = nil
			}
		case "\x00{":
			if cur == nil {
				cur = &nginxDirective{}
			}
			cur.block, i = nginxBlock(toks, i)
			out = append(out, cur)
			cur = nil
		case "\x00}":
			return out, i
		default:
			if cur == nil {
				cur = &nginxDirective{name: t}
			} else {
				cur.args = append(cur.args, t)
			}
		}
	}
	return out, i
}

// nginxTokens returns words and the structural characters, the latter
// prefixed with a NUL so a quoted ";" stays a word.
func nginxTokens(s string) []string {
	var out []string
	var word strings.Builder
	inWord := false
	flush := func() {
		if inWord {
			out = append(out, word.String())
			word.Reset()
			inWord = false
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '#':
			flush()
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case '"', '\'':
			flush()
			j := i + 1
			for j < len(s) && s[j] != c {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			out = append(out, s[i+1:min(j, len(s))])
			i = j
		case ';', '{', '}':
			flush()
			out = append(out, "\x00"+string(c))
		case ' ', '\t', '\n', '\r':
			flush()
		default:
			word.WriteByte(c)
			inWord = true
		}
	}
	flush()
	return out
}

// parseTraefikAPI reads /api/http/routers and /api/http/services, keeping
// the routers that labels can't show: those from the file provider.
func parseTraefikAPI(routers, services []byte) ([]siteRoute, error) {
	var rs []struct {
		Rule     string `json:"rule"`
		Service  string `json:"service"`
		Provider string `json:"provider"`
	}
	if err := json.Unmarshal(routers, &rs); err != nil {
		return nil, err
	}
	var ss []struct {
		Name         string `json:"name"`
		LoadBalancer struct {
			Servers []struct {
				URL string `json:"url"`
			} `json:"servers"`
		} `json:"loadBalancer"`
	}
	if err := json.Unmarshal(services, &ss); err != nil {
		return nil, err
	}
	var out []siteRoute
	for _, r := range rs {
		if r.Provider == "docker" || r.Provider == "internal" {
			continue
		}
		svc := r.Service
		if !strings.Contains(svc, "@") {
			svc += "@" + r.Provider
		}
		up := ""
		for _, s := range ss {
			if s.Name == svc && len(s.LoadBalancer.Servers) > 0 {
				if u, err := url.Parse(s.LoadBalancer.Servers[0].URL); err == nil {
					up = u.Host
				}
			}
		}
		p := ""
		if pm := pathRule.FindStringSubmatch(r.Rule); pm != nil {
			p = pm[1]
		}
		for _, hm := range hostRule.FindAllStringSubmatch(r.Rule, -1) {
			for _, q := range quoted.FindAllStringSubmatch(hm[1], -1) {
				out = append(out, siteRoute{Domain: q[1], Path: p, Upstream: up})
			}
		}
	}
	return out, nil
}
