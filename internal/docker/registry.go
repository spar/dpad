package docker

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/distribution/reference"
	"github.com/moby/moby/api/pkg/authconfig"
	"github.com/moby/moby/api/types/registry"
	"github.com/moby/moby/client"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// UpdateState says whether the registry has a newer image for a tag.
type UpdateState int

const (
	UpdateUnknown   UpdateState = iota // the check failed
	UpToDate                           // the local image is the tag's current digest
	UpdateAvailable                    // the tag points to a different digest
	UpdatePinned                       // the reference names a digest
	UpdateLocal                        // built locally, or not in the registry with this login
)

// ImageUpdate is the result of checking one image reference.
type ImageUpdate struct {
	State UpdateState
	Err   error
}

// manifestAccept asks for an index when there is one, so a multi-arch tag
// yields the index digest the daemon records in RepoDigests.
var manifestAccept = strings.Join([]string{
	ocispec.MediaTypeImageIndex,
	"application/vnd.docker.distribution.manifest.list.v2+json",
	ocispec.MediaTypeImageManifest,
	"application/vnd.docker.distribution.manifest.v2+json",
}, ", ")

var registryHTTP = &http.Client{Timeout: 20 * time.Second}

// registryBase maps a reference's domain to the URL its API is served at;
// tests point it at a local server.
var registryBase = func(domain string) string {
	if domain == "docker.io" {
		return "https://registry-1.docker.io"
	}
	return "https://" + domain
}

// CheckImageUpdate compares the image a container runs (imageID) with the
// digest ref's tag has in the registry, without pulling. It asks the registry
// with a HEAD request from this machine, which Docker Hub doesn't count as a
// pull, and falls back to the daemon's distribution endpoint, which reaches
// registries only the daemon can.
func (c *Client) CheckImageUpdate(ctx context.Context, ref, imageID string) ImageUpdate {
	named, err := reference.ParseNormalizedNamed(ref)
	if err != nil {
		return ImageUpdate{State: UpdateLocal}
	}
	if _, ok := named.(reference.Canonical); ok {
		return ImageUpdate{State: UpdatePinned}
	}
	tagged, ok := reference.TagNameOnly(named).(reference.NamedTagged)
	if !ok {
		return ImageUpdate{State: UpdateLocal}
	}
	inspect, err := c.api.ImageInspect(ctx, imageID)
	if err != nil {
		return ImageUpdate{Err: err}
	}
	// Digests are content addresses, so a digest recorded under any name
	// (a mirror's, say) identifies the same image. With the containerd image
	// store the image ID is the digest too.
	local := []string{inspect.ID}
	for _, d := range inspect.RepoDigests {
		if _, digest, ok := strings.Cut(d, "@"); ok {
			local = append(local, digest)
		}
	}
	if len(local) == 1 {
		return ImageUpdate{State: UpdateLocal}
	}
	auth := registryAuth(reference.Domain(named))
	remote, err := headDigest(ctx, tagged, auth)
	if err != nil {
		if status, ok := errors.AsType[statusError](err); !ok || status == http.StatusNotFound {
			if d, derr := c.distributionDigest(ctx, tagged, auth); derr == nil {
				remote, err = d, nil
			}
		}
	}
	var status statusError
	if errors.As(err, &status) && (status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusNotFound) {
		// Not in the registry, or not visible with this login.
		return ImageUpdate{State: UpdateLocal, Err: err}
	}
	if err != nil {
		return ImageUpdate{Err: err}
	}
	if slices.Contains(local, remote) {
		return ImageUpdate{State: UpToDate}
	}
	return ImageUpdate{State: UpdateAvailable}
}

func (c *Client) distributionDigest(ctx context.Context, ref reference.NamedTagged, auth registry.AuthConfig) (string, error) {
	var opts client.DistributionInspectOptions
	if auth != (registry.AuthConfig{}) {
		encoded, err := authconfig.Encode(auth)
		if err != nil {
			return "", err
		}
		opts.EncodedRegistryAuth = encoded
	}
	res, err := c.api.DistributionInspect(ctx, ref.String(), opts)
	if err != nil {
		return "", err
	}
	return res.Descriptor.Digest.String(), nil
}

type statusError int

func (e statusError) Error() string {
	return fmt.Sprintf("registry: %d %s", int(e), http.StatusText(int(e)))
}

// headDigest asks the registry for the digest a tag points to. Registries
// answer the first request with 401 and a challenge saying where to get a
// token; anonymous tokens work for public images.
func headDigest(ctx context.Context, ref reference.NamedTagged, auth registry.AuthConfig) (string, error) {
	u := registryBase(reference.Domain(ref)) + "/v2/" + reference.Path(ref) + "/manifests/" + ref.Tag()
	head := func(authorization string) (int, http.Header, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, u, nil)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Accept", manifestAccept)
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		res, err := registryHTTP.Do(req)
		if err != nil {
			return 0, nil, err
		}
		res.Body.Close()
		return res.StatusCode, res.Header, nil
	}
	status, header, err := head("")
	if err != nil {
		return "", err
	}
	if status == http.StatusUnauthorized {
		authorization, err := authorize(ctx, header.Get("WWW-Authenticate"), reference.Path(ref), auth)
		if err != nil {
			return "", err
		}
		if status, header, err = head(authorization); err != nil {
			return "", err
		}
	}
	if status != http.StatusOK {
		return "", statusError(status)
	}
	digest := header.Get("Docker-Content-Digest")
	if digest == "" {
		return "", errors.New("registry: no digest in response")
	}
	return digest, nil
}

