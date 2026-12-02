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
// The library lives in <config>/skills, one <name>.md file per skill. An
// imported skill is a copy: ackn4th never fetches it again, so the person
// can edit it freely.
package skill

import (
	"bytes"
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
}

// MaxSize bounds a skill file. Every request an agent makes carries its
// skills (cached, but still read), so they should be short; the Agent
// Skills spec suggests under 500 lines.
const MaxSize = 64 << 10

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
func Parse(data []byte, src string) (*Skill, error) {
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
		body = rest
	}
	sk.Name = strings.TrimSpace(sk.Name)
	if sk.Name == "" {
		sk.Name = NameFromSource(src)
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

// Library is the user's skills, in a directory of <name>.md files.
type Library struct{ Dir string }

// ErrExists means a skill by that name is already in the library.
var ErrExists = errors.New("skill already exists")

// ErrEmpty means the library has no skills yet.
var ErrEmpty = errors.New("your skill library is empty: import one with `ackn4th skills import <file|url>`")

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

// Save writes sk to the library. It refuses to replace a skill unless
// overwrite is set, and returns the file's path.
func (l Library) Save(sk *Skill, overwrite bool) (string, error) {
	if err := Validate(sk); err != nil {
		return "", err
	}
	data, err := Marshal(sk)
	if err != nil {
		return "", err
	}
	return l.write(sk.Name, data, overwrite)
}

// Import saves a skill file read from src (a path or URL) as given, after
// checking it. A file without front matter gets one, so the library copy
// names itself; either way a comment records where it came from and that
// it won't be fetched again. Other front matter fields (license,
// allowed-tools, …) are kept, though ackn4th doesn't use them.
func (l Library) Import(data []byte, src string, overwrite bool, now time.Time) (*Skill, string, error) {
	if len(data) > MaxSize {
		return nil, "", fmt.Errorf("%s: larger than %d KiB: skills go into every request an agent makes, so keep them short", src, MaxSize>>10)
	}
	sk, err := Parse(data, src)
	if err != nil {
		return nil, "", err
	}
	if err := Validate(sk); err != nil {
		return nil, "", fmt.Errorf("%s: %w", src, err)
	}
	note := fmt.Sprintf("# imported from %s on %s; ackn4th doesn't fetch it again: edit this copy\n", src, now.Format("2006-01-02"))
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
	p, err := l.write(sk.Name, data, overwrite)
	return sk, p, err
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

// Remove deletes a skill from the library.
func (l Library) Remove(name string) error {
	err := os.Remove(l.Path(name))
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("no skill %q in your library", name)
	}
	return err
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
