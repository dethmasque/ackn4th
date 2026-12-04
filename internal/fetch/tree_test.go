package fetch

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var lim = Limits{Files: 10, Bytes: 1 << 20}

func paths(f any) string {
	var files []File
	switch v := f.(type) {
	case Folder:
		files = v.Files
	case []File:
		files = v
	}
	var out []string
	for _, f := range files {
		out = append(out, f.Path)
	}
	return strings.Join(out, " ")
}

func targz(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range entries {
		h := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}
		if strings.HasSuffix(name, ".sh") {
			h.Mode = 0o755
		}
		if body == "->" {
			h = &tar.Header{Name: name, Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if body != "->" {
			tw.Write([]byte(body))
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func TestTreeDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "vuln-scan")
	for p, body := range map[string]string{
		"SKILL.md": "x", "scripts/scan.sh": "echo", "references/cvss.md": "y", ".git/config": "z",
	} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o700)
		os.WriteFile(filepath.Join(dir, p), []byte(body), 0o600)
	}
	os.Chmod(filepath.Join(dir, "scripts/scan.sh"), 0o700)
	if runtime.GOOS != "windows" {
		os.Symlink("/etc/passwd", filepath.Join(dir, "passwd"))
	}
	if !IsTree(dir) || IsTree(filepath.Join(dir, "SKILL.md")) {
		t.Error("IsTree: a folder is one, a file isn't")
	}
	files, err := Tree(context.Background(), dir, lim)
	if err != nil {
		t.Fatal(err)
	}
	if got := paths(files); got != "SKILL.md references/cvss.md scripts/scan.sh" {
		t.Errorf("files = %s (symlinks and .git are left out)", got)
	}
	if runtime.GOOS != "windows" && !files.Files[2].Exec {
		t.Error("scripts should stay executable")
	}
	if Base(dir) != "vuln-scan" || Base(dir+"/") != "vuln-scan" {
		t.Errorf("Base = %s", Base(dir))
	}
	files, err = Tree(context.Background(), dir+"#scripts", lim)
	if err != nil || paths(files) != "scan.sh" {
		t.Errorf("#scripts: %s %v", paths(files), err)
	}
	if _, err := Tree(context.Background(), dir, Limits{Files: 2, Bytes: 1 << 20}); err == nil || !strings.Contains(err.Error(), "more than 2 files") {
		t.Errorf("too many files: %v", err)
	}
}

func TestTreeArchives(t *testing.T) {
	dir := t.TempDir()
	tgz := filepath.Join(dir, "vuln-scan.tar.gz")
	os.WriteFile(tgz, targz(t, map[string]string{"vuln-scan/SKILL.md": "x", "vuln-scan/run.sh": "echo", "vuln-scan/link": "->"}), 0o600)
	files, err := Tree(context.Background(), tgz, lim)
	if err != nil || paths(files) != "vuln-scan/SKILL.md vuln-scan/run.sh" {
		t.Fatalf("tar.gz: %s %v", paths(files), err)
	}
	if Base(tgz) != "vuln-scan" || Base(tgz+"#a/b") != "b" {
		t.Errorf("Base = %s", Base(tgz))
	}

	// An archive whose name doesn't say so is told by its first bytes.
	plain := filepath.Join(dir, "download")
	os.WriteFile(plain, targz(t, map[string]string{"s/SKILL.md": "x"}), 0o600)
	tr := &tree{ctx: context.Background(), lim: lim, src: plain}
	if f, _ := os.Open(plain); tr.archive(f, "", "", nil) != nil || paths(tr.files) != "s/SKILL.md" {
		t.Errorf("sniffed: %s", paths(tr.files))
	}
	tr = &tree{ctx: context.Background(), lim: lim, src: "x"}
	if err := tr.archive(strings.NewReader("<html>"), "", "", nil); err == nil || !strings.Contains(err.Error(), "not a .tar.gz") {
		t.Errorf("not an archive: %v", err)
	}

	var zb bytes.Buffer
	zw := zip.NewWriter(&zb)
	for _, n := range []string{"SKILL.md", "__MACOSX/._SKILL.md", "ref/a.md"} {
		w, _ := zw.Create(n)
		w.Write([]byte("x"))
	}
	zw.Close()
	zp := filepath.Join(dir, "s.zip")
	os.WriteFile(zp, zb.Bytes(), 0o600)
	if files, err := Tree(context.Background(), zp, lim); err != nil || paths(files) != "SKILL.md ref/a.md" {
		t.Errorf("zip: %s %v", paths(files), err)
	}

	// Entries that climb out of the folder are refused, not skipped.
	for _, bad := range []string{"../evil.md", "/etc/x", "a/../../b", `a\..\b`} {
		p := filepath.Join(dir, "bad.tar.gz")
		os.WriteFile(p, targz(t, map[string]string{bad: "x"}), 0o600)
		if _, err := Tree(context.Background(), p, lim); err == nil || !strings.Contains(err.Error(), "inside the folder") {
			t.Errorf("%q: %v", bad, err)
		}
	}

	big := filepath.Join(dir, "big.tar.gz")
	os.WriteFile(big, targz(t, map[string]string{"a": strings.Repeat("x", 2<<20)}), 0o600)
	if _, err := Tree(context.Background(), big, lim); err == nil || !strings.Contains(err.Error(), "more than 1 MiB") {
		t.Errorf("too big: %v", err)
	}
}

