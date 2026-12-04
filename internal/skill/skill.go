// Package skill keeps the user's skill library: Markdown instructions an
// agent follows on top of its role, such as how a project's release works
// or a framework's conventions.
//
// A skill file has the shape of an Agent Skills SKILL.md, so existing
// skills import as they are:
//
//	---
//	name: release-notes    # kebab-case
//	description: Writes release notes from merged pull requests.
//	---
//	The instructions.
//
// The front matter is optional: without it, the name comes from the file
// (a SKILL.md takes its folder's name). Skills are kebab-case and roles
// snake_case, so the two can't be confused.
//
// The library lives in <config>/skills, one <name>.md file per skill. A
// skill imported from a folder keeps the folder's other files (scripts,
// references, assets) in <name>/ beside it; each task copies them where
// its agents can read and run them. An imported skill is a copy: ackn4th
// never fetches it again, so the person can edit it freely.
package skill

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/dethmasque/ackn4th/internal/fetch"
	"github.com/dethmasque/ackn4th/internal/ui"
	"github.com/dethmasque/ackn4th/internal/workspace"
)

// Skill is one set of instructions from the library.
type Skill struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	Prompt      string `yaml:"-"`
	Source      string `yaml:"-"`
	// Renamed is the name as the file wrote it, when Parse changed it:
	// snake_case (release_notes) becomes kebab-case (release-notes).
	Renamed string `yaml:"-"`
	// Files are the files the skill brought from its folder, besides its
	// SKILL.md: slash-separated paths relative to the folder, sorted.
	Files []string `yaml:"-"`
	// Imported is the skill's Digest when it was imported, and Commit the
	// git commit it came from, as its copy's note records them.
	Imported, Commit string `yaml:"-"`
}

// MaxSize bounds a skill file. Every request an agent makes carries its
// skills (cached, but still read), so they should be short; the Agent
// Skills spec suggests under 500 lines.
const MaxSize = 64 << 10

// MaxFiles and MaxFilesBytes bound the files a skill brings from its
// folder: scripts, references and templates, not datasets.
const (
	MaxFiles      = 256
	MaxFilesBytes = 8 << 20
)

// FilesLimits is what an import reads of a skill's folder: its files plus
// a margin for the SKILL.md, and for clutter outside the skill's own
// folder in an archive.
var FilesLimits = fetch.Limits{Files: 2 * MaxFiles, Bytes: 2 * MaxFilesBytes}

// MaxName and MaxDescription are the Agent Skills spec's limits.
const (
	MaxName        = 64
	MaxDescription = 1024
)

// FormatHint says how a skill file is laid out, for error messages.
const FormatHint = `a skill file is Markdown instructions, optionally after a front matter block: a "---" line, name: and description:, then another "---" line`

var validName = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// ValidName reports whether name is a skill name: kebab-case (lowercase
// letters and digits, joined by single hyphens), at most MaxName long.
func ValidName(name string) bool { return len(name) <= MaxName && validName.MatchString(name) }

// nameError explains why name isn't a valid skill name, suggesting one
// that is when it can.
func nameError(name string) string {
	if len(name) > MaxName {
		return fmt.Sprintf("name %q is longer than %d characters", name, MaxName)
	}
	msg := fmt.Sprintf("name %q isn't kebab-case (lowercase letters and digits, joined by single hyphens)", name)
	if s := suggest(name); ValidName(s) {
		msg += ": try name: " + s
	}
	return msg
}

// suggest turns a name into kebab-case where it plainly means one:
// Release_Notes and "release notes" become release-notes.
func suggest(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = strings.NewReplacer("_", "-", " ", "-", ".", "-").Replace(s)
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	return strings.Trim(s, "-")
}

