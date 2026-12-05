package tui

import (
	"context"
	"net/netip"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"

	"github.com/spar/dpad/internal/render"
)

// stubClipboard records native clipboard writes and runs dp as if local.
func stubClipboard(t *testing.T) *[]string {
	t.Helper()
	t.Setenv("SSH_CONNECTION", "")
	t.Setenv("SSH_TTY", "")
	var got []string
	old := writeNative
	writeNative = func(s string) error { got = append(got, s); return nil }
	t.Cleanup(func() { writeNative = old })
	return &got
}

func copyTestApp() *App {
	a := newTestApp()
	a.Update(containersMsg{items: []container.Summary{{
		ID: "3f2a8c9d1e2b", Names: []string{"/shop-api-1"}, Image: "shop/api:1.4",
		Labels: map[string]string{composeProjectLabel: "shop", composeServiceLabel: "api"},
		NetworkSettings: &container.NetworkSettingsSummary{Networks: map[string]*network.EndpointSettings{
			"shop_default": {IPAddress: netip.MustParseAddr("172.18.0.5")},
		}},
	}}})
	return a
}

func TestCopyYYCopiesContainerName(t *testing.T) {
	got := stubClipboard(t)
	a := copyTestApp()
	a.resize(200, 30)
	if !strings.Contains(ansi.Strip(a.footer()), "y copy") {
		t.Fatalf("footer does not offer copy: %q", ansi.Strip(a.footer()))
	}
	a.update(key("y"))
	if a.copyPicker == nil {
		t.Fatal("y did not open the copy menu")
	}
	view := ansi.Strip(a.copyPicker.View())
	for _, want := range []string{"shop-api-1", "3f2a8c9d1e2b", "shop/api:1.4", "IP shop_default", "172.18.0.5", "project", "service"} {
		if !strings.Contains(view, want) {
			t.Errorf("copy menu is missing %q:\n%s", want, view)
		}
	}
	run(a, a.update(key("y")))
	if a.copyPicker != nil {
		t.Fatal("copying did not close the menu")
	}
	if len(*got) != 1 || (*got)[0] != "shop-api-1" {
		t.Fatalf("clipboard got %q, want the name", *got)
	}
	if a.flash != "copied name: shop-api-1" || a.flashErr {
		t.Fatalf("status = %q", a.flash)
	}
}

func TestCopyFilterPicksIP(t *testing.T) {
	got := stubClipboard(t)
	a := copyTestApp()
	a.update(key("y"))
	for _, k := range []string{"/", "1", "7", "2", "enter"} {
		a.update(key(k))
	}
	run(a, a.update(key("enter")))
	if len(*got) != 1 || (*got)[0] != "172.18.0.5" {
		t.Fatalf("clipboard got %q, want the IP", *got)
	}
}

func TestCopyOverSSHUsesOnlyOSC52(t *testing.T) {
	got := stubClipboard(t)
	t.Setenv("SSH_CONNECTION", "10.0.0.2 51000 10.0.0.1 22")
	run(newTestApp(), copyText("x"))
	if len(*got) != 0 {
		t.Fatalf("over SSH dp wrote the remote host's clipboard: %q", *got)
	}
}

func TestCopyEscLeavesClipboardAlone(t *testing.T) {
	got := stubClipboard(t)
	a := copyTestApp()
	a.update(key("y"))
	run(a, a.update(key("esc")))
	if a.copyPicker != nil || len(*got) != 0 || a.flash != "" {
		t.Fatalf("esc copied %q or left the menu open", *got)
	}
}