// authorize answers a registry's WWW-Authenticate challenge with an
// Authorization header value.
func authorize(ctx context.Context, challenge, repo string, auth registry.AuthConfig) (string, error) {
	scheme, params, _ := strings.Cut(challenge, " ")
	switch strings.ToLower(scheme) {
	case "basic":
		if auth.Username == "" {
			return "", statusError(http.StatusUnauthorized)
		}
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(auth.Username+":"+auth.Password)), nil
	case "bearer":
	default:
		return "", fmt.Errorf("registry: unsupported auth challenge %q", scheme)
	}
	p := challengeParams(params)
	if p["realm"] == "" {
		return "", errors.New("registry: auth challenge has no realm")
	}
	q := url.Values{}
	if p["service"] != "" {
		q.Set("service", p["service"])
	}
	q.Set("scope", "repository:"+repo+":pull")
	realm, err := url.Parse(p["realm"])
	if err != nil {
		return "", err
	}
	realm.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, realm.String(), nil)
	if err != nil {
		return "", err
	}
	if auth.Username != "" {
		req.SetBasicAuth(auth.Username, auth.Password)
	}
	res, err := registryHTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", statusError(res.StatusCode)
	}
	var body struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		return "", err
	}
	return "Bearer " + cmp.Or(body.Token, body.AccessToken), nil
}

// challengeParams parses `realm="…",service="…"`.
func challengeParams(s string) map[string]string {
	params := map[string]string{}
	for s != "" {
		key, rest, ok := strings.Cut(strings.TrimLeft(s, " ,"), "=")
		if !ok {
			break
		}
		var value string
		if strings.HasPrefix(rest, `"`) {
			end := strings.IndexByte(rest[1:], '"')
			if end < 0 {
				break
			}
			value, s = rest[1:end+1], rest[end+2:]
		} else {
			value, s, _ = strings.Cut(rest, ",")
		}
		params[strings.ToLower(strings.TrimSpace(key))] = value
	}
	return params
}

// logins caches registryAuth for a few minutes, so a check of many images
// runs a credential helper (which may ask the OS keychain) once per registry.
var logins = struct {
	sync.Mutex
	m map[string]savedLogin
}{m: map[string]savedLogin{}}

type savedLogin struct {
	auth registry.AuthConfig
	at   time.Time
}

const loginTTL = 5 * time.Minute

// registryAuth reads the login `docker login` saved for a registry domain,
// from config.json or the credential helper it names. Without one, lookups
// are anonymous.
func registryAuth(domain string) registry.AuthConfig {
	logins.Lock()
	defer logins.Unlock()
	if l, ok := logins.m[domain]; ok && time.Since(l.at) < loginTTL {
		return l.auth
	}
	auth := readLogin(domain)
	logins.m[domain] = savedLogin{auth, time.Now()}
	return auth
}

func readLogin(domain string) registry.AuthConfig {
	dir, err := dockerConfigDir()
	if err != nil {
		return registry.AuthConfig{}
	}
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		return registry.AuthConfig{}
	}
	var cfg struct {
		Auths       map[string]struct{ Auth string } `json:"auths"`
		CredsStore  string                           `json:"credsStore"`
		CredHelpers map[string]string                `json:"credHelpers"`
	}
	if json.Unmarshal(data, &cfg) != nil {
		return registry.AuthConfig{}
	}
	server := domain
	if domain == "docker.io" {
		server = "https://index.docker.io/v1/"
	}
	helper := cfg.CredsStore
	if h, ok := cfg.CredHelpers[domain]; ok {
		helper = h
	}
	if helper != "" {
		return helperAuth(helper, server)
	}
	for key, entry := range cfg.Auths {
		if key != server && strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(key, "https://"), "http://"), "/") != domain {
			continue
		}
		decoded, err := base64.StdEncoding.DecodeString(entry.Auth)
		if err != nil {
			continue
		}
		user, pass, ok := strings.Cut(string(decoded), ":")
		if ok {
			return registry.AuthConfig{Username: user, Password: pass, ServerAddress: server}
		}
	}
	return registry.AuthConfig{}
}

// helperAuth runs docker-credential-<helper> the way the docker CLI does.
func helperAuth(helper, server string) registry.AuthConfig {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker-credential-"+helper, "get")
	cmd.Stdin = strings.NewReader(server)
	out, err := cmd.Output()
	if err != nil {
		return registry.AuthConfig{}
	}
	var cred struct{ Username, Secret string }
	if json.Unmarshal(bytes.TrimSpace(out), &cred) != nil || cred.Username == "<token>" {
		// An identity token needs an OAuth exchange; look up anonymously.
		return registry.AuthConfig{}
	}
	return registry.AuthConfig{Username: cred.Username, Password: cred.Secret, ServerAddress: server}
}
