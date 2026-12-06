package tui

import (
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
)

func stubBrowser(t *testing.T) *[]string {
	t.Helper()
	var got []string
	old := openURL
	openURL = func(u string) error { got = append(got, u); return nil }
	t.Cleanup(func() { openURL = old })
	return &got
}

func portTestApp(f *fakeClient, ports ...container.PortSummary) *App {
	a := newTestApp()
	a.client = f
	a.resize(150, 30)
	a.Update(containersMsg{items: []container.Summary{{ID: "abc123", Names: []string{"/shop-web-1"}, Ports: ports}}})
	return a
}

var (
	allV4    = netip.MustParseAddr("0.0.0.0")
	loopback = netip.MustParseAddr("127.0.0.1")
)

func TestOpenPortOpensTheOnlyPort(t *testing.T) {
	opened := stubBrowser(t)
	a := portTestApp(&fakeClient{},
		container.PortSummary{IP: allV4, PrivatePort: 80, PublicPort: 8080, Type: "tcp"},
		container.PortSummary{IP: netip.MustParseAddr("::"), PrivatePort: 80, PublicPort: 8080, Type: "tcp"},
	)
	run(a, a.update(key("w")))
	if a.portPicker != nil {
		t.Fatal("one port should open without a picker")
	}
	if !slices.Equal(*opened, []string{"http://localhost:8080"}) || a.flash != "opened http://localhost:8080" {
		t.Fatalf("opened %q, status %q", *opened, a.flash)
	}
}

func TestOpenPortWithoutPublishedPorts(t *testing.T) {
	opened := stubBrowser(t)
	a := portTestApp(&fakeClient{}, container.PortSummary{PrivatePort: 80, Type: "tcp"})
	run(a, a.update(key("w")))
	if len(*opened) != 0 || a.flash != "shop-web-1 has no published TCP ports" || !a.flashErr {
		t.Fatalf("opened %q, status %q", *opened, a.flash)
	}
}

func TestOpenPortPickerOverSSH(t *testing.T) {
	opened := stubBrowser(t)
	clip := stubClipboard(t)
	f := &fakeClient{remoteHost: "192.168.50.214"}
	a := portTestApp(f,
		container.PortSummary{IP: allV4, PrivatePort: 80, PublicPort: 8080, Type: "tcp"},
		container.PortSummary{IP: loopback, PrivatePort: 5432, PublicPort: 5432, Type: "tcp"},
	)
	a.update(key("w"))
	if a.portPicker == nil {
		t.Fatal("two ports should open the picker")
	}
	view := ansi.Strip(a.portPicker.View())
	for _, want := range []string{"5432", "127.0.0.1 · ssh tunnel", "8080", "80/tcp", "all addresses"} {
		if !strings.Contains(view, want) {
			t.Errorf("picker is missing %q:\n%s", want, view)
		}
	}
	if !strings.Contains(ansi.Strip(a.portPicker.Footer()), "t open via tunnel") {
		t.Fatalf("footer = %q", ansi.Strip(a.portPicker.Footer()))
	}

	run(a, a.update(key("enter")))
	if !slices.Equal(*opened, []string{"http://localhost:5432"}) {
		t.Fatalf("loopback port opened %q", *opened)
	}

	a.update(key("w"))
	a.update(key("j"))
	run(a, a.update(key("y")))
	if !slices.Equal(*clip, []string{"http://192.168.50.214:8080"}) || a.flash != "copied http://192.168.50.214:8080" {
		t.Fatalf("clipboard %q, status %q", *clip, a.flash)
	}

	a.update(key("w"))
	a.update(key("j"))
	run(a, a.update(key("t")))
	if want := "port url 0.0.0.0:8080 tunnel=true"; !slices.Contains(f.actions, want) {
		t.Fatalf("actions = %q, want %q", f.actions, want)
	}
}

func TestOpenPortPickerHasNoTunnelLocally(t *testing.T) {
	stubBrowser(t)
	f := &fakeClient{}
	a := portTestApp(f,
		container.PortSummary{IP: allV4, PrivatePort: 80, PublicPort: 8080, Type: "tcp"},
		container.PortSummary{IP: allV4, PrivatePort: 443, PublicPort: 8443, Type: "tcp"},
	)
	a.update(key("w"))
	if strings.Contains(ansi.Strip(a.portPicker.Footer()), "tunnel") {
		t.Fatal("a local daemon has nothing to tunnel through")
	}
	a.update(key("t"))
	if a.portPicker == nil || len(f.actions) != 0 {
		t.Fatalf("t should do nothing locally: %q", f.actions)
	}
	a.update(key("esc"))
	if a.portPicker != nil {
		t.Fatal("esc did not close the picker")
	}
}

func TestOpenPortFromDetails(t *testing.T) {
	opened := stubBrowser(t)
	a := portTestApp(&fakeClient{})
	a.details = &DetailsView{id: "abc123", name: "shop-web-1", info: &container.InspectResponse{
		NetworkSettings: &container.NetworkSettings{Ports: network.PortMap{
			network.MustParsePort("80/tcp"): {{HostIP: allV4, HostPort: "8081"}},
		}},
	}}
	run(a, a.update(key("w")))
	if !slices.Equal(*opened, []string{"http://localhost:8081"}) {
		t.Fatalf("opened %q", *opened)
	}
}

func TestOpenPortReportsErrors(t *testing.T) {
	old := openURL
	openURL = func(string) error { return errors.New("no browser") }
	t.Cleanup(func() { openURL = old })
	a := portTestApp(&fakeClient{}, container.PortSummary{IP: allV4, PrivatePort: 80, PublicPort: 8080, Type: "tcp"})
	run(a, a.update(key("w")))
	if !a.flashErr || !strings.Contains(a.flash, "couldn't open http://localhost:8080") {
		t.Fatalf("status = %q", a.flash)
	}
}

func TestOpenPortPickerClosesATunnel(t *testing.T) {
	opened := stubBrowser(t)
	f := &fakeClient{remoteHost: "server", tunnels: map[uint16]string{5432: "127.0.0.1:40001"}}
	a := portTestApp(f, container.PortSummary{IP: loopback, PrivatePort: 5432, PublicPort: 5432, Type: "tcp"})
	a.update(key("w"))
	if a.portPicker == nil || len(*opened) != 0 {
		t.Fatal("a port with an open tunnel should open the picker, so x can close it")
	}
	if view := ansi.Strip(a.portPicker.View()); !strings.Contains(view, "tunnel open on 127.0.0.1:40001") {
		t.Fatalf("picker does not show the tunnel:\n%s", view)
	}
	if !strings.Contains(ansi.Strip(a.portPicker.Footer()), "x close tunnel") {
		t.Fatalf("footer = %q", ansi.Strip(a.portPicker.Footer()))
	}
	a.update(key("x"))
	if len(f.tunnels) != 0 || a.flash != "closed the ssh tunnel to port 5432" || a.portPicker == nil {
		t.Fatalf("tunnels %v, status %q", f.tunnels, a.flash)
	}
	if view := ansi.Strip(a.portPicker.View()); strings.Contains(view, "tunnel open") || !strings.Contains(view, "· ssh tunnel") {
		t.Fatalf("picker still shows the closed tunnel:\n%s", view)
	}
	if strings.Contains(ansi.Strip(a.portPicker.Footer()), "close tunnel") {
		t.Fatal("footer still offers to close it")
	}
}
