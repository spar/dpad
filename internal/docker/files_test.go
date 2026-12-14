package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// filesEngine serves archives and stats like the Engine API's archive
// endpoints; exec always fails, as in a container without a shell.
type filesEngine struct {
	engine
	archives map[string][]byte
	stats    map[string]container.PathStat
	put      bytes.Buffer
	putDir   string
}

func (f *filesEngine) ExecCreate(context.Context, string, client.ExecCreateOptions) (client.ExecCreateResult, error) {
	return client.ExecCreateResult{}, errors.New("container web is not running")
}

func (f *filesEngine) CopyFromContainer(_ context.Context, _ string, o client.CopyFromContainerOptions) (client.CopyFromContainerResult, error) {
	b, ok := f.archives[o.SourcePath]
	if !ok {
		return client.CopyFromContainerResult{}, errors.New("Could not find the file " + o.SourcePath)
	}
	return client.CopyFromContainerResult{Content: io.NopCloser(bytes.NewReader(b))}, nil
}

func (f *filesEngine) ContainerStatPath(_ context.Context, _ string, o client.ContainerStatPathOptions) (client.ContainerStatPathResult, error) {
	st, ok := f.stats[o.Path]
	if !ok {
		return client.ContainerStatPathResult{}, errors.New("Could not find the file " + o.Path)
	}
	return client.ContainerStatPathResult{Stat: st}, nil
}

func (f *filesEngine) CopyToContainer(_ context.Context, _ string, o client.CopyToContainerOptions) (client.CopyToContainerResult, error) {
	f.putDir = o.DestinationPath
	_, err := io.Copy(&f.put, o.Content)
	return client.CopyToContainerResult{}, err
}

type tarEntry struct {
	name, body, link string
	typ              byte
	mode             int64
}

