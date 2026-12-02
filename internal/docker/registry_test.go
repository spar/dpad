package docker

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/moby/moby/api/pkg/authconfig"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/registry"
	"github.com/moby/moby/client"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

const (
	currentDigest = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	oldDigest     = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
)

// fakeRegistry serves manifest HEADs behind a token server, like Docker Hub.
type fakeRegistry struct {
	mu       sync.Mutex
	methods  []string
	digests  map[string]string // "repo:tag" → digest
	user     string            // when set, the token server wants this login
	basic    string            // the Authorization header the token request carried
	noBearer bool              // answer without a challenge
}

func (r *fakeRegistry) serve(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if req.URL.Path == "/token" {
			r.basic = req.Header.Get("Authorization")
			if r.user != "" {
				if u, _, ok := req.BasicAuth(); !ok || u != r.user {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
			}
			_, _ = w.Write([]byte(`{"token":"tok-` + req.URL.Query().Get("scope") + `"}`))
			return
		}
		r.methods = append(r.methods, req.Method)
		repo, tag, _ := strings.Cut(strings.TrimPrefix(req.URL.Path, "/v2/"), "/manifests/")
		if !r.noBearer && req.Header.Get("Authorization") != "Bearer tok-repository:"+repo+":pull" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="http://`+req.Host+`/token",service="fake"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if !strings.Contains(req.Header.Get("Accept"), ocispec.MediaTypeImageIndex) {
			t.Errorf("Accept = %q, want the OCI index type", req.Header.Get("Accept"))
		}
		d, ok := r.digests[repo+":"+tag]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Docker-Content-Digest", d)
	}))
	t.Cleanup(srv.Close)
	base := registryBase
	registryBase = func(domain string) string {
		if domain == "docker.io" {
			return srv.URL
		}
		return "http://127.0.0.1:1" // unreachable
	}
	t.Cleanup(func() { registryBase = base })
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	forgetLogins(t)
}

func forgetLogins(t *testing.T) {
	logins.Lock()
	clear(logins.m)
	logins.Unlock()
}

type distributionEngine struct {
	imageEngine
	digest string
	err    error
	ref    string
	auth   string
}

func (f *distributionEngine) DistributionInspect(_ context.Context, ref string, opts client.DistributionInspectOptions) (client.DistributionInspectResult, error) {
	f.ref, f.auth = ref, opts.EncodedRegistryAuth
	var res client.DistributionInspectResult
	res.Descriptor.Digest = digest.Digest(f.digest)
	return res, f.err
}

func newRegistryClient(repoDigests ...string) (*Client, *distributionEngine) {
	f := &distributionEngine{imageEngine: imageEngine{info: image.InspectResponse{ID: "sha256:local", RepoDigests: repoDigests}}}
	f.err = errors.New("no daemon lookup expected")
	return &Client{api: f}, f
}

func TestCheckImageUpdate(t *testing.T) {
	reg := &fakeRegistry{digests: map[string]string{"library/nginx:1.27": currentDigest, "acme/app:latest": currentDigest}}
	reg.serve(t)
	for _, tc := range []struct {
		name, ref string
		local     []string
		want      UpdateState
	}{
		{"current", "nginx:1.27", []string{"nginx@" + currentDigest}, UpToDate},
		{"newer in registry", "nginx:1.27", []string{"nginx@" + oldDigest}, UpdateAvailable},
		{"digest recorded under a mirror's name", "docker.io/library/nginx:1.27", []string{"mirror.gcr.io/library/nginx@" + currentDigest}, UpToDate},
		{"implicit latest", "acme/app", []string{"acme/app@" + oldDigest}, UpdateAvailable},
		{"pinned by digest", "nginx@" + oldDigest, []string{"nginx@" + oldDigest}, UpdatePinned},
		{"built locally", "myapp:dev", nil, UpdateLocal},
		{"not in the registry", "acme/missing:1", []string{"acme/missing@" + oldDigest}, UpdateLocal},
		{"image ID instead of a name", "sha256:" + strings.Repeat("a", 64), nil, UpdateLocal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newRegistryClient(tc.local...)
			got := c.CheckImageUpdate(context.Background(), tc.ref, "sha256:local")
			if got.State != tc.want {
				t.Fatalf("state = %v (err %v), want %v", got.State, got.Err, tc.want)
			}
		})
	}
	for _, m := range reg.methods {
		if m != http.MethodHead {
			t.Fatalf("registry saw %s; only HEAD keeps Docker Hub from counting a pull", m)
		}
	}
}

