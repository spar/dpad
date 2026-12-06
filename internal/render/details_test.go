package render

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"

	"github.com/spar/dpad/internal/docker"
)

func detailsFixture() container.InspectResponse {
	port := network.MustParsePort("80/tcp")
	return container.InspectResponse{
		ID: "0123456789abcdef", Name: "/web", RestartCount: 3, Image: "sha256:img",
		State: &container.State{Status: "exited", ExitCode: 137, OOMKilled: true, Error: "out of memory", StartedAt: "2026-11-12T00:00:00Z", FinishedAt: "0001-01-01T00:00:00Z",
			Health: &container.Health{Status: container.Unhealthy, FailingStreak: 2, Log: []*container.HealthcheckResult{
				nil, {Start: time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC), ExitCode: 1, Output: "connection refused\nretry failed\n"},
			}},
		},
		Config: &container.Config{Image: "nginx:alpine", Entrypoint: []string{"/entrypoint.sh"}, Cmd: []string{"sh", "-c", "echo hello world"},
			WorkingDir: "/app", User: "1000",
			Env: []string{"PATH=/usr/bin", "DB_PASSWORD=do-not-display", "DATABASE_URL=postgres://shop:hunter2@db:5432/shop", "LOG_LEVEL=info"},
			Labels: map[string]string{
				"traefik.enable": "true", "maintainer": "nginx", "com.docker.compose.project": "shop", "com.docker.compose.service": "web",
				"com.docker.compose.project.config_files": "/srv/shop/compose.yaml,/srv/shop/compose.override.yaml",
			},
			Healthcheck: &container.HealthConfig{Test: []string{"CMD", "curl", "-f", "localhost"}, Interval: 5 * time.Second, Retries: 3},
		},
		HostConfig: &container.HostConfig{RestartPolicy: container.RestartPolicy{Name: "on-failure", MaximumRetryCount: 5}},
		NetworkSettings: &container.NetworkSettings{
			Ports: network.PortMap{port: {
				{HostIP: netip.MustParseAddr("0.0.0.0"), HostPort: "8080"},
				{HostIP: netip.MustParseAddr("::"), HostPort: "8080"},
				{HostIP: netip.MustParseAddr("127.0.0.1"), HostPort: "9090"},
			}},
			Networks: map[string]*network.EndpointSettings{
				"z-network": nil,
				"a-network": {IPAddress: netip.MustParseAddr("172.18.0.2"), IPPrefixLen: 16, GlobalIPv6Address: netip.MustParseAddr("fd00::2"),
					Aliases: []string{"web", "frontend"}, DNSNames: []string{"web", "frontend", "0123456789ab"}},
			},
		},
		Mounts: []container.MountPoint{
			{Type: mount.TypeBind, Source: "/host/config", Destination: "/etc/config", RW: false},
			{Type: mount.TypeVolume, Name: "data", Source: "/var/lib/docker/volumes/data", Destination: "/data", RW: true},
		},
	}
}

var detailsImage = DetailsOptions{ImageEnv: []string{"PATH=/usr/bin"}, ImageLabels: map[string]string{"maintainer": "nginx"}}