func makeTar(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Typeflag: e.typ, Mode: e.mode, Size: int64(len(e.body)), Linkname: e.link, ModTime: time.Unix(1700000000, 0)}
		if h.Mode == 0 {
			h.Mode = 0o644
		}
		if e.typ != tar.TypeReg {
			h.Size = 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestParseFind(t *testing.T) {
	out := "41ed 4096 1701730321 0 root /etc/./nginx\n" +
		"81a4 1024 1701730321 101 UNKNOWN /etc/./my file.conf\n" +
		"a1ff 9 1701730321 0 root /etc/./localtime\n" +
		"89ed 5 1701730321 0 root /etc/./suid\n" +
		"garbage line\n"
	got := parseFind([]byte(out))
	if len(got) != 4 {
		t.Fatalf("got %d entries: %+v", len(got), got)
	}
	if !got[0].Mode.IsDir() || got[0].Name != "nginx" || got[0].Mode.Perm() != 0o755 {
		t.Errorf("dir: %+v", got[0])
	}
	if got[1].Name != "my file.conf" || got[1].Size != 1024 || got[1].Owner != "101" || !got[1].Mode.IsRegular() {
		t.Errorf("file with a space: %+v", got[1])
	}
	if got[2].Mode&fs.ModeSymlink == 0 {
		t.Errorf("symlink: %+v", got[2])
	}
	if got[3].Mode&fs.ModeSetuid == 0 || got[3].Mode.Perm() != 0o755 {
		t.Errorf("setuid: %v", got[3].Mode)
	}
	if got[0].ModTime.Unix() != 1701730321 {
		t.Errorf("mtime: %v", got[0].ModTime)
	}
}

func TestFindCommandNeedsNoShell(t *testing.T) {
	got := findCommand("/")
	if got[0] != "find" || got[1] != "/." || !slices.Contains(got, "stat") {
		t.Fatalf("command: %q", got)
	}
	if got := findCommand("/lib64"); got[1] != "/lib64/." {
		t.Fatalf("a symlinked directory is not followed: %q", got)
	}
}

func TestListFilesFallsBackToTheArchive(t *testing.T) {
	e := &filesEngine{archives: map[string][]byte{
		"/etc": makeTar(t,
			tarEntry{name: "etc/", typ: tar.TypeDir, mode: 0o755},
			tarEntry{name: "etc/passwd", typ: tar.TypeReg, body: "root:x:0:0"},
			tarEntry{name: "etc/ssl/", typ: tar.TypeDir, mode: 0o755},
			tarEntry{name: "etc/ssl/cert.pem", typ: tar.TypeReg, body: "pem"},
			tarEntry{name: "etc/mtab", typ: tar.TypeSymlink, link: "/proc/mounts"},
			tarEntry{name: "etc/passwd-", typ: tar.TypeLink, link: "etc/passwd"},
		),
		"/": makeTar(t,
			tarEntry{name: "/", typ: tar.TypeDir, mode: 0o755},
			tarEntry{name: "/bin/", typ: tar.TypeDir, mode: 0o755},
			tarEntry{name: "/bin/app", typ: tar.TypeReg, body: "elf"},
		),
	}}
	c := &Client{api: e}
	var read atomic.Int64
	l, err := c.ListFiles(t.Context(), "web", "/etc", &read)
	if err != nil {
		t.Fatal(err)
	}
	if !l.FromArchive || read.Load() == 0 {
		t.Fatalf("not read from the archive, or not counted: %+v %d", l, read.Load())
	}
	names := func(entries []FileEntry) []string {
		var n []string
		for _, e := range entries {
			n = append(n, e.Name)
		}
		return n
	}
	if got := names(l.Dirs["/etc"]); !slices.Equal(got, []string{"passwd", "ssl", "mtab", "passwd-"}) {
		t.Fatalf("/etc: %q", got)
	}
	if got := names(l.Dirs["/etc/ssl"]); !slices.Equal(got, []string{"cert.pem"}) {
		t.Fatalf("/etc/ssl: %q", got)
	}
	if mtab := l.Dirs["/etc"][2]; mtab.LinkTarget != "/proc/mounts" {
		t.Fatalf("link target: %+v", mtab)
	}
	if hard := l.Dirs["/etc"][3]; hard.Size != int64(len("root:x:0:0")) {
		t.Fatalf("a hard link's size is not its file's: %+v", hard)
	}

	l, err = c.ListFiles(t.Context(), "web", "/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(l.Dirs["/"]); !slices.Equal(got, []string{"bin"}) {
		t.Fatalf("/: %q", got)
	}
	if got := names(l.Dirs["/bin"]); !slices.Equal(got, []string{"app"}) {
		t.Fatalf("/bin: %q", got)
	}

	if _, err := c.ListFiles(t.Context(), "web", "/nope", nil); err == nil {
		t.Fatal("a missing directory listed")
	}
}

func TestReadFileFollowsLinks(t *testing.T) {
	e := &filesEngine{
		stats: map[string]container.PathStat{
			"/etc/conf":     {Name: "conf", Mode: os.ModeSymlink | 0o777, LinkTarget: "/srv/app.conf"},
			"/srv/app.conf": {Name: "app.conf", Mode: 0o644, Size: 11},
			"/srv":          {Name: "srv", Mode: os.ModeDir | 0o755},
		},
		archives: map[string][]byte{"/srv/app.conf": makeTar(t, tarEntry{name: "app.conf", typ: tar.TypeReg, body: "hello world"})},
	}
	c := &Client{api: e}
	data, size, err := c.ReadFile(t.Context(), "web", "/etc/conf", 5)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hello" || size != 11 {
		t.Fatalf("got %q of %d", data, size)
	}
	if _, _, err := c.ReadFile(t.Context(), "web", "/srv", 5); err == nil {
		t.Fatal("read a directory as a file")
	}
}

