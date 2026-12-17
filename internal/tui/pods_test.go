package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/container"

	"github.com/spar/dpad/internal/docker"
)

func podContainer(id, image, state string) container.Summary {
	return container.Summary{ID: id, Names: []string{"/" + id}, Image: image, State: container.ContainerState(state)}
}

func testPod(name, status, infra string, ids ...string) docker.Pod {
	p := docker.Pod{ID: name + "-id", Name: name, Status: status, InfraID: infra}
	for _, id := range ids {
		p.Containers = append(p.Containers, docker.PodContainer{ID: id, Name: id})
	}
	return p
}

func podItems() ([]container.Summary, []docker.Pod) {
	items := []container.Summary{
		podContainer("api-infra", "localhost/podman-pause:4.9.3-0", "running"),
		podContainer("api-app", "docker.io/library/nginx:alpine", "running"),
		podContainer("api-worker", "quay.io/acme/worker@sha256:abc", "exited"),
		composeContainer("books-web", "books", "web", "running"),
		podContainer("lonely", "alpine", "running"),
		composeContainer("api-db", "api", "db", "running"),
	}
	pods := []docker.Pod{
		testPod("api", "Degraded", "api-infra", "api-infra", "api-app", "api-worker"),
		// podman-compose's pod: its containers belong to the project.
		testPod("pod_books", "Running", "", "books-web"),
	}
	return items, pods
}

func TestProjectsGroupPodmanPods(t *testing.T) {
	v := NewProjectsView()
	v.SetSize(140, 30)
	items, pods := podItems()
	v.Update(containersMsg{items: items, pods: pods})
	rows, _ := v.visible()
	keys := []string{}
	for _, r := range rows {
		keys = append(keys, r.key)
	}
	// A pod can share a Compose project's name.
	want := []string{"pod:api", "api-app", "api-worker", "api-infra", "project:api", "api-db", "project:books", "books-web"}
	if !slices.Equal(keys, want) {
		t.Fatalf("rows = %v, want %v", keys, want)
	}
	pod := rows[0].cells
	if !strings.Contains(ansi.Strip(pod[0]), "api pod") || pod[1] != "2 containers" || pod[2] != "degraded" || pod[4] != "1/2" {
		t.Fatalf("pod header = %q", pod)
	}
	if got := ansi.Strip(rows[1].cells[0]); !strings.HasSuffix(got, "nginx") {
		t.Fatalf("pod member names its image: %q", got)
	}
	if got := ansi.Strip(rows[2].cells[0]); !strings.HasSuffix(got, "worker") {
		t.Fatalf("digest and path are dropped: %q", got)
	}
	if got := ansi.Strip(rows[3].cells[0]); strings.TrimSpace(got) != "infra" {
		t.Fatalf("infra row = %q", got)
	}
	if !strings.Contains(v.Status(), "2 projects · 1 pod · 4 containers · 3 running") {
		t.Fatalf("status = %s", v.Status())
	}
	if strings.Contains(v.View(), "lonely") || strings.Contains(v.View(), "pod_books") {
		t.Fatal("a container outside pods and projects, or podman-compose's pod, is listed")
	}

	p := v.selectedProject()
	if p == nil || p.pod == nil || p.name != "api" {
		t.Fatalf("selected %+v, want pod api", p)
	}
	strip := ansi.Strip(v.View())
	if !strings.Contains(strip, "Podman pod Degraded · id api-id") || strings.Contains(strip, "Compose file labels") {
		t.Fatalf("info strip for a pod:\n%s", strip)
	}
	v.HandleKey("space")
	if rows, _ := v.visible(); len(rows) != 5 || v.selectedProject().key() != "pod:api" {
		t.Fatalf("collapsing the pod: %d rows", len(rows))
	}
	if v.collapsed["project:api"] {
		t.Fatal("collapsing the pod collapsed the project of the same name")
	}
}

func TestProjectsSayPodsOnlyOnPodman(t *testing.T) {
	v := NewProjectsView()
	v.SetSize(100, 20)
	v.Update(containersMsg{items: []container.Summary{}})
	if !strings.Contains(v.View(), "No Compose projects running") || strings.Contains(v.View(), "pods") {
		t.Fatalf("Docker empty state: %s", v.View())
	}
	v.Update(containersMsg{items: []container.Summary{}, pods: []docker.Pod{}})
	if !strings.Contains(v.View(), "No Compose projects or pods running") {
		t.Fatalf("Podman empty state: %s", v.View())
	}
}

