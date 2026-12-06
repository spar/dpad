package docker

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

// TestRealSSHPortForward forwards through a real ssh client and server, so it
// checks what the fake can't: the client's -L syntax and readiness on this OS.
// The server must reach this machine's 127.0.0.1, so point it at localhost.
func TestRealSSHPortForward(t *testing.T) {
	host := os.Getenv("DP_REAL_SSH")
	if host == "" {
		t.Skip("set DP_REAL_SSH=ssh://user@localhost to forward through a real ssh")
	}
	target, err := ParseSSHHost(host)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_ = http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "through ssh") }))
	}()
	defer l.Close()
	port := uint16(l.Addr().(*net.TCPAddr).Port)

	c := &Client{daemon: host, tunnel: &sshTunnel{target: target}}
	t.Cleanup(func() {
		for _, f := range c.forwards {
			_ = f.Close()
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	wp := WebPort{HostIP: netip.MustParseAddr("127.0.0.1"), Public: port, Private: 80}
	u, err := c.PortURL(ctx, wp, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(u, "http://127.0.0.1:") || u == "http://"+l.Addr().String() {
		t.Fatalf("URL %q should be a new local port", u)
	}
	get := func() (string, error) {
		resp, err := http.Get(u)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return string(b), err
	}
	if body, err := get(); err != nil || body != "through ssh" {
		t.Fatalf("GET %s: %q, %v", u, body, err)
	}

	// A killed ssh comes back on the same local port.
	f := c.forwards[forwardRemote(wp)]
	_ = f.proc.cmd.Process.Kill()
	<-f.proc.done
	again, err := c.PortURL(ctx, wp, false)
	if err != nil || again != u {
		t.Fatalf("after ssh exited: %q, %v; want %q", again, err, u)
	}
	if body, err := get(); err != nil || body != "through ssh" {
		t.Fatalf("GET after restart: %q, %v", body, err)
	}

	if !c.CloseTunnel(wp) {
		t.Fatal("CloseTunnel found no tunnel")
	}
	if _, err := get(); err == nil {
		t.Fatal("the closed tunnel still answers")
	}
}
