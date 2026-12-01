package topology

import (
	"slices"
	"testing"
)

func TestParseCaddyConfig(t *testing.T) {
	cfg := `{"apps":{"http":{"servers":{"srv0":{"listen":[":443"],"routes":[
	  {"match":[{"host":["grafana.home.arpa"]}],"handle":[{"handler":"subroute","routes":[
	    {"match":[{"path":["/api/*"]}],"handle":[{"handler":"reverse_proxy","upstreams":[{"dial":"api:8080"}]}]},
	    {"handle":[{"handler":"reverse_proxy","upstreams":[{"dial":"grafana:3000"}]}]}
	  ]}]},
	  {"handle":[{"handler":"reverse_proxy","upstreams":[{"dial":"10.0.0.5:80"}]}]},
	  {"match":[{"host":["files.home.arpa"]}],"handle":[{"handler":"file_server"}]}
	]}}}}}`
	got, err := parseCaddyConfig([]byte(cfg))
	if err != nil {
		t.Fatal(err)
	}
	want := []siteRoute{
		{Domain: "grafana.home.arpa", Path: "/api/", Upstream: "api:8080"},
		{Domain: "grafana.home.arpa", Upstream: "grafana:3000"},
		{Domain: "*:443", Upstream: "10.0.0.5:80"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

// npmDump is the shape of nginx -T in Nginx Proxy Manager: the proxy target
// is set in the host file and used in an included file.
const npmDump = `nginx: the configuration file /etc/nginx/nginx.conf syntax is ok
# configuration file /etc/nginx/nginx.conf:
http {
  include /etc/nginx/conf.d/*.conf;
  include /data/nginx/proxy_host/*.conf;
  server { listen 80 default_server; server_name localhost; location / { proxy_pass http://127.0.0.1:81; } }
}

# configuration file /data/nginx/proxy_host/1.conf:
server {
  set $forward_scheme http;
  set $server         "jellyfin";
  set $port           8096;
  server_name photos.home.arpa media.home.arpa;
  location / {
    include conf.d/include/proxy.conf;
  }
  location /admin/ {
    set $server "admin-ui";
    proxy_pass http://$server:9000;
  }
  location ~* \.(jpg|png)$ {
    proxy_pass http://static;
  }
}

# configuration file /etc/nginx/conf.d/include/proxy.conf:
add_header X-Served-By $host;
proxy_pass $forward_scheme://$server:$port$request_uri;

# configuration file /etc/nginx/conf.d/upstreams.conf:
upstream static { server cdn:8080; }
`

func TestParseNginxDumpNPM(t *testing.T) {
	got := parseNginxDump(npmDump, "")
	want := []siteRoute{
		{Domain: "photos.home.arpa", Upstream: "jellyfin:8096"},
		{Domain: "media.home.arpa", Upstream: "jellyfin:8096"},
		{Domain: "photos.home.arpa", Path: "/admin", Upstream: "admin-ui:9000"},
		{Domain: "media.home.arpa", Path: "/admin", Upstream: "admin-ui:9000"},
		{Domain: "photos.home.arpa", Upstream: "cdn:8080"},
		{Domain: "media.home.arpa", Upstream: "cdn:8080"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestParseNginxDumpUpstreamBlock(t *testing.T) {
	dump := `# configuration file /etc/nginx/nginx.conf:
upstream app { server shop-web:8000 weight=2; }
server { server_name shop.example.com; location /api { proxy_pass http://app/; } }
`
	got := parseNginxDump(dump, "")
	want := []siteRoute{{Domain: "shop.example.com", Path: "/api", Upstream: "shop-web:8000"}}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestParseNginxDumpSWAG(t *testing.T) {
	dump := `# configuration file /config/nginx/nginx.conf:
http { include /config/nginx/proxy-confs/*.subdomain.conf; }
# configuration file /config/nginx/proxy-confs/sonarr.subdomain.conf:
server {
    listen 443 ssl;
    server_name sonarr.*;
    location / {
        set $upstream_app sonarr;
        set $upstream_port 8989;
        set $upstream_proto http;
        proxy_pass $upstream_proto://$upstream_app:$upstream_port;
    }
}
`
	got := parseNginxDump(dump, "example.org")
	want := []siteRoute{{Domain: "sonarr.example.org", Upstream: "sonarr:8989"}}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestNginxTokensKeepQuotedSemicolon(t *testing.T) {
	got := nginxTokens(`add_header X "a;b"; # note`)
	want := []string{"add_header", "X", "a;b", "\x00;"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}

func TestParseTraefikAPI(t *testing.T) {
	routers := `[
	  {"rule":"Host(` + "`files.lan`" + `)","service":"files","provider":"file"},
	  {"rule":"Host(` + "`app.lan`" + `)","service":"app@docker","provider":"docker"},
	  {"rule":"PathPrefix(` + "`/api`" + `)","service":"api@internal","provider":"internal"}
	]`
	services := `[{"name":"files@file","loadBalancer":{"servers":[{"url":"http://192.168.1.20:8080"}]}}]`
	got, err := parseTraefikAPI([]byte(routers), []byte(services))
	if err != nil {
		t.Fatal(err)
	}
	want := []siteRoute{{Domain: "files.lan", Upstream: "192.168.1.20:8080"}}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
}