func TestCheckImageUpdateImageIDIsDigest(t *testing.T) {
	reg := &fakeRegistry{digests: map[string]string{"library/redis:7": currentDigest}}
	reg.serve(t)
	c, f := newRegistryClient("redis@" + oldDigest)
	f.info.ID = currentDigest // the containerd image store
	if got := c.CheckImageUpdate(context.Background(), "redis:7", currentDigest); got.State != UpToDate {
		t.Fatalf("state = %v (err %v), want up to date", got.State, got.Err)
	}
}

func TestCheckImageUpdateSendsSavedLogin(t *testing.T) {
	reg := &fakeRegistry{digests: map[string]string{"acme/private:1": currentDigest}, user: "sam"}
	reg.serve(t)
	auth := base64.StdEncoding.EncodeToString([]byte("sam:s3cret"))
	writeDockerConfig(t, `{"auths":{"https://index.docker.io/v1/":{"auth":"`+auth+`"}}}`)
	c, _ := newRegistryClient("acme/private@" + currentDigest)
	if got := c.CheckImageUpdate(context.Background(), "acme/private:1", "sha256:local"); got.State != UpToDate {
		t.Fatalf("state = %v (err %v), want up to date", got.State, got.Err)
	}
	if want := "Basic " + auth; reg.basic != want {
		t.Fatalf("token request Authorization = %q, want %q", reg.basic, want)
	}
}

func TestCheckImageUpdateFallsBackToDaemon(t *testing.T) {
	reg := &fakeRegistry{}
	reg.serve(t)
	auth := base64.StdEncoding.EncodeToString([]byte("sam:s3cret"))
	writeDockerConfig(t, `{"auths":{"registry.internal:5000":{"auth":"`+auth+`"}}}`)
	c, f := newRegistryClient("registry.internal:5000/app@" + oldDigest)
	f.digest, f.err = currentDigest, nil
	got := c.CheckImageUpdate(context.Background(), "registry.internal:5000/app:2", "sha256:local")
	if got.State != UpdateAvailable {
		t.Fatalf("state = %v (err %v), want update available", got.State, got.Err)
	}
	if f.ref != "registry.internal:5000/app:2" {
		t.Fatalf("daemon asked for %q", f.ref)
	}
	sent, err := authconfig.Decode(f.auth)
	if err != nil || sent.Username != "sam" || sent.Password != "s3cret" {
		t.Fatalf("daemon got auth %+v (%v), want the saved login", sent, err)
	}
}

func TestCheckImageUpdateReportsFailures(t *testing.T) {
	reg := &fakeRegistry{}
	reg.serve(t)
	c, _ := newRegistryClient("registry.internal/app@" + oldDigest)
	got := c.CheckImageUpdate(context.Background(), "registry.internal/app:2", "sha256:local")
	if got.State != UpdateUnknown || got.Err == nil {
		t.Fatalf("got %+v, want unknown with an error", got)
	}
}

func TestRegistryAuthCredentialHelper(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in helper is a shell script")
	}
	bin := t.TempDir()
	script := "#!/bin/sh\nread server\n[ \"$server\" = ghcr.io ] && echo '{\"Username\":\"sam\",\"Secret\":\"pat\"}'\n"
	if err := os.WriteFile(filepath.Join(bin, "docker-credential-fake"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	writeDockerConfig(t, `{"credHelpers":{"ghcr.io":"fake"}}`)
	forgetLogins(t)
	if got := registryAuth("ghcr.io"); got.Username != "sam" || got.Password != "pat" {
		t.Fatalf("ghcr.io auth = %+v", got)
	}
	if got := registryAuth("quay.io"); got != (registry.AuthConfig{}) {
		t.Fatalf("quay.io auth = %+v, want anonymous", got)
	}
}

func TestChallengeParams(t *testing.T) {
	got := challengeParams(`realm="https://auth.docker.io/token",service="registry.docker.io",scope="repository:a/b:pull,push"`)
	if got["realm"] != "https://auth.docker.io/token" || got["service"] != "registry.docker.io" || got["scope"] != "repository:a/b:pull,push" {
		t.Fatalf("got %v", got)
	}
}

func writeDockerConfig(t *testing.T, data string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(os.Getenv("DOCKER_CONFIG"), "config.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}
