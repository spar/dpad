package docker

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"

	"github.com/spar/dpad/internal/sortslice"
)

// WebPort is a published TCP port a browser can be pointed at.
type WebPort struct {
	HostIP          netip.Addr // the address the daemon's host binds; unset or unspecified means all
	Public, Private uint16
}

// Loopback reports whether only the daemon's own host can reach the port.
func (p WebPort) Loopback() bool { return p.HostIP.IsValid() && p.HostIP.IsLoopback() }

// specific is a bound address other than all interfaces or loopback.
func (p WebPort) specific() bool {
	return p.HostIP.IsValid() && !p.HostIP.IsUnspecified() && !p.HostIP.IsLoopback()
}

// reach orders the bindings of one port: all interfaces, then a named
// address, then loopback.
func (p WebPort) reach() int {
	switch {
	case p.Loopback():
		return 0
	case p.specific():
		return 1
	}
	return 2
}

// WebPorts lists a container's published TCP ports once each, in port order.
// A port bound on IPv4 and IPv6 keeps the binding most hosts can reach.
func WebPorts(ports []container.PortSummary) []WebPort {
	var out []WebPort
	for _, p := range ports {
		if p.PublicPort == 0 || p.Type != "tcp" {
			continue
		}
		wp := WebPort{HostIP: p.IP, Public: p.PublicPort, Private: p.PrivatePort}
		i := slices.IndexFunc(out, func(o WebPort) bool { return o.Public == wp.Public })
		switch {
		case i < 0:
			out = append(out, wp)
		case wp.reach() > out[i].reach():
			out[i] = wp
		}
	}
	sortslice.Func(out, func(a, b WebPort) int { return int(a.Public) - int(b.Public) })
	return out
}

// InspectPorts turns an inspected container's port map into WebPorts.
func InspectPorts(ports network.PortMap) []WebPort {
	var summary []container.PortSummary
	for p, bindings := range ports {
		for _, b := range bindings {
			public, err := strconv.ParseUint(b.HostPort, 10, 16)
			if err != nil {
				continue
			}
			summary = append(summary, container.PortSummary{IP: b.HostIP, PrivatePort: p.Num(), PublicPort: uint16(public), Type: string(p.Proto())})
		}
	}
	return WebPorts(summary)
}

// RemoteHost is the host name of an ssh:// daemon, or "" for any other.
func (c *Client) RemoteHost() string {
	if c.tunnel == nil {
		return ""
	}
	return c.tunnel.target.Host
}

// PortURL is the URL a browser on this machine opens for p. On an ssh://
// daemon it is the SSH host's address, unless tunnel is set or the port is
// bound to the host's loopback, which nothing else reaches: then ssh forwards
// a local port to it, and the forward lasts until the client closes.
func (c *Client) PortURL(ctx context.Context, p WebPort, tunnel bool) (string, error) {
	host := c.webHost(p)
	if c.tunnel != nil && (tunnel || p.Loopback()) {
		local, err := c.forward(ctx, p)
		if err != nil {
			return "", err
		}
		return webURL(p, local), nil
	}
	return webURL(p, net.JoinHostPort(host, strconv.Itoa(int(p.Public)))), nil
}

func (c *Client) webHost(p WebPort) string {
	if p.specific() {
		return p.HostIP.String()
	}
	if c.tunnel != nil {
		return c.tunnel.target.Host
	}
	if u, err := url.Parse(c.daemon); err == nil && u.Scheme == "tcp" && u.Hostname() != "" {
		return u.Hostname()
	}
	return "localhost"
}

// forwardRemote is the address on the SSH host a tunnel for p reaches.
func forwardRemote(p WebPort) string {
	bind := "127.0.0.1"
	if p.specific() || p.Loopback() {
		bind = p.HostIP.String()
	}
	return net.JoinHostPort(bind, strconv.Itoa(int(p.Public)))
}

// Tunnel reports the local address of p's open ssh forward, if it has one.
func (c *Client) Tunnel(p WebPort) (string, bool) {
	c.forwardMu.Lock()
	defer c.forwardMu.Unlock()
	f := c.forwards[forwardRemote(p)]
	if f == nil {
		return "", false
	}
	return f.local, true
}

// CloseTunnel stops p's ssh forward; it reports whether there was one.
func (c *Client) CloseTunnel(p WebPort) bool {
	c.forwardMu.Lock()
	remote := forwardRemote(p)
	f := c.forwards[remote]
	delete(c.forwards, remote)
	c.forwardMu.Unlock()
	if f == nil {
		return false
	}
	_ = f.Close()
	return true
}

func (c *Client) forward(ctx context.Context, p WebPort) (string, error) {
	remote := forwardRemote(p)
	c.forwardMu.Lock()
	defer c.forwardMu.Unlock()
	if f := c.forwards[remote]; f != nil {
		// A dead ssh restarts on the same local port, so open tabs keep working.
		if err := f.ensure(ctx); err != nil {
			return "", err
		}
		return f.local, nil
	}
	local, err := freeLoopbackPort()
	if err != nil {
		return "", err
	}
	f := &sshTunnel{target: c.tunnel.target, network: "tcp", local: local, remote: remote}
	// Batch: the TUI owns the terminal, so ssh can't prompt.
	if f.proc, err = f.start(ctx, true); err != nil {
		return "", err
	}
	if c.forwards == nil {
		c.forwards = map[string]*sshTunnel{}
	}
	c.forwards[remote] = f
	return local, nil
}

// webURL picks https for the usual TLS ports and http for the rest.
func webURL(p WebPort, hostPort string) string {
	scheme := "http"
	switch p.Private {
	case 443, 8443:
		scheme = "https"
	}
	return scheme + "://" + hostPort
}
