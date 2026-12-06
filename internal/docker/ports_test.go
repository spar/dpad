package docker

import (
	"context"
	"io"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
)

func TestWebPortsKeepsTheMostReachableBinding(t *testing.T) {
	any4, any6 := netip.MustParseAddr("0.0.0.0"), netip.MustParseAddr("::")
	lo := netip.MustParseAddr("127.0.0.1")
	got := WebPorts([]container.PortSummary{
		{IP: any4, PrivatePort: 80, PublicPort: 8080, Type: "tcp"},
		{IP: any6, PrivatePort: 80, PublicPort: 8080, Type: "tcp"},
		{IP: lo, PrivatePort: 5432, PublicPort: 5432, Type: "tcp"},
		{IP: any4, PrivatePort: 53, PublicPort: 53, Type: "udp"},
		{PrivatePort: 9000, Type: "tcp"},
		{IP: lo, PrivatePort: 3000, PublicPort: 3000, Type: "tcp"},
		{IP: any4, PrivatePort: 3000, PublicPort: 3000, Type: "tcp"},
	})
	want := []WebPort{
		{HostIP: any4, Public: 3000, Private: 3000},
		{HostIP: lo, Public: 5432, Private: 5432},
		{HostIP: any4, Public: 8080, Private: 80},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("WebPorts = %+v, want %+v", got, want)
	}
}

func TestInspectPorts(t *testing.T) {
	ports := network.PortMap{
		network.MustParsePort("80/tcp"):   {{HostIP: netip.MustParseAddr("0.0.0.0"), HostPort: "8080"}},
		network.MustParsePort("443/tcp"):  {{HostIP: netip.MustParseAddr("127.0.0.1"), HostPort: "8443"}},
		network.MustParsePort("9000/tcp"): nil,
	}
	got := InspectPorts(ports)
	if len(got) != 2 || got[0].Public != 8080 || got[1].Public != 8443 || !got[1].Loopback() {
		t.Fatalf("InspectPorts = %+v", got)
	}
}

func TestPortURLWithoutSSH(t *testing.T) {
	all := WebPort{Public: 8080, Private: 80}
	lan := WebPort{HostIP: netip.MustParseAddr("192.168.1.5"), Public: 8080, Private: 80}
	tls := WebPort{Public: 9443, Private: 443}
	for _, tc := range []struct {
		daemon string
		port   WebPort
		want   string
	}{
		{"unix:///var/run/docker.sock", all, "http://localhost:8080"},
		{"npipe:////./pipe/docker_engine", all, "http://localhost:8080"},
		{"unix:///var/run/docker.sock", lan, "http://192.168.1.5:8080"},
		{"tcp://build-box:2376", all, "http://build-box:8080"},
		{"unix:///var/run/docker.sock", tls, "https://localhost:9443"},
		{"unix:///var/run/docker.sock", WebPort{HostIP: netip.MustParseAddr("::1"), Public: 80, Private: 80}, "http://localhost:80"},
	} {
		c := &Client{daemon: tc.daemon}
		got, err := c.PortURL(context.Background(), tc.port, true)
		if err != nil || got != tc.want {
			t.Errorf("%s %+v: got %q, %v; want %q", tc.daemon, tc.port, got, err, tc.want)
		}
	}
}

func TestPortURLOverSSH(t *testing.T) {
	log := useFakeSSH(t, "serve")
	c := &Client{daemon: "ssh://me@server:2222", tunnel: &sshTunnel{target: SSHTarget{User: "me", Host: "server", Port: "2222", Socket: DefaultRemoteSocket}}}
	t.Cleanup(func() {
		for _, f := range c.forwards {
			_ = f.Close()
		}
	})
	if c.RemoteHost() != "server" {
		t.Fatalf("RemoteHost = %q", c.RemoteHost())
	}
	ctx := context.Background()

	got, err := c.PortURL(ctx, WebPort{HostIP: netip.MustParseAddr("0.0.0.0"), Public: 8080, Private: 80}, false)
	if err != nil || got != "http://server:8080" {
		t.Fatalf("direct: %q, %v", got, err)
	}

	lo := WebPort{HostIP: netip.MustParseAddr("127.0.0.1"), Public: 3000, Private: 3000}
	got, err = c.PortURL(ctx, lo, false)
	if err != nil || !strings.HasPrefix(got, "http://127.0.0.1:") {
		t.Fatalf("loopback port should go through a tunnel: %q, %v", got, err)
	}
	resp, err := http.Get(got)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "OK" {
		t.Fatalf("tunnel answered %q", body)
	}
	again, err := c.PortURL(ctx, lo, false)
	if err != nil || again != got {
		t.Fatalf("second open should reuse the forward: %q, %v", again, err)
	}

	forced, err := c.PortURL(ctx, WebPort{Public: 8080, Private: 80}, true)
	if err != nil || forced == got || !strings.HasPrefix(forced, "http://127.0.0.1:") {
		t.Fatalf("t should tunnel a port bound everywhere: %q, %v", forced, err)
	}

	if local, ok := c.Tunnel(lo); !ok || "http://"+local != got {
		t.Fatalf("Tunnel = %q, %t; want the open forward %q", local, ok, got)
	}
	if _, ok := c.Tunnel(WebPort{Public: 9999}); ok {
		t.Fatal("a port that was never opened has no tunnel")
	}
	if !c.CloseTunnel(lo) || c.CloseTunnel(lo) {
		t.Fatal("CloseTunnel should close the forward once")
	}
	if _, ok := c.Tunnel(lo); ok {
		t.Fatal("a closed tunnel is still listed")
	}
	if resp, err := http.Get(got); err == nil {
		resp.Body.Close()
		t.Fatal("the closed tunnel still answers")
	}

	lines := starts(t, log)
	if len(lines) != 2 {
		t.Fatalf("ssh started %d times, want 2: %q", len(lines), lines)
	}
	for i, remote := range []string{"127.0.0.1:3000", "127.0.0.1:8080"} {
		args := strings.Fields(lines[i])
		spec := args[slices.Index(args, "-L")+1]
		if !strings.HasSuffix(spec, ":"+remote) || !slices.Contains(args, "BatchMode=yes") || args[len(args)-1] != "server" {
			t.Fatalf("ssh args = %q", args)
		}
	}
}

func TestPortURLReportsSSHError(t *testing.T) {
	useFakeSSH(t, "fail")
	c := &Client{daemon: "ssh://server", tunnel: &sshTunnel{target: SSHTarget{Host: "server", Socket: DefaultRemoteSocket}}}
	_, err := c.PortURL(context.Background(), WebPort{HostIP: netip.MustParseAddr("127.0.0.1"), Public: 3000, Private: 3000}, false)
	if err == nil || !strings.Contains(err.Error(), "Permission denied") {
		t.Fatalf("err = %v", err)
	}
}