func TestContainerDetailsWide(t *testing.T) {
	c := detailsFixture()
	o := detailsImage
	o.Width = 160
	got := ansi.Strip(ContainerDetailsHeader(c, o) + ContainerDetails(c, o))
	for _, want := range []string{
		"web  ·  ● exited 137  ·  ✗ unhealthy  ·  shop / web",
		"exited · exit 137 · OOM killed", "out of memory", "nginx:alpine", `"/entrypoint.sh"`, `"sh" "-c" "echo hello world"`,
		"/app", "1000", "on-failure (max 5) · 3 restarts", "0123456789ab",
		"compose.yaml, compose.override.yaml",
		"a-network  172.18.0.2/16", "fd00::2", "DNS names  web, frontend, 0123456789ab", "Aliases    frontend",
		"*:8080 → 80/tcp", "127.0.0.1:9090 → 80/tcp",
		"4 vars · 2 hidden · s reveal", "DB_PASSWORD   ••••••••", "postgres://shop:••••@db:5432/shop", "LOG_LEVEL     info",
		"from the image (1)", "PATH          /usr/bin",
		"traefik.enable", "maintainer", "+ 3 com.docker.compose.* · L show",
		"/etc/config ← /host/config  ro", "/data ← data  rw",
		"unhealthy · failing streak 2", "curl -f localhost", "every 5s · 3 retries", "✗ exit 1  connection refused retry failed",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("details missing %q:\n%s", want, got)
		}
	}
	for _, leak := range []string{"do-not-display", "hunter2", "Overview 1"} {
		if strings.Contains(got, leak) {
			t.Errorf("details show %q", leak)
		}
	}
	if strings.Count(got, "*:8080") != 1 {
		t.Error("IPv4 and IPv6 bindings of one port are not merged")
	}
	if strings.Index(got, "a-network") > strings.Index(got, "z-network") {
		t.Error("networks are not sorted")
	}
	for line := range strings.SplitSeq(got, "\n") {
		if w := ansi.StringWidth(line); w > o.Width {
			t.Errorf("line is %d wide, wider than %d: %q", w, o.Width, line)
		}
	}

	o.Reveal, o.ComposeLabels = true, true
	got = ansi.Strip(ContainerDetails(c, o))
	for _, want := range []string{"do-not-display", "postgres://shop:hunter2@db", "s hide secrets", "com.docker.compose.service"} {
		if !strings.Contains(got, want) {
			t.Errorf("revealed details missing %q", want)
		}
	}
}

func TestContainerDetailsNarrowSections(t *testing.T) {
	c := detailsFixture()
	o := detailsImage
	o.Width = 80
	header := ansi.Strip(ContainerDetailsHeader(c, o))
	if !strings.Contains(header, " Overview   Network 2   Env 4   Labels 5   Mounts 2   Health ✗ ") {
		t.Errorf("section strip:\n%s", header)
	}
	for section, want := range map[int][]string{
		0: {"nginx:alpine", "a-network  172.18.0.2/16", "*:8080 → 80/tcp", "/data ← data", "unhealthy"},
		1: {"DNS names  web, frontend", "Aliases    frontend"},
		2: {"SET FOR THIS CONTAINER (3)  2 hidden · s reveal", "FROM THE IMAGE (1)", "DB_PASSWORD   ••••••••"},
		3: {"LABELS (1)", "traefik.enable", "FROM THE IMAGE (1)", "COMPOSE (3)", "com.docker.compose.service               web"},
		4: {"/etc/config ← /host/config  ro"},
		5: {"✗ exit 1  connection refused"},
	} {
		o.Section = section
		got := ansi.Strip(ContainerDetails(c, o))
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("section %s missing %q:\n%s", DetailSections[section], w, got)
			}
		}
		for line := range strings.SplitSeq(got, "\n") {
			if lw := ansi.StringWidth(line); lw > o.Width {
				t.Errorf("section %s line is %d wide: %q", DetailSections[section], lw, line)
			}
		}
	}
}

func TestContainerDetailsWrapsLongValues(t *testing.T) {
	long := strings.Repeat("abcdefghij", 12)
	c := container.InspectResponse{Config: &container.Config{Env: []string{"LONG=" + long}}}
	got := ansi.Strip(ContainerDetails(c, DetailsOptions{Width: 60, Section: 2}))
	if strings.Contains(got, "…") || strings.ReplaceAll(strings.Join(strings.Fields(got), ""), "SETFORTHISCONTAINER(1)LONG", "") != long {
		t.Errorf("long value not wrapped whole:\n%s", got)
	}
}