func TestCopyFromExtractsSafely(t *testing.T) {
	e := &filesEngine{
		stats: map[string]container.PathStat{"/etc/app": {Name: "app", Mode: os.ModeDir | 0o755}, "/etc/app.conf": {Name: "app.conf", Mode: 0o644}},
		archives: map[string][]byte{
			"/etc/app": makeTar(t,
				tarEntry{name: "app/", typ: tar.TypeDir, mode: 0o755},
				tarEntry{name: "app/a.conf", typ: tar.TypeReg, body: "a=1", mode: 0o600},
				tarEntry{name: "app/sub/", typ: tar.TypeDir, mode: 0o755},
				tarEntry{name: "app/sub/b.conf", typ: tar.TypeReg, body: "b=2"},
				tarEntry{name: "app/../../escape", typ: tar.TypeReg, body: "x"},
				tarEntry{name: "other/evil", typ: tar.TypeReg, body: "x"},
				tarEntry{name: "app/out", typ: tar.TypeSymlink, link: "/etc"},
				tarEntry{name: "app/out/passwd", typ: tar.TypeReg, body: "x"},
				tarEntry{name: "app/null", typ: tar.TypeChar},
			),
			"/etc/app.conf": makeTar(t, tarEntry{name: "app.conf", typ: tar.TypeReg, body: "port=80"}),
		},
	}
	c := &Client{api: e}
	dir := t.TempDir()
	var read atomic.Int64
	res, err := c.CopyFrom(t.Context(), "web", "/etc/app", dir, &read)
	// The write through the link fails inside os.Root, so the copy stops.
	if err == nil {
		t.Fatal("a write through a link out of the copy succeeded")
	}
	if _, err := os.Stat(filepath.Join(dir, "app")); err == nil {
		t.Fatal("a failed copy left files behind")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "escape")); err == nil {
		t.Fatal("an entry escaped the destination")
	}
	if _, err := os.Stat(filepath.Join(dir, "other")); err == nil {
		t.Fatal("an entry outside the copied directory was written")
	}
	if res.To != filepath.Join(dir, "app") || res.Skipped == 0 || read.Load() == 0 {
		t.Fatalf("result: %+v read %d", res, read.Load())
	}

	e.archives["/etc/app"] = makeTar(t,
		tarEntry{name: "app/", typ: tar.TypeDir, mode: 0o755},
		tarEntry{name: "app/a.conf", typ: tar.TypeReg, body: "a=1", mode: 0o600},
		tarEntry{name: "app/sub/", typ: tar.TypeDir, mode: 0o755},
		tarEntry{name: "app/sub/b.conf", typ: tar.TypeReg, body: "b=2"},
		tarEntry{name: "app/sub/c.conf", typ: tar.TypeLink, link: "app/sub/b.conf"},
		tarEntry{name: "app/link", typ: tar.TypeSymlink, link: "/etc/hostname"},
	)
	res, err = c.CopyFrom(t.Context(), "web", "/etc/app", dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Windows may refuse the symlink without the right privilege.
	if res.Files+res.Skipped != 4 || res.Files < 3 || res.Dirs != 2 || res.Bytes != 6 {
		t.Fatalf("result: %+v", res)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "app", "sub", "c.conf")); err != nil || string(b) != "b=2" {
		t.Fatalf("hard link: %q %v", b, err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "app", "a.conf")); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600) {
		t.Fatalf("a.conf: %v %v", fi, err)
	}
	if _, err := c.CopyFrom(t.Context(), "web", "/etc/app", dir, nil); err == nil {
		t.Fatal("replaced an existing directory")
	}
	to := filepath.Join(dir, "renamed.conf")
	if res, err := c.CopyFrom(t.Context(), "web", "/etc/app.conf", to, nil); err != nil || res.To != to || res.Files != 1 {
		t.Fatalf("copy to a new name: %+v %v", res, err)
	}
	if b, _ := os.ReadFile(to); string(b) != "port=80" {
		t.Fatalf("renamed.conf: %q", b)
	}
	if _, err := c.CopyFrom(t.Context(), "web", "/etc/app.conf", to, nil); err == nil {
		t.Fatal("replaced an existing file")
	}
	into := filepath.Join(dir, "new") + string(filepath.Separator)
	if res, err := c.CopyFrom(t.Context(), "web", "/etc/app.conf", into, nil); err != nil || res.To != filepath.Join(dir, "new", "app.conf") {
		t.Fatalf("copy into a new directory: %+v %v", res, err)
	}
}

func TestCopyToSendsATarOfTheSource(t *testing.T) {
	src := filepath.Join(t.TempDir(), "conf")
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a.conf"), []byte("a=1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "b.conf"), []byte("b=22"), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, err := SummarizeLocal(src)
	if err != nil || !sum.Dir || sum.Files != 2 || sum.Bytes != 7 {
		t.Fatalf("summary: %+v %v", sum, err)
	}

	e := &filesEngine{}
	c := &Client{api: e}
	var sent atomic.Int64
	res, err := c.CopyTo(t.Context(), "web", src, "/etc", &sent)
	if err != nil {
		t.Fatal(err)
	}
	if e.putDir != "/etc" || res.To != "/etc/conf" || res.Files != 2 || res.Dirs != 2 || res.Bytes != 7 || sent.Load() != 7 {
		t.Fatalf("result: %+v dir %q sent %d", res, e.putDir, sent.Load())
	}
	tr := tar.NewReader(&e.put)
	var names []string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Uid != 0 || h.Gid != 0 || h.Uname != "" {
			t.Fatalf("%s is not owned by root: %+v", h.Name, h)
		}
		names = append(names, h.Name)
	}
	if !slices.Equal(names, []string{"conf/", "conf/a.conf", "conf/sub/", "conf/sub/b.conf"}) {
		t.Fatalf("names: %q", names)
	}

	if _, err := c.CopyTo(t.Context(), "web", filepath.Join(src, "missing"), "/etc", nil); err == nil {
		t.Fatal("copied a missing file")
	}
}
