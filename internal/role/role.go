// Package role loads agent role definitions.
//
// A role is a Markdown file with YAML front matter:
//
//	---
//	name: backend_dev
//	title: Backend Developer
//	summary: One line shown in `ackn4th roles`.
//	expertise: [Go, SQL, API design]   # labels for people; agents don't see them
//	skills: [go-style]      # skills from the library, for every agent in the role
//	writable: ["**"]        # globs the role may modify; omit for read-only
//	---
//	The body is the role's system prompt.
//
// Built-in roles are embedded from the repository's roles/ directory. Files
// in <config>/roles override or extend them by name; Store manages them.
package role

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/dethmasque/ackn4th/internal/skill"
	"github.com/dethmasque/ackn4th/roles"
)

// Role is one agent persona and its permissions.
type Role struct {
	Name    string `yaml:"name"`
	Title   string `yaml:"title"`
	Summary string `yaml:"summary"`
	// Expertise is labels for what the role is good at, shown to people.
	Expertise []string `yaml:"expertise"`
	// Skills names skills in the user's library (kebab-case): every agent
	// playing the role follows them. The runner reads them at each start.
	Skills   []string `yaml:"skills"`
	Writable []string `yaml:"writable"`
	Prompt   string   `yaml:"-"`
	Source   string   `yaml:"-"`
	// Labels lists entries of skills: that aren't skill names (Go, level
	// design), moved to Expertise: skills: used to hold the labels.
	Labels []string `yaml:"-"`
	// Renamed is the name as the file wrote it, when Parse changed it:
	// kebab-case (code-reviewer) becomes snake_case (code_reviewer).
	Renamed string `yaml:"-"`
}

// ReadOnly reports whether the role may not modify any file.
func (r *Role) ReadOnly() bool { return len(r.Writable) == 0 }

var validName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// FormatHint says how a role file is laid out, for error messages.
const FormatHint = `a role file starts with a "---" line, then YAML fields (name: is required), then another "---" line, then the instructions`

// yamlLine finds the line number in a YAML error.
var yamlLine = regexp.MustCompile(`\bline (\d+)\b`)

// Parse reads a role definition. Its errors say what was expected, since
// they're often the first a person learns of the format.
func Parse(data []byte, source string) (*Role, error) {
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	data = bytes.TrimPrefix(data, []byte("\uFEFF")) // a byte order mark from some editors
	lead := len(data)
	data = bytes.TrimLeft(data, "\n")
	lead -= len(data) // blank lines before the front matter
	if !bytes.HasPrefix(data, []byte("---\n")) {
		return nil, fmt.Errorf("%s: no front matter at the top: %s", source, FormatHint)
	}
	front, body, ok := bytes.Cut(data[4:], []byte("\n---\n"))
	if !ok {
		if f, found := bytes.CutSuffix(bytes.TrimRight(data[4:], "\n"), []byte("\n---")); found {
			front, body, ok = f, nil, true // front matter, then nothing
		}
	}
	if !ok {
		return nil, fmt.Errorf(`%s: the front matter has no closing "---" line: %s`, source, FormatHint)
	}
	var r Role
	if err := yaml.Unmarshal(front, &r); err != nil {
		// Report the line in the file, not in the front matter.
		msg := yamlLine.ReplaceAllStringFunc(strings.TrimPrefix(err.Error(), "yaml: "), func(s string) string {
			var n int
			fmt.Sscanf(s, "line %d", &n)
			return fmt.Sprintf("line %d", n+1+lead)
		})
		return nil, fmt.Errorf("%s: the front matter isn't valid YAML: %s", source, msg)
	}
	if r.Name == "" {
		return nil, fmt.Errorf("%s: the front matter has no name: add one, e.g. name: game_designer", source)
	}
	// Roles are snake_case, which sets them apart from skills (kebab-case,
	// as the Agent Skills spec has it). A kebab-case role name, as Claude
	// Code subagent files use, is turned into one rather than refused.
	if s := strings.ReplaceAll(r.Name, "-", "_"); s != r.Name && validName.MatchString(s) {
		r.Renamed, r.Name = r.Name, s
	}
	if !validName.MatchString(r.Name) {
		return nil, fmt.Errorf("%s: %s", source, nameError(r.Name))
	}
	if r.Title == "" {
		r.Title = r.Name
	}
	// skills: once held labels, which are now expertise:. A skill name is
	// kebab-case; anything else (Go, level design) is still a label. A file
	// with no expertise: that has a label under skills: predates skills, so
	// the whole list is labels, one-word ones (testing) too: kept as skills,
	// they'd name skills that don't exist.
	legacy := r.Expertise == nil && slices.ContainsFunc(r.Skills, func(s string) bool {
		s = strings.TrimSpace(s)
		return s != "" && !skill.ValidName(s)
	})
	var skills []string
	for _, s := range r.Skills {
		switch s = strings.TrimSpace(s); {
		case s == "":
		case skill.ValidName(s) && !legacy:
			skills = append(skills, s)
		default:
			r.Labels = append(r.Labels, s)
			if !slices.Contains(r.Expertise, s) {
				r.Expertise = append(r.Expertise, s)
			}
		}
	}
	r.Skills = skills
	r.Prompt = strings.TrimSpace(string(body))
	if r.Prompt == "" {
		return nil, fmt.Errorf(`%s: no instructions after the front matter: the text after the closing "---" line is what the agent is told to do`, source)
	}
	r.Source = source
	return &r, nil
}

