package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// libpodPath prefixes Podman's own API. Podman answers it only under a
// version, and accepts any; 4.0.0 is the first release of this API.
const libpodPath = "/v4.0.0/libpod"

// Pod is a Podman pod. The Docker-compatible API has no pods, so they come
// from Podman's own API on the same socket.
type Pod struct {
	ID, Name string
	// Status is Podman's: Created, Running, Degraded, Paused, Exited, Stopped
	// or Dead.
	Status     string
	InfraID    string
	Created    time.Time
	Containers []PodContainer
}

// PodContainer is one of a pod's containers.
type PodContainer struct {
	ID, Name, Status string
}

// Member reports whether a container belongs to the pod.
func (p Pod) Member(id string) bool {
	for _, c := range p.Containers {
		if c.ID == id {
			return true
		}
	}
	return false
}

// Pods lists Podman's pods. With Docker, which has no pods API, it returns
// nil and no error, and asks only once per client.
func (c *Client) Pods(ctx context.Context) ([]Pod, error) {
	if c.noPods.Load() {
		return nil, nil
	}
	var raw []struct {
		ID, Name, Status, InfraID string
		Created                   time.Time
		Containers                []struct{ ID, Names, Status string }
	}
	status, err := c.libpod(ctx, http.MethodGet, "/pods/json", &raw)
	if status == http.StatusNotFound || status == http.StatusBadRequest {
		c.noPods.Store(true)
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	pods := make([]Pod, 0, len(raw))
	for _, r := range raw {
		p := Pod{ID: r.ID, Name: r.Name, Status: r.Status, InfraID: r.InfraID, Created: r.Created}
		for _, m := range r.Containers {
			p.Containers = append(p.Containers, PodContainer{m.ID, m.Names, m.Status})
		}
		pods = append(pods, p)
	}
	return pods, nil
}

// PodAction starts, stops, restarts or unpauses a pod with Podman's pod API,
// so the infra container and the shared namespaces go with it.
func (c *Client) PodAction(ctx context.Context, id, verb string) error {
	switch verb {
	case "start", "stop", "restart", "unpause":
	default:
		return fmt.Errorf("unknown pod action %q", verb)
	}
	var report struct{ Errs []string }
	status, err := c.libpod(ctx, http.MethodPost, "/pods/"+url.PathEscape(id)+"/"+verb, &report)
	if status == http.StatusNotModified {
		return nil
	}
	if err == nil && len(report.Errs) > 0 {
		err = errors.New(strings.Join(report.Errs, "; "))
	}
	return err
}

// libpod sends a request to Podman's API and decodes a 2xx reply into out.
// It returns the HTTP status, or 0 when no reply came.
func (c *Client) libpod(ctx context.Context, method, path string, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://podman"+libpodPath+path, nil)
	if err != nil {
		return 0, err
	}
	res, err := c.libpodHTTP().Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return res.StatusCode, err
	}
	if res.StatusCode == http.StatusNotModified {
		return res.StatusCode, nil
	}
	if res.StatusCode/100 != 2 {
		var e struct {
			Message string `json:"message"`
			Errs    []string
		}
		if json.Unmarshal(body, &e) == nil && e.Message == "" && len(e.Errs) > 0 {
			e.Message = strings.Join(e.Errs, "; ")
		}
		if e.Message == "" {
			e.Message = strings.TrimSpace(string(body))
		}
		return res.StatusCode, fmt.Errorf("podman: %s (HTTP %d)", e.Message, res.StatusCode)
	}
	return res.StatusCode, json.Unmarshal(body, out)
}

// libpodHTTP reaches the daemon the way the Engine API client does: its
// socket, TCP with TLS, a named pipe or the ssh:// tunnel.
func (c *Client) libpodHTTP() *http.Client {
	c.podsOnce.Do(func() {
		dial := c.api.Dialer()
		c.podsHTTP = &http.Client{Transport: &http.Transport{
			DialContext:     func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
			MaxIdleConns:    2,
			IdleConnTimeout: 30 * time.Second,
		}}
	})
	return c.podsHTTP
}
