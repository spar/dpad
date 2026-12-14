package docker

import (
	"archive/tar"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// FileEntry is one entry of a directory in a container.
type FileEntry struct {
	Name    string
	Mode    fs.FileMode
	Size    int64
	ModTime time.Time
	// Owner is a user name, or a numeric ID when the name is unknown.
	Owner string
	// LinkTarget is what a symlink points to, when the listing knows it.
	LinkTarget string
}

// Listing is what ListFiles found. Dirs holds the listed directory, and,
// when it was read from an archive, every directory below it as well, keyed
// by their path in the container.
type Listing struct {
	Dirs map[string][]FileEntry
	// FromArchive is set when the directory was read from the Engine API's
	// archive instead of find and stat in the container.
	FromArchive bool
}

// ListFiles lists dir in a container. It runs find and stat in the container
// when it can, which reads one directory however big its subdirectories are.
// Without them (distroless images, stopped containers) it reads the archive
// of dir instead, which holds everything below it; read counts its bytes.
func (c *Client) ListFiles(ctx context.Context, id, dir string, read *atomic.Int64) (Listing, error) {
	dir = path.Clean("/" + dir)
	out, err := c.Output(ctx, id, findCommand(dir))
	if err == nil {
		return Listing{Dirs: map[string][]FileEntry{dir: parseFind(out)}}, nil
	}
	if ctx.Err() != nil {
		return Listing{}, ctx.Err()
	}
	dirs, err := c.archiveTree(ctx, id, dir, read)
	return Listing{Dirs: dirs, FromArchive: true}, err
}

// findCommand lists dir's entries one per line as "<raw mode in hex> <size>
// <mtime> <uid> <owner> <path>". Both GNU and BusyBox find and stat accept it, and
// it needs no shell. The trailing /. lists a symlinked directory's contents.
func findCommand(dir string) []string {
	return []string{"find", strings.TrimSuffix(dir, "/") + "/.", "-mindepth", "1", "-maxdepth", "1", "-exec", "stat", "-c", "%f %s %Y %u %U %n", "{}", "+"}
}

func parseFind(out []byte) []FileEntry {
	var entries []FileEntry
	for line := range strings.Lines(string(out)) {
		f := strings.SplitN(strings.TrimSuffix(line, "\n"), " ", 6)
		if len(f) != 6 {
			continue
		}
		raw, err1 := strconv.ParseUint(f[0], 16, 32)
		size, err2 := strconv.ParseInt(f[1], 10, 64)
		mtime, err3 := strconv.ParseInt(f[2], 10, 64)
		name := path.Base(f[5])
		if err1 != nil || err2 != nil || err3 != nil || name == "." || name == "/" {
			continue
		}
		entries = append(entries, FileEntry{Name: name, Mode: unixMode(uint32(raw)), Size: size, ModTime: time.Unix(mtime, 0), Owner: owner(f[3], f[4])})
	}
	return entries
}

// owner prefers the user name, but stat prints UNKNOWN for a user the
// container's /etc/passwd lacks, as in a helper reading a volume.
func owner(uid, name string) string {
	if name == "UNKNOWN" {
		return uid
	}
	return name
}

// unixMode converts a stat(2) st_mode to an fs.FileMode.
func unixMode(m uint32) fs.FileMode {
	mode := fs.FileMode(m & 0o777)
	switch m & 0o170000 {
	case 0o040000:
		mode |= fs.ModeDir
	case 0o120000:
		mode |= fs.ModeSymlink
	case 0o020000:
		mode |= fs.ModeDevice | fs.ModeCharDevice
	case 0o060000:
		mode |= fs.ModeDevice
	case 0o010000:
		mode |= fs.ModeNamedPipe
	case 0o140000:
		mode |= fs.ModeSocket
	}
	if m&0o4000 != 0 {
		mode |= fs.ModeSetuid
	}
	if m&0o2000 != 0 {
		mode |= fs.ModeSetgid
	}
	if m&0o1000 != 0 {
		mode |= fs.ModeSticky
	}
	return mode
}

// archiveTree reads the archive of dir and groups its entries by directory.
func (c *Client) archiveTree(ctx context.Context, id, dir string, read *atomic.Int64) (map[string][]FileEntry, error) {
	res, err := c.api.CopyFromContainer(ctx, id, client.CopyFromContainerOptions{SourcePath: dir})
	if err != nil {
		return nil, err
	}
	defer res.Content.Close()
	dirs := map[string][]FileEntry{dir: nil}
	sizes := map[string]int64{}
	first, seen := "", false
	tr := tar.NewReader(countingReader{res.Content, read})
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if !seen {
			first, seen = strings.Trim(h.Name, "/"), true
			continue
		}
		rel, ok := relTo(first, h.Name)
		if !ok || rel == "" {
			continue
		}
		full := path.Join(dir, rel)
		e := FileEntry{Name: path.Base(full), Mode: h.FileInfo().Mode(), Size: h.Size, ModTime: h.ModTime, Owner: cmp.Or(h.Uname, strconv.Itoa(h.Uid))}
		if h.Uid == 0 && h.Uname == "" {
			e.Owner = "root"
		}
		switch h.Typeflag {
		case tar.TypeSymlink:
			e.LinkTarget = h.Linkname
		case tar.TypeLink:
			// A hard link has no data of its own in the archive.
			old, _ := relTo(first, h.Linkname)
			e.Size = sizes[old]
		case tar.TypeDir:
			e.Size = 0
			if _, ok := dirs[full]; !ok {
				dirs[full] = nil
			}
		}
		sizes[rel] = e.Size
		parent := path.Dir(full)
		dirs[parent] = append(dirs[parent], e)
	}
	return dirs, nil
}

