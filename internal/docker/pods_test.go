package docker

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// dialEngine reaches a test HTTP server the way the Engine API client's
// Dialer reaches the daemon.
type dialEngine struct {
	engine
	addr string
}

func (e dialEngine) Dialer() func(context.Context) (net.Conn, error) {
	return func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", e.addr)
	}
}

func libpodServer(t *testing.T, handler http.HandlerFunc) (*Client, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	return &Client{api: dialEngine{addr: srv.Listener.Addr().String()}}, &calls
}

func TestPodsReadsPodmansPodList(t *testing.T) {
	c, _ := libpodServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v4.0.0/libpod/pods/json" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`[{"Id":"p1","Name":"shop","Status":"Degraded","InfraId":"i1","Created":"2026-12-09T00:33:50.8Z",
			"Containers":[{"Id":"i1","Names":"p1-infra","Status":"running"},{"Id":"c1","Names":"shop-web","Status":"exited"}]}]`))
	})
	pods, err := c.Pods(t.Context())
	if err != nil || len(pods) != 1 {
		t.Fatal(pods, err)
	}
	p := pods[0]
	if p.ID != "p1" || p.Name != "shop" || p.Status != "Degraded" || p.InfraID != "i1" || p.Created.IsZero() || len(p.Containers) != 2 || p.Containers[1] != (PodContainer{"c1", "shop-web", "exited"}) {
		t.Fatalf("pod = %+v", p)
	}
	if !p.Member("c1") || p.Member("other") {
		t.Fatal("Member")
	}
}

func TestPodsAsksDockerOnlyOnce(t *testing.T) {
	c, calls := libpodServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"page not found"}`))
	})
	for range 3 {
		if pods, err := c.Pods(t.Context()); pods != nil || err != nil {
			t.Fatal(pods, err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("%d requests to a daemon without pods", calls.Load())
	}
}

func TestPodsReportsServerErrors(t *testing.T) {
	c, _ := libpodServer(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"cause":"boom","message":"listing pods: boom","response":500}`, http.StatusInternalServerError)
	})
	if _, err := c.Pods(t.Context()); err == nil || !strings.Contains(err.Error(), "listing pods: boom") {
		t.Fatal(err)
	}
	if c.noPods.Load() {
		t.Fatal("a server error must not stop pod listing")
	}
}

func TestPodAction(t *testing.T) {
	var path string
	status, body := http.StatusOK, `{"Errs":null,"Id":"p1"}`
	c, _ := libpodServer(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.Method + " " + r.URL.EscapedPath()
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
	if err := c.PodAction(t.Context(), "my pod", "restart"); err != nil || path != "POST /v4.0.0/libpod/pods/my%20pod/restart" {
		t.Fatal(err, path)
	}
	status, body = http.StatusNotModified, ""
	if err := c.PodAction(t.Context(), "p1", "stop"); err != nil {
		t.Fatal("already stopped:", err)
	}
	status, body = http.StatusConflict, `{"Errs":["starting container c1: cannot start paused container c1"],"Id":"p1"}`
	if err := c.PodAction(t.Context(), "p1", "start"); err == nil || !strings.Contains(err.Error(), "cannot start paused container") {
		t.Fatal(err)
	}
	status, body = http.StatusNotFound, `{"cause":"no such pod","message":"no pod with name or ID p2 found: no such pod","response":404}`
	if err := c.PodAction(t.Context(), "p2", "start"); err == nil || !strings.Contains(err.Error(), "no pod with name or ID p2") {
		t.Fatal(err)
	}
	if err := c.PodAction(t.Context(), "p1", "rm"); err == nil {
		t.Fatal("unknown verb sent")
	}
}
