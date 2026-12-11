package docker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/moby/moby/client"

	"github.com/spar/dpad/internal/sortslice"
)

// Context is a saved daemon choice with a display-safe endpoint.
type Context struct {
	Name, Endpoint string
}

func dockerConfigDir() (string, error) {
	if dir := os.Getenv("DOCKER_CONFIG"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".docker"), nil
}

// Contexts lists locally saved contexts without contacting any daemon.
func Contexts() ([]Context, error) {
	dir, err := dockerConfigDir()
	if err != nil {
		return nil, err
	}
	choices := []Context{{Name: "default", Endpoint: connectionLabel("", defaultHost())}}
	entries, err := os.ReadDir(filepath.Join(dir, "contexts", "meta"))
	if errors.Is(err, os.ErrNotExist) {
		return choices, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list docker contexts: %w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		var meta struct {
			contextMetadata
			Name string
		}
		if err := readContextMetadata(dir, entry.Name(), &meta); err != nil {
			return nil, fmt.Errorf("read docker context %q: %w", entry.Name(), err)
		}
		if meta.Name == "" || meta.Name == "default" || meta.Endpoints["docker"].Host == "" {
			continue
		}
		choices = append(choices, Context{Name: meta.Name, Endpoint: connectionLabel("", meta.Endpoints["docker"].Host)})
	}
	sortslice.Func(choices, func(a, b Context) int { return strings.Compare(a.Name, b.Name) })
	return choices, nil
}

// Engine is the daemon behind a context, as its /version reports it.
type Engine struct {
	Name    string // "Docker" or "Podman"
	Version string
}

// ProbeContext asks a saved context's daemon which engine it runs, within
// ctx's deadline. It never prompts: an ssh:// context connects in batch
// mode, so only the agent or keys without a passphrase are tried.
func ProbeContext(ctx context.Context, name string) (Engine, error) {
	c, err := newForContext(ctx, name, true)
	if err != nil {
		return Engine{}, err
	}
	defer func() { _ = c.Close() }()
	return c.Engine(ctx)
}

// Engine reads /version.
func (c *Client) Engine(ctx context.Context) (Engine, error) {
	v, err := c.api.ServerVersion(ctx, client.ServerVersionOptions{})
	if err != nil {
		return Engine{}, err
	}
	for _, comp := range v.Components {
		if comp.Name == "Podman Engine" {
			return Engine{Name: "Podman", Version: comp.Version}, nil
		}
	}
	return Engine{Name: "Docker", Version: v.Version}, nil
}

// contextEndpoint resolves DOCKER_CONTEXT or currentContext in config.json.
// Only the default context may fall back to the SDK's default endpoint.
func contextEndpoint() (string, string, error) {
	cfgDir, err := dockerConfigDir()
	if err != nil {
		return "", "", err
	}

	name := os.Getenv("DOCKER_CONTEXT")
	if name == "" {
		var cfg struct {
			CurrentContext string `json:"currentContext"`
		}
		b, err := os.ReadFile(filepath.Join(cfgDir, "config.json"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", "", fmt.Errorf("read docker config: %w", err)
		}
		if err == nil {
			if err := json.Unmarshal(b, &cfg); err != nil {
				return "", "", fmt.Errorf("read docker config: %w", err)
			}
		}
		name = cfg.CurrentContext
	}
	return readContextEndpoint(cfgDir, name)
}

func readContextEndpoint(cfgDir, name string) (string, string, error) {
	if name == "" || name == "default" {
		return "default", "", nil
	}

	sum := sha256.Sum256([]byte(name))
	var meta contextMetadata
	if err := readContextMetadata(cfgDir, hex.EncodeToString(sum[:]), &meta); err != nil {
		return "", "", fmt.Errorf("read docker context %q: %w", name, err)
	}
	host := meta.Endpoints["docker"].Host
	if host == "" {
		return "", "", fmt.Errorf("docker context %q has no docker endpoint", name)
	}
	return name, host, nil
}

type contextMetadata struct {
	Endpoints map[string]struct{ Host string }
}

func readContextMetadata(cfgDir, directory string, target any) error {
	b, err := os.ReadFile(filepath.Join(cfgDir, "contexts", "meta", directory, "meta.json"))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, target)
}
