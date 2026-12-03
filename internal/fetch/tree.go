package fetch

// Folders to import: an Agent Skills skill is a SKILL.md with scripts,
// references and assets beside it. Tree reads one from a local directory,
// an archive, a github.com page or an https git URL, into memory, checking
// every path so nothing in it can name a file outside the folder.

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dethmasque/ackn4th/internal/gitcmd"
)

// File is one file of a folder read for import.
type File struct {
	Path string // slash-separated, relative to the folder
	Data []byte
	Exec bool // executable, as scripts are
}

// Folder is a folder read for import.
type Folder struct {
	Files []File
	// Commit is the git commit it was read at, when its source says: a
	// clone's HEAD, or the one a GitHub tarball (git archive) records.
	Commit string
}

// Digest fingerprints files: their paths and contents, in any order, as
// "sha256:<hex>". Not their executable bits: Windows has none, so it
// couldn't tell them.
func Digest(files []File) string {
	files = slices.Clone(files)
	slices.SortFunc(files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
	h := sha256.New()
	for _, f := range files {
		fmt.Fprintf(h, "%d:%s %d\n", len(f.Path), f.Path, len(f.Data))
		h.Write(f.Data)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// Limits bound what Tree keeps: more files or bytes than this is an error.
type Limits struct {
	Files int
	Bytes int64
}

// maxDownload bounds an archive or repository download, compressed: a
// whole repository's tarball is read to find one folder in it.
const maxDownload = 256 << 20

// codeload serves GitHub's tarballs; tests point it elsewhere.
var codeload = "https://codeload.github.com/"

// maxUnpacked bounds what an archive unpacks to, files left out
// included: a small archive can unpack to far more (a "zip bomb").
const maxUnpacked = 1 << 30

// treeTimeout bounds one folder's download, clone or unpacking.
const treeTimeout = 3 * time.Minute

var (
	ghRepoRE = regexp.MustCompile(`^https://github\.com/([^/]+)/([^/]+?)(?:\.git)?/?$`)
	ghTreeRE = regexp.MustCompile(`^https://github\.com/([^/]+)/([^/]+)/tree/(.+?)/?$`)
	archives = []string{".tar.gz", ".tgz", ".tar", ".zip"}
)

// split separates a source from its #fragment, which names a folder inside
// an archive or a repository.
func split(src string) (string, string) {
	if i := strings.LastIndex(src, "#"); i >= 0 {
		return src[:i], strings.Trim(src[i+1:], "/")
	}
	return src, ""
}

func archiveExt(p string) string {
	// Only a URL is parsed as one: url.Parse reads C:\x as scheme "c".
	if strings.Contains(p, "://") {
		if u, err := url.Parse(p); err == nil {
			p = u.Path
		}
	}
	for _, e := range archives {
		if strings.HasSuffix(strings.ToLower(p), e) {
			return e
		}
	}
	return ""
}

// isGit reports whether src is a git URL: git+https://…, or https://….git.
func isGit(src string) bool {
	if strings.HasPrefix(src, "git+https://") {
		return true
	}
	u, err := url.Parse(src)
	return err == nil && u.Scheme == "https" && strings.HasSuffix(u.Path, ".git")
}

// IsTree reports whether src names a folder rather than one file: a local
// directory or archive, a github.com repository or tree page, an archive
// URL, a git URL, or a URL with a #folder.
func IsTree(src string) bool {
	base, _ := split(src)
	if !strings.Contains(base, "://") {
		if archiveExt(base) != "" {
			return true
		}
		fi, err := os.Stat(base)
		return err == nil && fi.IsDir()
	}
	// A #folder means something only in a folder: an archive whose URL
	// doesn't say so (codeload's) is told by its first bytes. A file's
	// #anchor (…/SKILL.md#L10) isn't one.
	return ghRepoRE.MatchString(base) || ghTreeRE.MatchString(base) || archiveExt(base) != "" || isGit(base) ||
		(base != src && !blobRE.MatchString(base) && !strings.HasSuffix(strings.ToLower(base), ".md"))
}

// Base is the folder's own name, for a skill that doesn't name itself:
// the last part of its path, without an archive's or git's suffix.
func Base(src string) string {
	base, sub := split(src)
	if sub != "" {
		return path.Base(sub)
	}
	if strings.Contains(base, "://") {
		if u, err := url.Parse(base); err == nil {
			base = u.Path
		}
	} else if abs, err := filepath.Abs(base); err == nil {
		base = filepath.ToSlash(abs) // "." is the current folder's name
	}
	b := path.Base(strings.TrimRight(base, "/"))
	if e := archiveExt(b); e != "" {
		return b[:len(b)-len(e)]
	}
	return strings.TrimSuffix(b, ".git")
}

// Tree reads the folder src names, keeping at most lim. A #fragment names
// a folder inside it (an archive's or a repository's), and only that is
// kept, relative to itself. Symlinks and special files are left out, and
// so are .git folders.
func Tree(ctx context.Context, src string, lim Limits) (Folder, error) {
	base, sub := split(src)
	ctx, cancel := context.WithTimeout(ctx, treeTimeout)
	defer cancel()
	t := &tree{ctx: ctx, lim: lim, src: src}
	var err error
	switch {
	case !strings.Contains(base, "://") && archiveExt(base) == "":
		err = t.dir(base, sub)
	case !strings.Contains(base, "://"):
		var f *os.File
		if f, err = os.Open(base); err == nil {
			err = t.archive(f, archiveExt(base), sub, nil)
			f.Close()
		}
	case isGit(base):
		err = t.git(ctx, strings.TrimPrefix(base, "git+"), sub)
	case ghTreeRE.MatchString(base) || ghRepoRE.MatchString(base):
		err = t.github(ctx, base, sub)
	default:
		var u *url.URL
		if u, err = url.Parse(base); err != nil || u.Scheme != "https" || u.Host == "" {
			return Folder{}, fmt.Errorf("%s: import from a folder, an archive or an https:// URL", src)
		}
		err = t.download(ctx, base, func(r io.Reader) error { return t.archive(r, archiveExt(base), sub, nil) })
	}
	if err != nil {
		return Folder{}, err
	}
	if len(t.files) == 0 {
		if sub != "" {
			return Folder{}, fmt.Errorf("%s: no files in %s", src, sub)
		}
		return Folder{}, fmt.Errorf("%s: no files", src)
	}
	slices.SortFunc(t.files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
	if err := CheckNames(t.files); err != nil {
		return Folder{}, fmt.Errorf("%s: %w", src, err)
	}
	return Folder{Files: t.files, Commit: t.commit}, nil
}

// CheckNames refuses files whose names make what's read and what lands
// differ: two that would be one file on a case-insensitive disk (or one
// path twice, as an archive can hold it), and names that can't be shown
// as they are.
func CheckNames(files []File) error {
	seen := map[string]string{}
	for _, f := range files {
		if err := printablePath(f.Path); err != nil {
			return err
		}
		k := strings.ToLower(f.Path)
		if o, dup := seen[k]; dup {
			return fmt.Errorf("holds %q twice (as %q too): which one is meant is ambiguous", f.Path, o)
		}
		seen[k] = f.Path
	}
	return nil
}

// printablePath refuses a path with control characters (which could
// rewrite a terminal showing it, or a prompt listing it) or characters
// that change how it reads without showing (bidi overrides, zero-width).
func printablePath(p string) error {
	if !utf8.ValidString(p) {
		return fmt.Errorf("%q: not a UTF-8 name", p)
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Bidi_Control, r) {
			return fmt.Errorf("%q: names with control or invisible characters aren't imported", p)
		}
	}
	return nil
}

type tree struct {
	ctx    context.Context
	lim    Limits
	src    string
	files  []File
	bytes  int64
	commit string
	// trusted says an archive's commit comment is the host's (GitHub's
	// tarballs), not one anyone who made the archive could write.
	trusted bool
}

// guard stops reading an archive when the import has taken too long or
// it has unpacked to more than maxUnpacked.
type guard struct {
	t *tree
	r io.Reader
	n int64
}

func (g *guard) Read(p []byte) (int, error) {
	if err := g.t.ctx.Err(); err != nil {
		return 0, fmt.Errorf("%s: gave up after %s", g.t.src, treeTimeout)
	}
	n, err := g.r.Read(p)
	if g.n += int64(n); g.n > maxUnpacked {
		return n, fmt.Errorf("%s: unpacks to more than %d MiB", g.t.src, maxUnpacked>>20)
	}
	return n, err
}

// clean checks an entry's path: relative, without "..", inside the folder.
// A backslash is a separator only on Windows, so it's refused everywhere
// rather than let one archive mean different files on different systems.
func clean(name string) (string, error) {
	n := strings.TrimSuffix(strings.TrimPrefix(name, "./"), "/")
	if strings.Contains(name, `\`) || n == "." || !fs.ValidPath(n) {
		return "", fmt.Errorf("%q: paths must be relative and stay inside the folder", name)
	}
	return n, nil
}

// skipped is a path Tree leaves out: version control and OS clutter.
func skipped(p string) bool {
	for _, part := range strings.Split(p, "/") {
		if part == ".git" || part == "__MACOSX" || part == ".DS_Store" {
			return true
		}
	}
	return false
}

// within re-roots p at sub, reporting whether it lies inside it.
func within(p, sub string) (string, bool) {
	if sub == "" {
		return p, true
	}
	if rest, ok := strings.CutPrefix(p, sub+"/"); ok {
		return rest, true
	}
	return "", false
}

// add keeps one regular file read from r, if it lies inside sub.
func (t *tree) add(name, sub string, r io.Reader, size int64, exec bool) error {
	p, err := clean(name)
	if err != nil {
		return fmt.Errorf("%s: %w", t.src, err)
	}
	if skipped(p) {
		return nil
	}
	p, ok := within(p, sub)
	if !ok {
		return nil
	}
	if len(t.files) >= t.lim.Files {
		return fmt.Errorf("%s: more than %d files: import the skill's own folder (add #<folder>, or use its GitHub folder page)", t.src, t.lim.Files)
	}
	left := t.lim.Bytes - t.bytes
	if size > left {
		return t.tooBig()
	}
	data, err := io.ReadAll(io.LimitReader(r, left+1))
	if err != nil {
		return fmt.Errorf("%s: %s: %w", t.src, p, err)
	}
	if int64(len(data)) > left {
		return t.tooBig()
	}
	t.bytes += int64(len(data))
	t.files = append(t.files, File{Path: p, Data: data, Exec: exec})
	return nil
}

func (t *tree) tooBig() error {
	return fmt.Errorf("%s: more than %d MiB: a skill's files should be small", t.src, t.lim.Bytes>>20)
}

// dir reads a local directory, through an os.Root so nothing in it can
// lead outside.
func (t *tree) dir(dir, sub string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	start := "."
	if sub != "" {
		start = sub
	}
	return fs.WalkDir(root.FS(), start, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := t.ctx.Err(); err != nil {
			return fmt.Errorf("%s: gave up after %s", t.src, treeTimeout)
		}
		if d.IsDir() && skipped(p) {
			return fs.SkipDir
		}
		if !d.Type().IsRegular() {
			return nil // directories, symlinks, devices
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		f, err := root.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		return t.add(p, sub, f, info.Size(), info.Mode()&0o111 != 0)
	})
}

// archive reads a .tar.gz, .tgz, .tar or .zip from r, keeping what lies
// inside sub. name, when set, maps each entry's name first, leaving out
// those it reports false for.
func (t *tree) archive(r io.Reader, ext, sub string, name func(string) (string, bool)) error {
	r = &guard{t: t, r: io.LimitReader(r, maxDownload+1)}
	if ext == "" {
		// Unnamed: tell it by its first bytes.
		br := bufio.NewReader(r)
		head, _ := br.Peek(262)
		switch {
		case bytes.HasPrefix(head, []byte{0x1f, 0x8b}):
			ext = ".tar.gz"
		case bytes.HasPrefix(head, []byte("PK\x03\x04")):
			ext = ".zip"
		case len(head) >= 262 && string(head[257:262]) == "ustar":
			ext = ".tar"
		default:
			return fmt.Errorf("%s: not a .tar.gz, .tgz, .tar or .zip archive", t.src)
		}
		r = br
	}
	if name == nil {
		name = func(n string) (string, bool) { return n, true }
	}
	if ext == ".zip" {
		data, err := io.ReadAll(r)
		if err != nil {
			return err
		}
		if len(data) > maxDownload {
			return fmt.Errorf("%s: larger than %d MiB", t.src, maxDownload>>20)
		}
		if n, err := zipEntries(data); err != nil {
			return fmt.Errorf("%s: not a zip archive: %w", t.src, err)
		} else if n > maxEntries {
			return fmt.Errorf("%s: holds %d entries, more than %d", t.src, n, maxEntries)
		}
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return fmt.Errorf("%s: not a zip archive: %w", t.src, err)
		}
		if c := strings.TrimSpace(zr.Comment); t.trusted && gitcmd.IsCommit(c) {
			t.commit = c // git archive's
		}
		unpacked := &guard{t: t}
		for _, f := range zr.File {
			if !f.Mode().IsRegular() {
				continue
			}
			n, ok := name(f.Name)
			if !ok {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				return fmt.Errorf("%s: %s: %w", t.src, f.Name, err)
			}
			unpacked.r = rc
			err = t.add(n, sub, unpacked, int64(f.UncompressedSize64), f.Mode()&0o111 != 0)
			rc.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}
	if ext != ".tar" {
		gz, err := gzip.NewReader(r)
		if err != nil {
			return fmt.Errorf("%s: not a gzip archive: %w", t.src, err)
		}
		defer gz.Close()
		r = &guard{t: t, r: gz}
	}
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: not a tar archive: %w", t.src, err)
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			if c := h.PAXRecords["comment"]; t.trusted && gitcmd.IsCommit(c) {
				t.commit = c // git archive's, as GitHub made it
			}
			continue
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		n, ok := name(h.Name)
		if !ok {
			continue
		}
		if err := t.add(n, sub, tr, h.Size, h.Mode&0o111 != 0); err != nil {
			return err
		}
	}
}

// download GETs an https URL and hands its body to read.
func (t *tree) download(ctx context.Context, u string, read func(io.Reader) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &statusError{url: u, status: resp.Status, code: resp.StatusCode}
	}
	return read(resp.Body)
}

type statusError struct {
	url, status string
	code        int
}

func (e *statusError) Error() string { return e.url + ": " + e.status }

// github reads a repository (github.com/o/r) or a folder in one
// (github.com/o/r/tree/<ref>/<path>) from its tarball, which needs no
// token. A ref can hold slashes (feature/x), so each split of the tree
// path is tried, shortest ref first.
func (t *tree) github(ctx context.Context, src, sub string) error {
	var owner, repo string
	var refs [][2]string // ref, folder
	if m := ghTreeRE.FindStringSubmatch(src); m != nil {
		owner, repo = m[1], m[2]
		parts := strings.Split(m[3], "/")
		for k := 1; k <= len(parts) && k <= 4; k++ {
			refs = append(refs, [2]string{strings.Join(parts[:k], "/"), strings.Join(parts[k:], "/")})
		}
	} else {
		m := ghRepoRE.FindStringSubmatch(src)
		owner, repo = m[1], m[2]
		refs = [][2]string{{"HEAD", ""}}
	}
	t.trusted = true
	for _, rf := range refs {
		folder := strings.Trim(path.Join(rf[1], sub), "/")
		u := codeload + owner + "/" + repo + "/tar.gz/" + rf[0]
		err := t.download(ctx, u, func(r io.Reader) error {
			// Entries sit in one top folder, <repo>-<ref>/: drop it, so
			// only the folder asked for counts against the limits.
			return t.archive(r, ".tar.gz", folder, func(n string) (string, bool) {
				_, rest, ok := strings.Cut(n, "/")
				return rest, ok && rest != ""
			})
		})
		var se *statusError
		if errors.As(err, &se) && se.code == http.StatusNotFound {
			continue
		}
		if err != nil {
			return err
		}
		if len(t.files) == 0 && folder != "" {
			return fmt.Errorf("%s: no folder %s in %s/%s at %s", t.src, folder, owner, repo, rf[0])
		}
		return nil
	}
	return fmt.Errorf("%s: not found on GitHub: check the URL; a private repository needs cloning, then import the folder", t.src)
}

// git clones an https repository with gitcmd.Clone and reads the folder.
func (t *tree) git(ctx context.Context, u, sub string) error {
	tmp, err := os.MkdirTemp("", "ackn4th-skill-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	dst := filepath.Join(tmp, "repo")
	if t.commit, err = gitcmd.Clone(ctx, u, dst, maxDownload); err != nil {
		if errors.Is(err, gitcmd.ErrNoGit) {
			return fmt.Errorf("%s: importing a git URL needs git installed", t.src)
		}
		return fmt.Errorf("%s: %w", t.src, err)
	}
	return t.dir(dst, sub)
}

// maxEntries bounds the entries a zip's index may list: it is read whole,
// before any limit on files applies.
const maxEntries = 200_000

// zipEntries reads how many entries a zip's end record says it holds,
// before the index itself is parsed.
func zipEntries(data []byte) (uint64, error) {
	const eocd, locator, eocd64 = "PK\x05\x06", "PK\x06\x07", "PK\x06\x06"
	// The record ends the file, but for its comment, which may itself
	// hold the signature: take the one whose comment length fits.
	from, i := max(0, len(data)-(22+0xffff)), -1
	for j := len(data) - 22; j >= from; j-- {
		if string(data[j:j+4]) == eocd && j+22+int(binary.LittleEndian.Uint16(data[j+20:])) == len(data) {
			i = j
			break
		}
	}
	if i < 0 {
		return 0, errors.New("no end record")
	}
	n := uint64(binary.LittleEndian.Uint16(data[i+10:]))
	if n != 0xffff {
		return n, nil
	}
	// zip64: the locator just before points at the zip64 end record.
	l := i - 20
	if l < 0 || string(data[l:l+4]) != locator {
		return 0, errors.New("no zip64 locator")
	}
	off := binary.LittleEndian.Uint64(data[l+8:])
	if off > uint64(len(data)-56) || string(data[off:off+4]) != eocd64 {
		return 0, errors.New("no zip64 end record")
	}
	return binary.LittleEndian.Uint64(data[off+32:]), nil
}

// client is the HTTP client downloads use: a redirect must stay on
// https.
func client() *http.Client {
	c := *http.DefaultClient
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return fmt.Errorf("refusing a redirect to %s: https only", req.URL.Redacted())
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &c
}
