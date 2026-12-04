package compose

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/spar/dpad/internal/docker"
)

// ConfigHashLabel holds the hash of the service configuration Compose
// created a container from; `up` recreates the container when it changes.
const ConfigHashLabel = "com.docker.compose.config-hash"

// ConfigHashes asks Compose for the configuration hash of every service the
// project's files define now, in all profiles, keyed by service. podman-compose
// has no `config --hash`, so its projects return an error.
func ConfigHashes(ctx context.Context, env []string, p Project, lookup Lookup) (map[string]string, error) {
	if p.Issue != "" {
		return nil, errors.New(p.Issue)
	}
	if p.Podman {
		return nil, errors.New("podman-compose can't report configuration hashes")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := locate(ctx, env, &p); err != nil {
		return nil, err
	}
	var hashes map[string]string
	err := withLookup(&p, lookup, func() error {
		args := append(baseArgs(p), "--profile", "*", "config", "--hash", "*")
		cmd, err := command(ctx, env, p, args...)
		if err != nil {
			return err
		}
		var out, stderr limitedOutput
		out.limit, stderr.limit = 1<<20, 8192
		cmd.Stdout, cmd.Stderr = &out, &stderr
		if err := cmd.Run(); err != nil {
			return configError(stderr.String(), err)
		}
		_, _, p.Unset = composeMessages(stderr.String())
		hashes = parseHashes(out.String())
		return nil
	})
	return hashes, err
}

// parseHashes reads `config --hash` output: one "service hash" line each.
func parseHashes(out string) map[string]string {
	hashes := map[string]string{}
	for line := range strings.Lines(out) {
		if service, hash, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			hashes[service] = strings.TrimSpace(hash)
		}
	}
	return hashes
}

// Drifted reports whether a container was created from a configuration other
// than the one its service has now, so the next `up -d` recreates it.
// One-off `compose run` containers are never recreated, so they don't drift.
func Drifted(c container.Summary, hashes map[string]string) bool {
	created := c.Labels[ConfigHashLabel]
	now, ok := hashes[c.Labels[docker.ComposeServiceLabel]]
	return created != "" && ok && now != created && !strings.EqualFold(c.Labels[docker.ComposeOneoffLabel], "true")
}