// relTo returns an archive entry's path below the archive's first entry,
// first, which is the copied file or directory itself. Docker names the
// entries of /etc "etc" and "etc/passwd", and those of / "/" and "/bin".
func relTo(first, name string) (string, bool) {
	name = strings.Trim(name, "/")
	if first == "" {
		return name, true
	}
	rel, ok := strings.CutPrefix(name, first)
	if !ok || (rel != "" && rel[0] != '/') {
		return "", false
	}
	return rel[min(len(rel), 1):], true
}

// ResolvePath stats p in the container, following it if it is a symlink.
// It returns the path it ended at and what is there.
func (c *Client) ResolvePath(ctx context.Context, id, p string) (string, container.PathStat, error) {
	res, err := c.api.ContainerStatPath(ctx, id, client.ContainerStatPathOptions{Path: p})
	if err != nil {
		return "", container.PathStat{}, err
	}
	if res.Stat.Mode&os.ModeSymlink == 0 || res.Stat.LinkTarget == "" {
		return p, res.Stat, nil
	}
	target := res.Stat.LinkTarget
	if !path.IsAbs(target) {
		target = path.Join(path.Dir(p), target)
	}
	res, err = c.api.ContainerStatPath(ctx, id, client.ContainerStatPathOptions{Path: target})
	return target, res.Stat, err
}

// ReadFile returns up to limit bytes of a file in the container and the
// file's whole size.
func (c *Client) ReadFile(ctx context.Context, id, p string, limit int64) ([]byte, int64, error) {
	p, st, err := c.ResolvePath(ctx, id, p)
	if err != nil {
		return nil, 0, err
	}
	if st.Mode.IsDir() {
		return nil, 0, fmt.Errorf("%s is a directory", p)
	}
	res, err := c.api.CopyFromContainer(ctx, id, client.CopyFromContainerOptions{SourcePath: p})
	if err != nil {
		return nil, 0, err
	}
	defer res.Content.Close()
	tr := tar.NewReader(res.Content)
	h, err := tr.Next()
	if err != nil {
		return nil, 0, err
	}
	data, err := io.ReadAll(io.LimitReader(tr, limit))
	return data, h.Size, err
}

// CopyResult counts what a copy wrote.
type CopyResult struct {
	Files, Dirs int
	Bytes       int64
	// Skipped counts entries that could not be made here, such as device
	// files, or links where the system doesn't allow them.
	Skipped int
	// To is where the copy went.
	To string
}

// CopyFrom copies src from the container to dst on this machine, the way
// docker cp does: into dst if it is an existing directory, else as dst. It
// never replaces an existing file, and removes what it wrote if it fails or
// is cancelled. read counts the archive's bytes.
func (c *Client) CopyFrom(ctx context.Context, id, src, dst string, read *atomic.Int64) (CopyResult, error) {
	src, _, err := c.ResolvePath(ctx, id, src)
	if err != nil {
		return CopyResult{}, err
	}
	target := dst
	if dst != "" && os.IsPathSeparator(dst[len(dst)-1]) {
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return CopyResult{}, err
		}
	}
	if fi, err := os.Stat(dst); err == nil {
		if !fi.IsDir() {
			return CopyResult{}, fmt.Errorf("%s already exists", dst)
		}
		target = filepath.Join(dst, path.Base(src))
	}
	if _, err := os.Lstat(target); err == nil {
		return CopyResult{}, fmt.Errorf("%s already exists", target)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return CopyResult{}, err
	}
	res, err := c.api.CopyFromContainer(ctx, id, client.CopyFromContainerOptions{SourcePath: src})
	if err != nil {
		return CopyResult{}, err
	}
	defer res.Content.Close()
	out, err := extract(tar.NewReader(countingReader{res.Content, read}), target)
	out.To = target
	if err != nil {
		// target did not exist before, so a stopped or failed copy leaves
		// nothing half written.
		_ = os.RemoveAll(target)
	}
	return out, err
}

