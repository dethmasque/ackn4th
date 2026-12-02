package role

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestStoreSaveAndLoad(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "roles")}
	r := Template("data_scientist")
	r.Expertise, r.Skills, r.Writable = []string{"Python", "SQL"}, []string{"sql-style"}, []string{"notebooks/**", "*.ipynb"}
	if r.Title != "Data Scientist" {
		t.Errorf("title %q", r.Title)
	}
	if _, err := s.Save(r, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(r, false); !errors.Is(err, ErrExists) {
		t.Errorf("second save: %v", err)
	}
	reg, err := Load(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := reg.Get("data_scientist")
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Data Scientist" || len(got.Writable) != 2 || got.Prompt != strings.TrimSpace(r.Prompt) ||
		!slices.Equal(got.Expertise, r.Expertise) || !slices.Equal(got.Skills, r.Skills) || len(got.Labels) != 0 {
		t.Errorf("round trip: %+v", got)
	}
	r.Skills = []string{"Python"}
	if _, err := s.Save(r, true); err == nil || !strings.Contains(err.Error(), "isn't a skill name") {
		t.Errorf("a label as a skill: %v", err)
	}
	// Read-only roles round-trip with no writable.
	ro := Template("auditor")
	ro.Writable = nil
	s.Save(ro, false)
	reg, _ = Load(s.Dir)
	if a, _ := reg.Get("auditor"); a == nil || !a.ReadOnly() {
		t.Error("auditor should be read-only")
	}
	if err := s.Remove("auditor"); err != nil || s.Custom("auditor") {
		t.Errorf("remove: %v", err)
	}
}

func TestValidate(t *testing.T) {
	for _, r := range []*Role{
		{Name: "Bad-Name", Prompt: "x"},
		{Name: "edit", Prompt: "x"},
		{Name: "ok", Prompt: "  "},
		{Name: "ok", Prompt: "x", Writable: []string{"../outside/**"}},
		{Name: "ok", Prompt: "x", Writable: []string{"/etc/**"}},
	} {
		if Validate(r) == nil {
			t.Errorf("%+v accepted", r)
		}
	}
}

func TestOverrideAndRemove(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	b, ok := Builtin("code_reviewer")
	if !ok {
		t.Fatal("no built-in code_reviewer")
	}
	b.Prompt = "Review harder."
	s.Save(b, false)
	reg, _ := Load(s.Dir)
	if r, _ := reg.Get("code_reviewer"); r.Prompt != "Review harder." {
		t.Error("the override should win")
	}
	s.Remove("code_reviewer")
	reg, _ = Load(s.Dir)
	if r, _ := reg.Get("code_reviewer"); r.Prompt == "Review harder." {
		t.Error("removing the override should restore the built-in")
	}
	if err := s.Remove("code_reviewer"); err == nil {
		t.Error("removing an unedited built-in should say there's nothing to remove")
	}
}

func TestInvalidFileDoesNotBreakLoad(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "broken.md"), []byte("no front matter"), 0o600)
	reg, err := Load(dir)
	if err != nil || len(reg.Invalid) != 1 {
		t.Fatalf("err=%v invalid=%v", err, reg.Invalid)
	}
	if _, err := reg.Get("backend_dev"); err != nil {
		t.Error(err)
	}
}

func TestImport(t *testing.T) {
	file := "---\nname: game_designer\ntitle: Game Designer\nwritable: [\"design/**\"]\n---\nDesign the fun.\n"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(file)) }))
	defer srv.Close()
	old := http.DefaultClient
	http.DefaultClient = srv.Client()
	defer func() { http.DefaultClient = old }()

	data, err := Fetch(context.Background(), srv.URL+"/game_designer.md")
	if err != nil {
		t.Fatal(err)
	}
	s := Store{Dir: t.TempDir()}
	r, p, err := s.SaveFile(data, "url", false)
	if err != nil || r.Name != "game_designer" || filepath.Base(p) != "game_designer.md" {
		t.Fatalf("import: %v %v %s", r, err, p)
	}
	if _, _, err := s.SaveFile([]byte("---\nname: x\n---\n"), "bad", false); err == nil {
		t.Error("a role without a prompt should be refused")
	}
	if _, err := Fetch(context.Background(), "http://example.com/r.md"); err == nil {
		t.Error("plain http should be refused")
	}
	local := filepath.Join(t.TempDir(), "r.md")
	os.WriteFile(local, []byte(file), 0o600)
	if _, err := Fetch(context.Background(), local); err != nil {
		t.Error(err)
	}
}

// A kebab-case name (a Claude Code subagent file, say) is saved as
// snake_case, with the file's name: line to match and the rest untouched.
func TestImportKebabName(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	in := "---\nname: \"code-reviewer\"  # from elsewhere\ndescription: Reviews code.\n---\nReview it. name: code-reviewer stays here.\n"
	r, p, err := s.SaveFile([]byte(in), "src.md", false)
	if err != nil || r.Name != "code_reviewer" || r.Renamed != "code-reviewer" || filepath.Base(p) != "code_reviewer.md" {
		t.Fatalf("%+v %s %v", r, p, err)
	}
	got, _ := os.ReadFile(p)
	want := strings.Replace(in, `"code-reviewer"`, `"code_reviewer"`, 1)
	if string(got) != want {
		t.Errorf("saved:\n%s\nwant:\n%s", got, want)
	}
	if r, err := Parse(got, p); err != nil || r.Renamed != "" {
		t.Errorf("the saved file should need no renaming: %+v %v", r, err)
	}
	// Only hyphens are converted: anything else still needs fixing.
	if _, _, err := s.SaveFile([]byte("---\nname: Code-Reviewer\n---\nx\n"), "src.md", false); err == nil || !strings.Contains(err.Error(), "try name: code_reviewer") {
		t.Errorf("uppercase: %v", err)
	}
}