func TestContainerDetailsControlCharacters(t *testing.T) {
	c := container.InspectResponse{Config: &container.Config{Env: []string{"DEPS=a\tb", "EVIL=\x1b]0;pwned\x07x", "MULTI=one\ntwo"}}}
	got := ContainerDetails(c, DetailsOptions{Width: 80, Section: 2})
	if strings.Contains(got, "\t") || strings.Contains(got, "\x07") || strings.Contains(got, "\x1b]0") {
		t.Errorf("control characters reached the terminal: %q", got)
	}
	plain := ansi.Strip(got)
	one := strings.Index(plain, "one\n")
	lineStart := strings.LastIndex(plain[:one], "\n") + 1
	if one < 0 || !strings.HasPrefix(plain[one+4:], strings.Repeat(" ", one-lineStart)+"two") {
		t.Errorf("line break in a value not kept under the value column:\n%s", ansi.Strip(got))
	}
}

func TestMaskEnv(t *testing.T) {
	for _, tc := range []struct{ key, value, want string }{
		{"API_KEY", "abc", masked},
		{"GITHUB_TOKEN", "abc", masked},
		{"DB_PASS", "abc", masked},
		{"LOG_LEVEL", "debug", "debug"},
		{"KEYBOARD", "us", "us"},
		{"DATABASE_URL", "postgres://u:p@db/app", "postgres://u:••••@db/app"},
		{"REDIS_URL", "redis://:p@redis:6379/0", "redis://:••••@redis:6379/0"},
		{"UPSTREAM", "https://example.com/a@b", "https://example.com/a@b"},
		{"WEBHOOK", "https://user@example.com", "https://user@example.com"},
		{"PASSWORD", "", ""},
	} {
		got, _ := MaskEnv(tc.key, tc.value)
		if got = ansi.Strip(got); got != tc.want {
			t.Errorf("MaskEnv(%s, %q) = %q, want %q", tc.key, tc.value, got, tc.want)
		}
	}
}

func TestContainerDetailsIncomplete(t *testing.T) {
	// Podman sends an empty Health object for a container without a check.
	podman := container.InspectResponse{State: &container.State{Status: container.StateRunning, Running: true, Health: &container.Health{}}}
	for _, width := range []int{80, 160} {
		if got := ansi.Strip(ContainerDetails(podman, DetailsOptions{Width: width})); !strings.Contains(got, "no health check") || strings.Contains(got, "failing streak") {
			t.Errorf("empty Podman health at %d: %s", width, got)
		}
		got := ansi.Strip(ContainerDetails(container.InspectResponse{}, DetailsOptions{Width: width}))
		for _, want := range []string{"no health check", "none"} {
			if !strings.Contains(got, want) {
				t.Errorf("empty details at %d missing %q: %s", width, want, got)
			}
		}
	}
	c := container.InspectResponse{Config: &container.Config{
		ExposedPorts: network.PortSet{network.MustParsePort("443/tcp"): {}},
	}}
	if got := ansi.Strip(ContainerDetails(c, DetailsOptions{Width: 160})); !strings.Contains(got, "443/tcp not published") {
		t.Errorf("created container's exposed port missing: %s", got)
	}
}

func TestEmptyResourceDetailsFormatting(t *testing.T) {
	for _, tc := range []struct {
		name, output, want string
	}{
		{"image", ImageDetails(docker.ImageInfo{}, 0), "ID:  —\nCreated:  —\nOS:  —\nArchitecture:  —"},
		{"volume", VolumeDetails(volume.Volume{}, nil, true), "Name:  —\nDriver:  —\nScope:  —"},
		{"network", NetworkDetails(network.Inspect{}), "Name:  —\nID:  —\nDriver:  —\nScope:  —"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := ansi.Strip(tc.output)
			if !strings.HasPrefix(out, tc.want) {
				t.Fatalf("missing fields changed formatting:\n%s", out)
			}
			if !strings.Contains(out, "\n\nLabels\nnone\n\n") {
				t.Fatalf("empty labels changed section spacing:\n%s", out)
			}
			if strings.HasSuffix(out, "\n") {
				t.Fatal("details have a trailing newline")
			}
		})
	}
}