// nameError explains why name isn't a valid role name, suggesting one
// that is when it can (Code-Reviewer: code_reviewer).
func nameError(name string) string {
	msg := fmt.Sprintf("name %q isn't lower_snake_case (lowercase letters, digits and _, starting with a letter)", name)
	s := strings.ToLower(strings.TrimSpace(name))
	s = strings.NewReplacer("-", "_", " ", "_", ".", "_").Replace(s)
	if validName.MatchString(s) {
		msg += ": try name: " + s
	}
	return msg
}

// Registry holds roles by name.
type Registry struct {
	roles map[string]*Role
	// Invalid lists user role files that couldn't be read, so one bad
	// file doesn't stop every command; `ackn4th roles` shows them.
	Invalid []error
}

// isRoleFile reports whether a file defines a role: any Markdown file but
// a README, which documents them.
func isRoleFile(name string) bool {
	return filepath.Ext(name) == ".md" && !strings.EqualFold(filepath.Base(name), "README.md")
}

// Load reads the built-in roles, then any overrides in the given directories.
// Missing directories are skipped.
func Load(overrideDirs ...string) (*Registry, error) {
	reg := &Registry{roles: map[string]*Role{}}
	err := fs.WalkDir(roles.FS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !isRoleFile(p) {
			return err
		}
		data, err := fs.ReadFile(roles.FS, p)
		if err != nil {
			return err
		}
		r, err := Parse(data, "builtin:"+p)
		if err != nil {
			return err
		}
		reg.roles[r.Name] = r
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, dir := range overrideDirs {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if e.IsDir() || !isRoleFile(e.Name()) {
				continue
			}
			p := filepath.Join(dir, e.Name())
			data, err := os.ReadFile(p)
			if err != nil {
				return nil, err
			}
			r, err := Parse(data, p)
			if err != nil {
				reg.Invalid = append(reg.Invalid, err)
				continue
			}
			reg.roles[r.Name] = r
		}
	}
	return reg, nil
}

// Get returns the named role. Hyphens are accepted in place of
// underscores, and roles joined with "+" (backend_dev+qa_engineer) name one
// agent playing all of them; see Combine.
func (g *Registry) Get(name string) (*Role, error) {
	name = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(name)), "-", "_")
	if strings.Contains(name, "+") {
		var parts []*Role
		for _, n := range strings.Split(name, "+") {
			r, err := g.Get(n)
			if err != nil {
				return nil, err
			}
			parts = append(parts, r)
		}
		return Combine(parts...), nil
	}
	if r, ok := g.roles[name]; ok {
		return r, nil
	}
	return nil, fmt.Errorf("unknown role %q (see `ackn4th roles`)", name)
}

// Combine makes one role out of several, for a single agent that does all
// of their jobs: it gets every role's prompt and may write wherever any of
// them may. Repeated roles are dropped; one role is returned as is.
func Combine(roles ...*Role) *Role {
	var uniq []*Role
	for _, r := range roles {
		if !slices.ContainsFunc(uniq, func(u *Role) bool { return u.Name == r.Name }) {
			uniq = append(uniq, r)
		}
	}
	if len(uniq) == 1 {
		return uniq[0]
	}
	c := &Role{Source: "combined"}
	var names, titles, summaries []string
	var prompt strings.Builder
	prompt.WriteString("You play several roles at once. Do each one's job, and when they pull in different directions (shipping versus testing, say), make the trade-off deliberately and say so.\n")
	for _, r := range uniq {
		names = append(names, r.Name)
		titles = append(titles, r.Title)
		summaries = append(summaries, r.Summary)
		for _, s := range r.Expertise {
			if !slices.Contains(c.Expertise, s) {
				c.Expertise = append(c.Expertise, s)
			}
		}
		for _, s := range r.Skills {
			if !slices.Contains(c.Skills, s) {
				c.Skills = append(c.Skills, s)
			}
		}
		for _, w := range r.Writable {
			if !slices.Contains(c.Writable, w) {
				c.Writable = append(c.Writable, w)
			}
		}
		fmt.Fprintf(&prompt, "\n## As the %s\n\n%s\n", r.Title, strings.TrimSpace(r.Prompt))
	}
	c.Name = strings.Join(names, "+")
	c.Title = strings.Join(titles, " & ")
	c.Summary = strings.Join(summaries, " ")
	c.Prompt = prompt.String()
	return c
}

// All returns every role sorted by name.
func (g *Registry) All() []*Role {
	out := make([]*Role, 0, len(g.roles))
	for _, r := range g.roles {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
