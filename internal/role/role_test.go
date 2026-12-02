package role

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBuiltinsLoad(t *testing.T) {
	reg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	all := reg.All()
	if len(all) < 15 {
		t.Fatalf("only %d built-in roles", len(all))
	}
	for _, r := range all {
		if r.Summary == "" || len(r.Expertise) == 0 || r.Prompt == "" {
			t.Errorf("%s is incomplete", r.Name)
		}
		if len(r.Skills) != 0 || len(r.Labels) != 0 {
			t.Errorf("%s: built-in roles use no library skills, and keep labels in expertise: %v %v", r.Name, r.Skills, r.Labels)
		}
	}
	if r, err := reg.Get("code-reviewer"); err != nil || r.Name != "code_reviewer" {
		t.Errorf("hyphenated lookup: %v", err)
	}
}

func TestOverride(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "backend_dev.md"), []byte("---\nname: backend_dev\ntitle: Custom\n---\nBe custom.\n"), 0o644)
	reg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := reg.Get("backend_dev")
	if r.Title != "Custom" || !r.ReadOnly() {
		t.Errorf("override not applied: %+v", r)
	}
}

// skills: used to hold labels. Entries that aren't skill names still are,
// read as expertise; kebab-case ones name library skills.
func TestLegacySkillLabels(t *testing.T) {
	r, err := Parse([]byte("---\nname: game_designer\nexpertise: [balancing]\nskills: [level design, Go, balancing, release-notes]\n---\nx"), "t")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.Expertise, []string{"balancing", "level design", "Go"}) || !slices.Equal(r.Skills, []string{"balancing", "release-notes"}) ||
		!slices.Equal(r.Labels, []string{"level design", "Go"}) {
		t.Errorf("%+v", r)
	}
	// Saving it writes the labels where they belong.
	data, err := Marshal(r)
	if err != nil || !strings.Contains(string(data), "expertise: [balancing, level design, Go]\nskills: [balancing, release-notes]\n") {
		t.Errorf("%s %v", data, err)
	}
}

// A file with no expertise: and a label under skills: predates skills: all
// of skills: is labels, one-word ones too, so none is left naming a skill
// that doesn't exist.
func TestLegacySkillsAllLabels(t *testing.T) {
	for in, want := range map[string]struct{ expertise, skills []string }{
		"skills: [Go, concurrency, error handling]":             {[]string{"Go", "concurrency", "error handling"}, nil},
		"skills: [go-style, pdf]":                               {nil, []string{"go-style", "pdf"}},
		"expertise: []\nskills: [Go, concurrency]":              {[]string{"Go"}, []string{"concurrency"}},
		"expertise: [SQL]\nskills: [Go, release-notes]":         {[]string{"SQL", "Go"}, []string{"release-notes"}},
		"skills: [\"\", testing, unit and integration testing]": {[]string{"testing", "unit and integration testing"}, nil},
	} {
		r, err := Parse([]byte("---\nname: backend_dev\n"+in+"\n---\nx"), "t")
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(r.Expertise, want.expertise) || !slices.Equal(r.Skills, want.skills) {
			t.Errorf("%s: expertise %q skills %q, want %q %q", in, r.Expertise, r.Skills, want.expertise, want.skills)
		}
		if data, err := Marshal(r); err != nil {
			t.Fatal(err)
		} else if again, err := Parse(data, "t"); err != nil || !slices.Equal(again.Skills, r.Skills) || !slices.Equal(again.Expertise, r.Expertise) {
			t.Errorf("%s: saved and read again: %+v %v", in, again, err)
		}
	}
}

// Parse errors say what was expected, not just what's wrong.
func TestParseErrors(t *testing.T) {
	for in, want := range map[string]string{
		"no front matter":                         `t: no front matter at the top: a role file starts with a "---" line`,
		"---\nname: x\n":                          `t: the front matter has no closing "---" line`,
		"---\nname: Bad-Name\n---\nbody":          `t: name "Bad-Name" isn't lower_snake_case (lowercase letters, digits and _, starting with a letter): try name: bad_name`,
		"---\nname: 9lives\n---\nbody":            `t: name "9lives" isn't lower_snake_case (lowercase letters, digits and _, starting with a letter)`,
		"---\ntitle: No Name\n---\nbody":          "t: the front matter has no name: add one, e.g. name: game_designer",
		"---\nname: ok\n---\n":                    `t: no instructions after the front matter`,
		"---\nname: ok\n---":                      `t: no instructions after the front matter`,
		"\n---\nname: ok\ntitle: a: b\n---\nbody": "t: the front matter isn't valid YAML: line 4: mapping values are not allowed",
	} {
		_, err := Parse([]byte(in), "t")
		if err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("Parse(%q) = %v, want %q…", in, err, want)
		}
		if strings.Contains(in, "9lives") && strings.Contains(err.Error(), "try name") {
			t.Errorf("there's no valid name to suggest for 9lives: %v", err)
		}
	}
}

// A byte order mark or blank lines before the front matter are fine.
func TestParseLeadingNoise(t *testing.T) {
	for _, in := range []string{"\uFEFF---\nname: ok\n---\nbody", "\n\n---\nname: ok\n---\nbody", "\uFEFF\r\n---\r\nname: ok\r\n---\r\nbody"} {
		if r, err := Parse([]byte(in), "t"); err != nil || r.Name != "ok" || r.Prompt != "body" {
			t.Errorf("Parse(%q) = %+v, %v", in, r, err)
		}
	}
}

func TestCombinedRoles(t *testing.T) {
	reg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	r, err := reg.Get("backend-dev+qa_engineer+backend_dev")
	if err != nil {
		t.Fatal(err)
	}
	be, _ := reg.Get("backend_dev")
	qa, _ := reg.Get("qa_engineer")
	if r.Name != "backend_dev+qa_engineer" || !strings.Contains(r.Title, "&") {
		t.Fatalf("combined %q / %q", r.Name, r.Title)
	}
	for _, w := range append(be.Writable, qa.Writable...) {
		if !slices.Contains(r.Writable, w) {
			t.Errorf("combined role cannot write %s", w)
		}
	}
	if !strings.Contains(r.Prompt, strings.TrimSpace(be.Prompt)) || !strings.Contains(r.Prompt, strings.TrimSpace(qa.Prompt)) {
		t.Error("combined prompt is missing a role's prompt")
	}
	if one, _ := reg.Get("qa_engineer+qa_engineer"); one != qa {
		t.Error("a role combined with itself should be that role")
	}
	if _, err := reg.Get("backend_dev+nope"); err == nil {
		t.Error("unknown part accepted")
	}
}