// extract writes an archive of one file or directory to target. os.Root
// keeps every entry inside target's directory, whatever the names and links
// in the archive say.
func extract(tr *tar.Reader, target string) (CopyResult, error) {
	var out CopyResult
	root, err := os.OpenRoot(filepath.Dir(target))
	if err != nil {
		return out, err
	}
	defer root.Close()
	base := filepath.Base(target)
	first, seen := "", false
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		if !seen {
			first, seen = strings.Trim(h.Name, "/"), true
		}
		rel, ok := relTo(first, h.Name)
		if !ok {
			out.Skipped++
			continue
		}
		p := filepath.Join(base, filepath.FromSlash(path.Clean("/"+rel)))
		perm := fs.FileMode(h.Mode) & 0o777
		switch h.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(p, perm|0o700); err != nil {
				return out, err
			}
			out.Dirs++
		case tar.TypeReg:
			f, err := root.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
			if err != nil {
				return out, err
			}
			n, err := io.Copy(f, tr)
			out.Bytes += n
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return out, err
			}
			_ = root.Chtimes(p, h.ModTime, h.ModTime)
			out.Files++
		case tar.TypeSymlink:
			if root.Symlink(h.Linkname, p) != nil {
				out.Skipped++
				continue
			}
			out.Files++
		case tar.TypeLink:
			old, ok := relTo(first, h.Linkname)
			if !ok || root.Link(filepath.Join(base, filepath.FromSlash(path.Clean("/"+old))), p) != nil {
				out.Skipped++
				continue
			}
			out.Files++
		default:
			out.Skipped++
		}
	}
}

// LocalSummary describes a file or directory on this machine before CopyTo
// sends it.
type LocalSummary struct {
	Dir   bool
	Files int
	Bytes int64
}

// SummarizeLocal walks src the way CopyTo will.
func SummarizeLocal(src string) (LocalSummary, error) {
	src, err := filepath.EvalSymlinks(src)
	if err != nil {
		return LocalSummary{}, err
	}
	fi, err := os.Stat(src)
	if err != nil {
		return LocalSummary{}, err
	}
	if !fi.IsDir() {
		return LocalSummary{Files: 1, Bytes: fi.Size()}, nil
	}
	s := LocalSummary{Dir: true}
	err = filepath.WalkDir(src, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		s.Files++
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				s.Bytes += info.Size()
			}
		}
		return nil
	})
	return s, err
}

// CopyTo copies src from this machine into the directory dir in the
// container, keeping its name. Like docker cp, the copies belong to root and
// a directory merges into one of the same name. sent counts the bytes read
// from src.
func (c *Client) CopyTo(ctx context.Context, id, src, dir string, sent *atomic.Int64) (CopyResult, error) {
	// The source itself may be a link to what the user means.
	real, err := filepath.EvalSymlinks(src)
	if err != nil {
		return CopyResult{}, err
	}
	pr, pw := io.Pipe()
	var out CopyResult
	done := make(chan struct{})
	go func() {
		defer close(done)
		pw.CloseWithError(writeTar(pw, real, filepath.Base(src), sent, &out))
	}()
	_, err = c.api.CopyToContainer(ctx, id, client.CopyToContainerOptions{DestinationPath: dir, Content: pr})
	pr.CloseWithError(errors.New("copy ended"))
	<-done
	out.To = path.Join(dir, filepath.Base(src))
	return out, err
}

func writeTar(w io.Writer, src, base string, sent *atomic.Int64, out *CopyResult) error {
	tw := tar.NewWriter(w)
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		link := ""
		if info.Mode()&fs.ModeSymlink != 0 {
			if link, err = os.Readlink(p); err != nil {
				return err
			}
		}
		if !info.Mode().IsRegular() && !info.IsDir() && info.Mode()&fs.ModeSymlink == 0 {
			out.Skipped++
			return nil
		}
		h, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		h.Name = path.Join(base, filepath.ToSlash(rel))
		if info.IsDir() {
			h.Name += "/"
		}
		h.Uid, h.Gid, h.Uname, h.Gname = 0, 0, "", ""
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		switch {
		case info.IsDir():
			out.Dirs++
		case info.Mode().IsRegular():
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			n, err := io.Copy(tw, countingReader{f, sent})
			f.Close()
			out.Bytes += n
			if err != nil {
				return err
			}
			out.Files++
		default:
			out.Files++
		}
		return nil
	})
	if err != nil {
		return err
	}
	return tw.Close()
}

// countingReader adds what it reads to n, which may be nil.
type countingReader struct {
	r io.Reader
	n *atomic.Int64
}

func (c countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if c.n != nil {
		c.n.Add(int64(n))
	}
	return n, err
}