// GitHub tree pages are read from the repository's tarball, trying each
// split of the path into a ref and a folder.
func TestTreeGitHub(t *testing.T) {
	tarball := targz(t, map[string]string{
		"skills-feature-x/README.md":                 "x",
		"skills-feature-x/skills/vuln-scan/SKILL.md": "x",
		"skills-feature-x/skills/vuln-scan/a.py":     "x",
		"skills-feature-x/skills/other/SKILL.md":     "x",
	})
	var asked []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		if r.URL.Path != "/acme/skills/tar.gz/feature/x" {
			http.NotFound(w, r)
			return
		}
		w.Write(tarball)
	}))
	defer srv.Close()
	old, oldClient := codeload, http.DefaultClient
	codeload, http.DefaultClient = srv.URL+"/", srv.Client()
	defer func() { codeload, http.DefaultClient = old, oldClient }()

	src := "https://github.com/acme/skills/tree/feature/x/skills/vuln-scan"
	if !IsTree(src) || !IsTree("https://github.com/acme/skills") || IsTree("https://github.com/acme/skills/blob/main/SKILL.md") {
		t.Error("IsTree on GitHub URLs")
	}
	files, err := Tree(context.Background(), src, lim)
	if err != nil || paths(files) != "SKILL.md a.py" {
		t.Fatalf("%s %v (asked %v)", paths(files), err, asked)
	}
	if Base(src) != "vuln-scan" {
		t.Errorf("Base = %s", Base(src))
	}
	if _, err := Tree(context.Background(), "https://github.com/acme/skills/tree/feature/x/nope", lim); err == nil || !strings.Contains(err.Error(), "no folder nope") {
		t.Errorf("missing folder: %v", err)
	}
	if _, err := Tree(context.Background(), "https://github.com/acme/private/tree/main/x", lim); err == nil || !strings.Contains(err.Error(), "not found on GitHub") {
		t.Errorf("missing repo: %v", err)
	}
}

func TestIsGit(t *testing.T) {
	for src, want := range map[string]bool{
		"https://gitlab.com/acme/skills.git":                   true,
		"git+https://example.com/skills":                       true,
		"https://gitlab.com/acme/skills.git#skills/a":          true,
		"https://example.com/skill.md":                         false,
		"https://example.com/skills.tgz":                       true, // an archive
		"https://raw.githubusercontent.com/a/b/SKILL.md":       false,
		"https://codeload.github.com/a/b/tar.gz/main#b-main/x": true,
		"https://github.com/a/b/blob/main/SKILL.md#L10":        false,
	} {
		if got := IsTree(src); got != want {
			t.Errorf("IsTree(%s) = %v", src, got)
		}
	}
	if _, err := Tree(context.Background(), "git+http://example.com/x", lim); err == nil {
		t.Error("git over http should be refused")
	}
}

// A git archive's tarball records its commit, but anyone who makes an
// archive can write that comment: Tree reports it only from GitHub's.
func TestTreeCommit(t *testing.T) {
	sha := strings.Repeat("ab", 20)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header", PAXRecords: map[string]string{"comment": sha}})
	tw.WriteHeader(&tar.Header{Name: "s/SKILL.md", Mode: 0o644, Size: 1, Typeflag: tar.TypeReg})
	tw.Write([]byte("x"))
	tw.Close()
	gz.Close()
	p := filepath.Join(t.TempDir(), "s.tar.gz")
	os.WriteFile(p, buf.Bytes(), 0o600)
	f, err := Tree(context.Background(), p, lim)
	if err != nil || f.Commit != "" || paths(f) != "s/SKILL.md" {
		t.Errorf("a local archive's comment isn't a commit: %+v %v", f, err)
	}
	tr := &tree{ctx: context.Background(), lim: lim, src: "x", trusted: true}
	if err := tr.archive(bytes.NewReader(buf.Bytes()), ".tar.gz", "", nil); err != nil || tr.commit != sha {
		t.Errorf("GitHub's: %q %v", tr.commit, err)
	}
}