func TestPodActionTargetsAndRunsOnePodRequest(t *testing.T) {
	items, pods := podItems()
	items[1].State = container.StatePaused
	for _, tt := range []struct {
		verb string
		ids  []string
	}{{"start", []string{"api-app", "api-worker"}}, {"stop", []string{"api-app", "api-infra"}}, {"restart", []string{"api-app", "api-worker", "api-infra"}}} {
		targets, _ := projectTargets(items, pods, "pod:api", tt.verb)
		ids := []string{}
		for _, target := range targets {
			ids = append(ids, target.id)
		}
		if !slices.Equal(ids, tt.ids) {
			t.Fatalf("%s: targets = %v, want %v", tt.verb, ids, tt.ids)
		}
	}

	c := &fakeClient{containers: items, pods: pods}
	group := composeProject{name: "api", pod: &pods[0]}
	v, load := newProjectAction(t.Context(), c, group, "stop", 120, 20)
	defer v.Close()
	v.Update(load())
	if !strings.Contains(ansi.Strip(v.View()), "stop pod api · 2 eligible") || !strings.Contains(v.View(), "podman pod stop api") {
		t.Fatalf("preview:\n%s", ansi.Strip(v.View()))
	}
	check := v.HandleKey("y")
	next := v.Update(check())
	finishProjectAction(t, v, func() any { return next() })
	// The paused container is resumed first, as pod stop skips it.
	if v.stage != "done" || !slices.Equal(c.actions, []string{"pod unpause api-id", "pod stop api-id"}) {
		t.Fatalf("stage %s, actions %v", v.stage, c.actions)
	}
	if counts := v.counts(); counts["succeeded"] != 2 {
		t.Fatalf("each row shares the pod's result: %v", counts)
	}
}

func TestPodLogsFollowMembersButNotInfra(t *testing.T) {
	c := &projectReadClient{calls: make(chan *projectReadCall, 16)}
	p, _, _ := testProjectSession(t, c)
	p.group = "pod:api"
	items, pods := podItems()
	p.update(projectLogSnapshot{items: items, pods: pods})
	ids := []string{receiveProject(t, c.calls).id, receiveProject(t, c.calls).id}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"api-app", "api-worker"}) {
		t.Fatalf("followed %v, want the pod's members but not its infra container", ids)
	}
	if s := projectStatusUntil(t, p, func(s projectLogStatus) bool { return s.sources == 2 }); s.sources != 2 {
		t.Fatal(s)
	}
}

func TestComposeKeysOnAPodExplain(t *testing.T) {
	a := newTestApp()
	items, pods := podItems()
	a.client = &fakeClient{containers: items, pods: pods}
	a.active = 3
	projects := a.tabs[3].(*ProjectsView)
	projects.Update(containersMsg{items: items, pods: pods})
	for _, k := range []string{"e", "D", "u"} {
		a.flash = ""
		a.handleKey(key(k))
		if !strings.Contains(a.flash, "api is a Podman pod") || a.composeEdit != nil || a.composeDown != nil || a.confirm != nil {
			t.Fatalf("%s on a pod: flash %q", k, a.flash)
		}
	}
	if footer := ansi.Strip(a.footer()); !strings.Contains(footer, "pod logs") || strings.Contains(footer, "edit compose") {
		t.Fatalf("footer on a pod: %s", footer)
	}
	projects.HandleKey("j")
	if cmd := a.handleKey(key("u")); a.flash == "" || cmd != nil {
		t.Fatal("u on a pod's container must not update a project")
	}
}

// BenchmarkProjectsPodsRefresh is BenchmarkNavigationRefresh/Projects on
// Podman, with 100 pods of 10 containers each in place of the projects.
func BenchmarkProjectsPodsRefresh(b *testing.B) {
	a := newTestApp()
	a.ctx = b.Context()
	a.active = 3
	items := make([]container.Summary, 1000)
	pods := make([]docker.Pod, 100)
	for i := range items {
		items[i] = podContainer(fmt.Sprintf("web-%04d", i), "docker.io/library/nginx:alpine", "running")
		p := &pods[i/10]
		p.ID, p.Name, p.Status = fmt.Sprintf("pod-%03d-id", i/10), fmt.Sprintf("pod-%03d", i/10), "Running"
		if i%10 == 0 {
			p.InfraID = items[i].ID
		}
		p.Containers = append(p.Containers, docker.PodContainer{ID: items[i].ID, Name: items[i].ID, Status: "running"})
	}
	a.resize(140, 40)
	b.ReportAllocs()
	for b.Loop() {
		a.Update(containersMsg{items: items, pods: pods})
		a.View()
	}
}