func TestCopyDetailsSecretsNeedReveal(t *testing.T) {
	got := stubClipboard(t)
	a := newTestApp()
	f := &fakeClient{inspect: container.InspectResponse{
		Name: "/db", ID: "db-id", Image: "sha256:abc",
		Config: &container.Config{Image: "postgres:17", Env: []string{"POSTGRES_PASSWORD=hunter2", "DATABASE_URL=postgres://shop:hunter2@db/shop", "PG_MAJOR=17", "PATH=/usr/bin"}},
		Mounts: []container.MountPoint{{Name: "shop_pgdata", Source: "/var/lib/docker/volumes/shop_pgdata/_data", Destination: "/var/lib/postgresql/data"}},
	}, imageEnv: []string{"PG_MAJOR=17", "PATH=/usr/bin"}}
	v, load := NewDetailsView(context.Background(), f, "db-id", "db", 120, 20)
	defer v.Close()
	v.Update(load())
	a.details = v

	a.update(key("y"))
	p := a.copyPicker
	if p == nil {
		t.Fatal("y in Details did not open the copy menu")
	}
	view := ansi.Strip(p.View())
	if strings.Contains(view, "hunter2") || !strings.Contains(view, "env POSTGRES_PASSWORD") || !strings.Contains(view, "postgres://shop:••••@db/shop") {
		t.Fatalf("secret shown before reveal:\n%s", view)
	}
	for _, want := range []string{"mount /var/lib/postgresql/data", "volume /var/lib/postgresql/data", "shop_pgdata", "env PG_MAJOR"} {
		if !strings.Contains(view, want) {
			t.Errorf("copy menu is missing %q:\n%s", want, view)
		}
	}
	for _, k := range []string{"/", "P", "A", "S", "S", "enter"} {
		a.update(key(k))
	}
	run(a, a.update(key("enter")))
	if len(*got) != 0 || !a.flashErr || a.copyPicker == nil {
		t.Fatalf("masked secret copied: %q, status %q", *got, a.flash)
	}
	a.update(key("s"))
	if !v.opts.Reveal || !strings.Contains(ansi.Strip(p.View()), "hunter2") {
		t.Fatal("s in the copy menu did not reveal secrets in the menu and Details")
	}
	run(a, a.update(key("enter")))
	if len(*got) != 1 || (*got)[0] != "hunter2" {
		t.Fatalf("clipboard got %q", *got)
	}
	if strings.Contains(a.flash, "hunter2") || a.flashErr || a.screen() != v {
		t.Fatalf("status %q shows the secret, or the menu did not return to Details", a.flash)
	}
}

func TestDetailsCopyItemsImageEnvIsNotSecret(t *testing.T) {
	c := container.InspectResponse{Config: &container.Config{Env: []string{"API_TOKEN=from-image", "DB_PASSWORD="}}}
	for _, it := range detailsCopyItems(c, render.DetailsOptions{ImageEnv: []string{"API_TOKEN=from-image"}}) {
		if it.secret() {
			t.Errorf("%s is masked, but the image set it", it.label)
		}
		if it.label == "env DB_PASSWORD" {
			t.Error("empty values are offered")
		}
	}
}

func TestCopyOtherTabs(t *testing.T) {
	a := newTestApp()
	a.tabs[5].(*VolumesView).setItems([]volume.Volume{{Name: "pgdata", Mountpoint: "/var/lib/docker/volumes/pgdata/_data"}}, nil)
	a.tabs[6].(*NetworksView).setItems([]network.Summary{{Network: network.Network{Name: "shop_default", ID: "net1",
		IPAM: network.IPAM{Config: []network.IPAMConfig{{Subnet: netip.MustParsePrefix("172.18.0.0/16"), Gateway: netip.MustParseAddr("172.18.0.1")}}}}}}, nil)
	for _, tt := range []struct {
		tab  string
		want []string
	}{
		{"6", []string{"pgdata", "mountpoint", "/var/lib/docker/volumes/pgdata/_data"}},
		{"7", []string{"shop_default", "net1", "172.18.0.0/16", "172.18.0.1"}},
	} {
		press(a, tt.tab)
		a.update(key("y"))
		if a.copyPicker == nil {
			t.Fatalf("tab %s: y did not open the copy menu", tt.tab)
		}
		view := ansi.Strip(a.copyPicker.View())
		for _, w := range tt.want {
			if !strings.Contains(view, w) {
				t.Errorf("tab %s: menu is missing %q:\n%s", tt.tab, w, view)
			}
		}
		a.update(key("esc"))
	}
}