// What would land differently from what's read is refused: a path twice,
// two that differ only in case, a name with control characters.
func TestTreeAmbiguous(t *testing.T) {
	dir := t.TempDir()
	for name, entries := range map[string][][2]string{
		"twice":   {{"s/SKILL.md", "read"}, {"s/SKILL.md", "lands"}},
		"case":    {{"s/SKILL.md", "x"}, {"s/skill.md", "y"}},
		"control": {{"s/SKILL.md", "x"}, {"s/\x1b[2Jevil.sh", "y"}},
		"bidi":    {{"s/SKILL.md", "x"}, {"s/a\u202Ehs.txt", "y"}},
	} {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		for _, e := range entries {
			tw.WriteHeader(&tar.Header{Name: e[0], Mode: 0o644, Size: int64(len(e[1])), Typeflag: tar.TypeReg})
			tw.Write([]byte(e[1]))
		}
		tw.Close()
		gz.Close()
		p := filepath.Join(dir, name+".tar.gz")
		os.WriteFile(p, buf.Bytes(), 0o600)
		if _, err := Tree(context.Background(), p, lim); err == nil {
			t.Errorf("%s: should be refused", name)
		}
	}
}

// A download may not be redirected off https.
func TestRedirectHTTPS(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("evil")) }))
	defer plain.Close()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/s.tar.gz", http.StatusFound)
	}))
	defer srv.Close()
	old := http.DefaultClient
	http.DefaultClient = srv.Client()
	defer func() { http.DefaultClient = old }()
	if _, err := Tree(context.Background(), srv.URL+"/s.tar.gz", lim); err == nil || !strings.Contains(err.Error(), "https only") {
		t.Errorf("folder: %v", err)
	}
	if _, err := Get(context.Background(), srv.URL+"/SKILL.md", 1<<10, "skill"); err == nil || !strings.Contains(err.Error(), "https only") {
		t.Errorf("file: %v", err)
	}
}

// A zip's entry count is read from its end record before its index.
func TestZipEntries(t *testing.T) {
	var zb bytes.Buffer
	zw := zip.NewWriter(&zb)
	for _, n := range []string{"a", "b", "c"} {
		w, _ := zw.Create(n)
		w.Write([]byte("x"))
	}
	zw.SetComment("PK\x05\x06 in the comment")
	zw.Close()
	if n, err := zipEntries(zb.Bytes()); err != nil || n != 3 {
		t.Errorf("zipEntries = %d, %v", n, err)
	}
	if _, err := zipEntries([]byte("not a zip")); err == nil {
		t.Error("no end record should be an error")
	}
}

// What an archive unpacks to is bounded, files left out included, and so
// is the time it takes, for local archives too.
func TestTreeUnpackLimits(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	big := int64(maxUnpacked) + 1<<20
	tw.WriteHeader(&tar.Header{Name: "other/huge", Mode: 0o644, Size: big, Typeflag: tar.TypeReg})
	zeros := make([]byte, 1<<20)
	for n := int64(0); n < big; n += int64(len(zeros)) {
		tw.Write(zeros)
	}
	tw.Close()
	gz.Close()
	if buf.Len() > 4<<20 {
		t.Fatalf("the bomb should be small: %d", buf.Len())
	}
	p := filepath.Join(t.TempDir(), "bomb.tar.gz")
	os.WriteFile(p, buf.Bytes(), 0o600)
	if _, err := Tree(context.Background(), p+"#s", lim); err == nil || !strings.Contains(err.Error(), "unpacks to more than") {
		t.Errorf("bomb: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Tree(ctx, p+"#s", lim); err == nil || !strings.Contains(err.Error(), "gave up") {
		t.Errorf("cancelled: %v", err)
	}
}

// A Windows path isn't read as a URL with scheme "c".
func TestArchiveExtWindowsPath(t *testing.T) {
	if got := archiveExt(`C:\Users\x\vuln-scan.tar.gz`); got != ".tar.gz" {
		t.Errorf("archiveExt = %q", got)
	}
	if !IsTree(`C:\Users\x\s.zip`) {
		t.Error("a local archive by a Windows path is a folder to import")
	}
}
