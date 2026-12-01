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
		if r.Summary == "" || len(r.Skills) == 0 || r.Prompt == "" {
			t.Errorf("%s is incomplete", r.Name)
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