// NameFromSource is the name a skill without one in its front matter
// takes: its file's name, or its folder's for a SKILL.md (the Agent Skills
// layout, skills/<name>/SKILL.md). src is a path or URL.
func NameFromSource(src string) string {
	if strings.Contains(src, "://") {
		if i := strings.IndexAny(src, "?#"); i >= 0 {
			src = src[:i]
		}
	} else {
		src = strings.ReplaceAll(src, `\`, "/") // a Windows path, wherever it's read
	}
	base := path.Base(src)
	if strings.EqualFold(base, "SKILL.md") {
		base = path.Base(path.Dir(src))
	}
	return strings.TrimSuffix(base, path.Ext(base))
}

// Parse reads a skill file. src (a path or URL) names a skill whose file
// doesn't. Its errors say what was expected.
func Parse(data []byte, src string) (*Skill, error) { return parse(data, src, "") }

// parse is Parse with the name a skill without one takes; "" names it for
// src.
func parse(data []byte, src, fallback string) (*Skill, error) {
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	data = bytes.TrimPrefix(data, []byte("\uFEFF"))
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("%s: not a text file: %s", src, FormatHint)
	}
	var sk Skill
	body := bytes.TrimLeft(data, "\n")
	if bytes.HasPrefix(body, []byte("---\n")) {
		front, rest, ok := bytes.Cut(body[4:], []byte("\n---\n"))
		if !ok {
			if f, found := bytes.CutSuffix(bytes.TrimRight(body[4:], "\n"), []byte("\n---")); found {
				front, rest, ok = f, nil, true
			}
		}
		if !ok {
			return nil, fmt.Errorf(`%s: the front matter has no closing "---" line: %s`, src, FormatHint)
		}
		if err := yaml.Unmarshal(front, &sk); err != nil {
			return nil, fmt.Errorf("%s: the front matter isn't valid YAML: %s", src, strings.TrimPrefix(err.Error(), "yaml: "))
		}
		if m := fingerprintRE.FindSubmatch(front); m != nil {
			sk.Imported, sk.Commit = string(m[1]), string(m[2])
		}
		body = rest
	}
	sk.Name = strings.TrimSpace(sk.Name)
	if sk.Name == "" {
		sk.Name = cmp.Or(fallback, NameFromSource(src))
	}
	if !ValidName(sk.Name) {
		if s := suggest(sk.Name); s != sk.Name && ValidName(s) && strings.ToLower(sk.Name) == sk.Name {
			// Only spacing differs (release_notes): fix it rather than refuse.
			sk.Renamed, sk.Name = sk.Name, s
		} else {
			return nil, fmt.Errorf("%s: %s", src, nameError(sk.Name))
		}
	}
	sk.Description = strings.Join(strings.Fields(sk.Description), " ")
	if utf8.RuneCountInString(sk.Description) > MaxDescription {
		return nil, fmt.Errorf("%s: the description is over %d characters: it's a line or two on when to use the skill", src, MaxDescription)
	}
	sk.Prompt = strings.TrimSpace(string(body))
	if sk.Prompt == "" {
		return nil, fmt.Errorf("%s: no instructions: the Markdown after the front matter is what the agent is told", src)
	}
	sk.Source = src
	return &sk, nil
}

// fingerprintRE reads the note Import leaves in a copy's front matter.
var fingerprintRE = regexp.MustCompile(`(?m)^# (sha256:[0-9a-f]{64}) is its fingerprint as imported(?:, from commit ([0-9a-f]{40,64}))?`)

// Digest fingerprints a skill's content: its name, description,
// instructions and files, so two copies with the same digest give agents
// the same thing.
func Digest(sk *Skill, files []fetch.File) string {
	var text strings.Builder
	for _, part := range []string{sk.Name, sk.Description, strings.TrimSpace(sk.Prompt)} {
		fmt.Fprintf(&text, "%d:%s\n", len(part), part)
	}
	// A path with a NUL in it can't be a file's.
	return fetch.Digest(append([]fetch.File{{Path: "\x00skill", Data: []byte(text.String())}}, files...))
}

// Library is the user's skills, in a directory of <name>.md files.
type Library struct{ Dir string }

// ErrExists means a skill by that name is already in the library.
var ErrExists = errors.New("skill already exists")

// ErrEmpty means the library has no skills yet.
var ErrEmpty = errors.New("your skill library is empty: import one with `ackn4th skills import <file|folder|url>`")

// SplitNames reads skill names from list values, as --skills and the
// dashboard's Skills field take them: comma- or space-separated, optionally
// in [brackets] or quotes, each once, in the order given.
func SplitNames(values ...string) []string {
	var names []string
	for _, v := range values {
		v = strings.Trim(strings.TrimSpace(v), "[]")
		for _, n := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' }) {
			if n = strings.Trim(n, `"' `); n != "" && !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	}
	return names
}

// reserved are names that would be shadowed by `ackn4th skills`
// subcommands.
var reserved = []string{"add", "edit", "import", "remove", "attach", "detach", "help"}

// Path is where the skill name lives.
func (l Library) Path(name string) string { return filepath.Join(l.Dir, name+".md") }

// FilesDir is where the files skill name brought from its folder live.
func (l Library) FilesDir(name string) string { return filepath.Join(l.Dir, name) }

// Files lists the files skill name brought from its folder, as sorted
// slash-separated paths; none for a skill that came as one file.
func (l Library) Files(name string) ([]string, error) {
	root, err := os.OpenRoot(l.FilesDir(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var out []string
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			out = append(out, p)
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

// ReadFiles reads the files skill name brought from its folder.
func (l Library) ReadFiles(name string) ([]fetch.File, error) {
	paths, err := l.Files(name)
	if err != nil || len(paths) == 0 {
		return nil, err
	}
	root, err := os.OpenRoot(l.FilesDir(name))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var out []fetch.File
	for _, p := range paths {
		info, err := root.Stat(p)
		if err != nil {
			return nil, err
		}
		data, err := root.ReadFile(p)
		if err != nil {
			return nil, err
		}
		out = append(out, fetch.File{Path: p, Data: data, Exec: info.Mode()&0o111 != 0})
	}
	return out, nil
}

// Digest is the fingerprint of skill sk's copy in the library as it is
// now, edits included.
func (l Library) Digest(sk *Skill) (string, error) {
	files, err := l.ReadFiles(sk.Name)
	if err != nil {
		return "", err
	}
	return Digest(sk, files), nil
}

// CopyFiles copies the files skill name brought from its folder into dst,
// which it creates (dst's parent must exist). It keeps scripts
// executable.
func (l Library) CopyFiles(name, dst string) error {
	src, err := os.OpenRoot(l.FilesDir(name))
	if err != nil {
		return err
	}
	defer src.Close()
	if err := os.Mkdir(dst, 0o700); err != nil {
		return err
	}
	out, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	return fs.WalkDir(src.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == "." {
			return err
		}
		if d.IsDir() {
			return out.Mkdir(p, 0o700)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := src.ReadFile(p)
		if err != nil {
			return err
		}
		return out.WriteFile(p, data, fileMode(info.Mode()&0o111 != 0))
	})
}

func fileMode(exec bool) fs.FileMode {
	if exec {
		return 0o700
	}
	return 0o600
}

// Has reports whether the library has a skill called name.
func (l Library) Has(name string) bool {
	_, err := os.Stat(l.Path(name))
	return err == nil
}

// Get reads one skill.
func (l Library) Get(name string) (*Skill, error) {
	if !ValidName(name) {
		return nil, fmt.Errorf("%s (see `ackn4th skills`)", nameError(name))
	}
	data, err := os.ReadFile(l.Path(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("no skill %q in your library (see `ackn4th skills`)", name)
	}
	if err != nil {
		return nil, err
	}
	sk, err := Parse(data, l.Path(name))
	if err != nil {
		return nil, err
	}
	if sk.Name != name {
		return nil, fmt.Errorf("%s: says name: %s, but the file is %s.md: make them match", l.Path(name), sk.Name, name)
	}
	if sk.Files, err = l.Files(name); err != nil {
		return nil, fmt.Errorf("%s: %w", l.FilesDir(name), err)
	}
	return sk, nil
}

// All reads every skill, sorted by name. Files that can't be read are
// returned as errors, so one bad file doesn't hide the rest.
func (l Library) All() ([]*Skill, []error) {
	entries, err := os.ReadDir(l.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, []error{err}
	}
	var out []*Skill
	var bad []error
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".md" || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		sk, err := l.Get(strings.TrimSuffix(e.Name(), ".md"))
		if err != nil {
			bad = append(bad, err)
			continue
		}
		out = append(out, sk)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, bad
}

// Validate checks a skill before it is saved, beyond what Parse checks.
func Validate(sk *Skill) error {
	if !ValidName(sk.Name) {
		return errors.New(nameError(sk.Name))
	}
	if slices.Contains(reserved, sk.Name) {
		return fmt.Errorf("%q is reserved for a command: pick another name", sk.Name)
	}
	if strings.TrimSpace(sk.Prompt) == "" {
		return errors.New("the instructions are empty: they're what the agent is told")
	}
	return nil
}

// Marshal writes sk as a skill file.
func Marshal(sk *Skill) ([]byte, error) {
	front := struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description,omitempty"`
	}{sk.Name, sk.Description}
	y, err := yaml.Marshal(front)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.WriteString("---\n")
	b.Write(y)
	b.WriteString("---\n")
	b.WriteString(strings.TrimSpace(sk.Prompt) + "\n")
	return b.Bytes(), nil
}

// Save writes sk to the library, as a skill of one file: replacing a
// skill (only when overwrite is set) drops the files it had brought. It
// returns the file's path.
func (l Library) Save(sk *Skill, overwrite bool) (string, error) {
	if err := Validate(sk); err != nil {
		return "", err
	}
	data, err := Marshal(sk)
	if err != nil {
		return "", err
	}
	p, err := l.write(sk.Name, data, overwrite)
	if err != nil {
		return p, err
	}
	return p, os.RemoveAll(l.FilesDir(sk.Name))
}

// Source is a skill to import: its SKILL.md and, from a folder, the files
// beside it.
type Source struct {
	Data []byte // the SKILL.md
	// Files are the folder's other files, relative to it.
	Files []fetch.File
	// From is where it came from: a path or URL, for errors and the
	// copy's note.
	From string
	// Name is what a skill without a name: line is called; "" names it
	// for From's file (a SKILL.md's folder).
	Name string
	// Commit is the git commit it was read at, if known.
	Commit string
	// Left are files the folder held that weren't taken: credential files
	// (.env, keys), which a skill has no business bringing.
	Left []string
	// Expect, when set, is the fingerprint the person reviewed: Import
	// refuses anything else.
	Expect string
}

// ErrNotReviewed means what Import would save isn't what was reviewed.
var ErrNotReviewed = errors.New("not what was reviewed")

// Import saves a skill read from src.From as given, after checking it,
// with the files it brought from its folder. A file without front matter
// gets one, so the library copy names itself; either way a comment records
// where it came from and that it won't be fetched again. Other front
// matter fields (license, allowed-tools, …) are kept, though ackn4th
// doesn't use them. Replacing a skill replaces its files too.
func (l Library) Import(src Source, overwrite bool, now time.Time) (*Skill, string, error) {
	data := src.Data
	sk, err := prepare(src)
	if err != nil {
		return nil, "", err
	}
	if !overwrite && l.Has(sk.Name) {
		return sk, l.Path(sk.Name), fmt.Errorf("%w: %s", ErrExists, l.Path(sk.Name))
	}
	with := ""
	if n := len(src.Files); n > 0 {
		with = fmt.Sprintf(" with %d %s (in %s/)", n, plural(n, "file", "files"), sk.Name)
	}
	note := fmt.Sprintf("# imported from %s%s on %s; ackn4th doesn't fetch it again: edit this copy\n", src.From, with, now.Format("2006-01-02"))
	sk.Imported, sk.Commit = Digest(sk, src.Files), src.Commit
	note += "# " + sk.Imported + " is its fingerprint as imported"
	if sk.Commit != "" {
		note += ", from commit " + sk.Commit
	}
	note += "\n"
	data = bytes.TrimLeft(bytes.TrimPrefix(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")), []byte("\uFEFF")), "\n")
	if bytes.HasPrefix(data, []byte("---\n")) {
		if sk.Renamed != "" {
			data = renameFront(data, sk.Renamed, sk.Name)
		}
		data = append([]byte("---\n"+note), data[4:]...)
	} else {
		front, err := Marshal(&Skill{Name: sk.Name, Description: sk.Description, Prompt: "x"})
		if err != nil {
			return nil, "", err
		}
		front = bytes.TrimSuffix(front, []byte("x\n"))
		data = append(append([]byte("---\n"+note), front[4:]...), data...)
	}
	if src.Expect != "" && src.Expect != sk.Imported {
		return nil, "", fmt.Errorf("%s: its fingerprint is %s, not %s: it changed since it was reviewed: %w", src.From, sk.Imported, src.Expect, ErrNotReviewed)
	}
	// The copy must read as the source did: front matter that parses one
	// way with the note added and another without (an empty block, then
	// YAML) would turn what wasn't shown into instructions.
	if saved, err := parse(data, src.From, src.Name); err != nil || saved.Name != sk.Name || Digest(saved, src.Files) != sk.Imported {
		return nil, "", fmt.Errorf("%s: its front matter is ambiguous: the saved copy would read differently from the source, so it isn't imported: %w", src.From, ErrNotReviewed)
	}
	// The files first, beside the library: a skill never names files that
	// aren't there.
	staged, err := l.stageFiles(sk.Name, src.Files)
	if err != nil {
		return nil, "", err
	}
	if staged != "" {
		defer os.RemoveAll(staged)
	}
	p, err := l.write(sk.Name, data, true)
	if err != nil {
		return nil, "", err
	}
	if err := l.swapFiles(sk.Name, staged); err != nil {
		return nil, "", err
	}
	for _, f := range src.Files {
		sk.Files = append(sk.Files, f.Path)
	}
	sort.Strings(sk.Files)
	return sk, p, nil
}

// FromFolder picks the skill out of a folder's files, read from from: the
// SKILL.md at its top, or in the one folder that holds every other one (an
// archive's top folder). A folder of several skills is refused, saying how
// to name one.
func FromFolder(folder fetch.Folder, from string) (Source, error) {
	files := folder.Files
	if err := fetch.CheckNames(files); err != nil {
		return Source{}, fmt.Errorf("%s: %w", from, err)
	}
	var roots []string
	for _, f := range files {
		if strings.EqualFold(path.Base(f.Path), "SKILL.md") {
			roots = append(roots, strings.TrimSuffix(path.Dir(f.Path), "."))
		}
	}
	if len(roots) == 0 {
		return Source{}, fmt.Errorf("%s: no SKILL.md: a skill's folder has its instructions in SKILL.md", from)
	}
	sort.Slice(roots, func(i, j int) bool {
		return depth(roots[i]) < depth(roots[j]) || depth(roots[i]) == depth(roots[j]) && roots[i] < roots[j]
	})
	root := roots[0]
	for _, r := range roots[1:] {
		if root != "" && !strings.HasPrefix(r, root+"/") {
			return Source{}, several(from, roots)
		}
	}
	src := Source{From: from, Name: fetch.Base(from), Commit: folder.Commit}
	if root != "" {
		src.Name = path.Base(root)
	}
	for _, f := range files {
		p, ok := f.Path, root == ""
		if !ok {
			p, ok = strings.CutPrefix(f.Path, root+"/")
		}
		switch {
		case !ok:
		case strings.EqualFold(p, "SKILL.md"):
			src.Data = f.Data
		case workspace.IsSecret(p):
			src.Left = append(src.Left, p)
		default:
			f.Path = p
			src.Files = append(src.Files, f)
		}
	}
	return src, nil
}

func depth(dir string) int {
	if dir == "" {
		return 0
	}
	return strings.Count(dir, "/") + 1
}

// several explains a folder that holds more than one skill.
func several(from string, roots []string) error {
	var top []string
	for _, r := range roots {
		if !slices.ContainsFunc(top, func(t string) bool { return strings.HasPrefix(r, t+"/") }) {
			top = append(top, r)
		}
	}
	names := top
	if len(names) > 6 {
		names = append(slices.Clone(names[:6]), "…")
	}
	one := from + "#" + top[0]
	if fi, err := os.Stat(from); err == nil && fi.IsDir() {
		one = filepath.Join(from, filepath.FromSlash(top[0]))
	} else if strings.Contains(from, "#") {
		one = strings.TrimSuffix(from, "/") + "/" + top[0]
	}
	return fmt.Errorf("%s holds %d skills (%s): import one at a time, e.g. ackn4th skills import %s", from, len(top), strings.Join(names, ", "), ui.ShellArg(one))
}

// prepare parses and checks a skill to import.
func prepare(src Source) (*Skill, error) {
	if len(src.Data) > MaxSize {
		return nil, fmt.Errorf("%s: larger than %d KiB: skills go into every request an agent makes, so keep them short", src.From, MaxSize>>10)
	}
	sk, err := parse(src.Data, src.From, src.Name)
	if err != nil {
		return nil, err
	}
	if err := Validate(sk); err != nil {
		return nil, fmt.Errorf("%s: %w", src.From, err)
	}
	if err := checkFiles(src.Files); err != nil {
		return nil, fmt.Errorf("%s: %w", src.From, err)
	}
	return sk, nil
}

// Review is what importing a skill would bring, and change, so the
// person can check it first: a skill is instructions agents follow, and
// its scripts are code they may run.
type Review struct {
	Skill  *Skill // the skill to import, with Files set
	Digest string // its fingerprint
	Commit string // the commit it was read at, if known
	// Runnable are its files agents may run: executable, in scripts/, a
	// script by its extension, or starting with "#!".
	Runnable []string
	// Files are its files besides SKILL.md, sorted by path.
	Files []fetch.File
	// Exists says the library has a skill by that name; Old is it (nil
	// if it can't be read), and OldDigest its fingerprint now.
	Exists    bool
	Old       *Skill
	OldDigest string
	// Changes are the files added, changed or removed against Old's.
	Changes []FileChange
	// Left are the folder's credential files, which aren't imported.
	Left []string
}

// FileChange is one file a re-import adds ('A'), changes ('M') or
// removes ('D'). Old and New are its contents; Exec says it turns
// executable (+1) or stops being so (-1).
type FileChange struct {
	Path     string
	Op       byte
	Runnable bool
	Old, New []byte
	Exec     int
}

// Unchanged says importing would change nothing: the library's copy
// already has this content.
func (r *Review) Unchanged() bool {
	return r.Old != nil && r.Digest == r.OldDigest && len(r.Changes) == 0
}

// Review checks src as Import would and compares it with the library's
// skill of the same name, without changing anything.
func (l Library) Review(src Source) (*Review, error) {
	sk, err := prepare(src)
	if err != nil {
		return nil, err
	}
	for _, f := range src.Files {
		sk.Files = append(sk.Files, f.Path)
	}
	sort.Strings(sk.Files)
	r := &Review{Skill: sk, Digest: Digest(sk, src.Files), Commit: src.Commit, Exists: l.Has(sk.Name), Left: src.Left}
	r.Files = slices.Clone(src.Files)
	slices.SortFunc(r.Files, func(a, b fetch.File) int { return strings.Compare(a.Path, b.Path) })
	for _, f := range src.Files {
		if Runnable(f) {
			r.Runnable = append(r.Runnable, f.Path)
		}
	}
	sort.Strings(r.Runnable)
	if !r.Exists {
		return r, nil
	}
	old, err := l.Get(sk.Name)
	if err != nil {
		return r, nil // broken: replacing it is all there is to say
	}
	oldFiles, err := l.ReadFiles(sk.Name)
	if err != nil {
		return nil, err
	}
	r.Old, r.OldDigest = old, Digest(old, oldFiles)
	before := map[string]fetch.File{}
	for _, f := range oldFiles {
		before[f.Path] = f
	}
	for _, f := range src.Files {
		o, had := before[f.Path]
		delete(before, f.Path)
		switch {
		case !had:
			r.Changes = append(r.Changes, FileChange{Path: f.Path, Op: 'A', Runnable: Runnable(f), New: f.Data})
		case !bytes.Equal(o.Data, f.Data) || o.Exec != f.Exec:
			c := FileChange{Path: f.Path, Op: 'M', Runnable: Runnable(f) || Runnable(o), Old: o.Data, New: f.Data}
			switch {
			case f.Exec && !o.Exec:
				c.Exec = 1
			case o.Exec && !f.Exec:
				c.Exec = -1
			}
			r.Changes = append(r.Changes, c)
		}
	}
	for _, o := range before {
		r.Changes = append(r.Changes, FileChange{Path: o.Path, Op: 'D', Runnable: Runnable(o), Old: o.Data})
	}
	slices.SortFunc(r.Changes, func(a, b FileChange) int { return strings.Compare(a.Path, b.Path) })
	return r, nil
}

// scriptExts are extensions of files agents could run, build or load.
// The list only labels files: every text file is shown in a review
// whatever its name.
var scriptExts = []string{
	".sh", ".bash", ".zsh", ".fish", ".ksh", ".csh", ".py", ".pyw", ".rb", ".pl", ".pm", ".php", ".js", ".mjs", ".cjs",
	".jsx", ".ts", ".tsx", ".mts", ".cts", ".lua", ".r", ".awk", ".sed", ".tcl", ".go", ".rs", ".c", ".cc", ".cpp",
	".swift", ".kt", ".kts", ".java", ".scala", ".groovy", ".gradle", ".cs", ".fsx", ".ex", ".exs", ".erl", ".jl",
	".dart", ".nim", ".zig", ".hs", ".ml", ".clj", ".lisp", ".scm", ".rkt", ".mk", ".cmake", ".ninja",
	".jar", ".exe", ".bin", ".so", ".dylib", ".dll", ".wasm", ".class", ".pyc",
	".ps1", ".psm1", ".psd1", ".bat", ".cmd", ".vbs", ".vba", ".wsf", ".hta", ".applescript", ".scpt", ".command",
}

// buildFiles are file names a build tool runs.
var buildFiles = []string{"makefile", "gnumakefile", "justfile", "rakefile", "dockerfile", "containerfile",
	"package.json", "setup.py", "pyproject.toml", "build.gradle", "cmakelists.txt", "taskfile.yml", "noxfile.py", "tox.ini"}

// Runnable says whether agents could run f: it's executable, in a
// scripts or bin folder at any depth, a script or build file by its name,
// or starts with "#!".
func Runnable(f fetch.File) bool {
	lower := strings.ToLower(f.Path)
	for _, dir := range strings.Split(path.Dir(lower), "/") {
		if dir == "scripts" || dir == "script" || dir == "bin" {
			return true
		}
	}
	return f.Exec || slices.Contains(scriptExts, path.Ext(lower)) || slices.Contains(buildFiles, path.Base(lower)) ||
		bytes.HasPrefix(f.Data, []byte("#!"))
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// checkFiles bounds a skill's folder files.
func checkFiles(files []fetch.File) error {
	if len(files) > MaxFiles {
		return fmt.Errorf("its folder has %d files besides SKILL.md, more than %d: a skill brings scripts and references, not data", len(files), MaxFiles)
	}
	var total int
	for _, f := range files {
		total += len(f.Data)
		if !fs.ValidPath(f.Path) || f.Path == "." {
			return fmt.Errorf("%q: paths must stay inside the skill's folder", f.Path)
		}
	}
	if err := fetch.CheckNames(append([]fetch.File{{Path: "SKILL.md"}}, files...)); err != nil {
		return err
	}
	for _, f := range files {
		if workspace.IsSecret(f.Path) {
			return fmt.Errorf("%s: a credential file: a skill doesn't bring those", f.Path)
		}
	}
	if total > MaxFilesBytes {
		return fmt.Errorf("its folder's files come to more than %d MiB: a skill brings scripts and references, not data", MaxFilesBytes>>20)
	}
	return nil
}

// stageFiles writes files to a hidden folder in the library, returning
// it; "" when there are none.
func (l Library) stageFiles(name string, files []fetch.File) (string, error) {
	if len(files) == 0 {
		return "", nil
	}
	if err := os.MkdirAll(l.Dir, 0o700); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(l.Dir, "."+name+"-*.files")
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(dir)
	if err == nil {
		defer root.Close()
		for _, f := range files {
			if d := path.Dir(f.Path); d != "." {
				if err = root.MkdirAll(d, 0o700); err != nil {
					break
				}
			}
			if err = root.WriteFile(f.Path, f.Data, fileMode(f.Exec)); err != nil {
				break
			}
		}
	}
	if err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// swapFiles makes staged (or nothing, for "") skill name's files.
func (l Library) swapFiles(name, staged string) error {
	dir := l.FilesDir(name)
	old := ""
	if _, err := os.Lstat(dir); err == nil {
		old = filepath.Join(l.Dir, fmt.Sprintf(".%s-%d.old", name, time.Now().UnixNano()))
		if err := os.Rename(dir, old); err != nil {
			return err
		}
	}
	if staged != "" {
		if err := os.Rename(staged, dir); err != nil {
			if old != "" {
				os.Rename(old, dir)
			}
			return err
		}
	}
	if old != "" {
		return os.RemoveAll(old)
	}
	return nil
}

// renameFront rewrites the front matter's name: line from old to name.
func renameFront(data []byte, old, name string) []byte {
	re := regexp.MustCompile(`(?m)^(name:[ \t]*)(["']?)` + regexp.QuoteMeta(old) + `(["']?)([ \t]*(?:#.*)?)$`)
	loc := re.FindIndex(data)
	if loc == nil {
		return data
	}
	fixed := re.ReplaceAll(data[loc[0]:loc[1]], []byte("${1}${2}"+name+"${3}${4}"))
	return append(append(append([]byte{}, data[:loc[0]]...), fixed...), data[loc[1]:]...)
}

func (l Library) write(name string, data []byte, overwrite bool) (string, error) {
	if err := os.MkdirAll(l.Dir, 0o700); err != nil {
		return "", err
	}
	p := l.Path(name)
	if !overwrite && l.Has(name) {
		return p, fmt.Errorf("%w: %s", ErrExists, p)
	}
	tmp, err := os.CreateTemp(l.Dir, "."+name+"-*.part")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	return p, os.Rename(tmp.Name(), p)
}

// Remove deletes a skill from the library, with its files.
func (l Library) Remove(name string) error {
	if !ValidName(name) {
		return errors.New(nameError(name))
	}
	err := os.Remove(l.Path(name))
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("no skill %q in your library", name)
	}
	if err != nil {
		return err
	}
	return os.RemoveAll(l.FilesDir(name))
}

// Template is a starting point for a new skill.
func Template(name string) *Skill {
	return &Skill{
		Name:        name,
		Description: "One line on what this skill does and when to use it.",
		Prompt: "# " + strings.ReplaceAll(name, "-", " ") + "\n\n" +
			"Write the instructions an agent should follow: the steps, the conventions,\n" +
			"and how to check the result. Agents read this on top of their role.",
	}
}
