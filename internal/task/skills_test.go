package task

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dethmasque/ackn4th/internal/event"
	"github.com/dethmasque/ackn4th/internal/role"
	"github.com/dethmasque/ackn4th/internal/skill"
)

// A role's skills reach its agents' system prompts, read from the library
// at each start; one missing from the library is left out with a notice.
func TestRoleSkills(t *testing.T) {
	var claudeIn, geminiIn []string
	scripts := map[string]*script{
		"claude": {name: "claude", inputs: &claudeIn, replies: done("built")},
		"gemini": {name: "gemini", inputs: &geminiIn, replies: done("reviewed")},
	}
	r, tk := setup(t, scripts,
		AgentSpec{Role: "backend_dev", Provider: "claude"},
		AgentSpec{Role: "code_reviewer", Provider: "gemini"})
	roles := t.TempDir()
	os.WriteFile(filepath.Join(roles, "backend_dev.md"), []byte("---\nname: backend_dev\nskills: [go-style, gone]\nwritable: [\"**\"]\n---\nBuild it.\n"), 0o600)
	reg, err := role.Load(roles)
	if err != nil {
		t.Fatal(err)
	}
	r.Roles = reg
	r.Skills = skill.Library{Dir: t.TempDir()}
	if _, _, err := r.Skills.Import([]byte("---\nname: go-style\ndescription: How we write Go.\n---\nRun gofmt. Wrap errors with %w.\n"), "go-style.md", false, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := r.Run(context.Background(), tk.ID, false)
	if err != nil || got.Status != Completed {
		t.Fatalf("%s %v", got.Status, err)
	}
	own := scripts["claude"].systems[0].Own
	for _, want := range []string{"# Your skills", "## Skill: go-style\n\nHow we write Go.\n\nRun gofmt. Wrap errors with %w.\n"} {
		if !strings.Contains(own, want) {
			t.Errorf("backend_dev's prompt lacks %q:\n%s", want, own)
		}
	}
	if strings.Index(own, "Build it.") > strings.Index(own, "# Your skills") {
		t.Error("skills should follow the role's instructions")
	}
	if s := scripts["gemini"].systems[0]; strings.Contains(s.Own+s.Shared, "go-style") {
		t.Error("the reviewer's role has no skills, so its prompt shouldn't mention them")
	}
	evs, _, _ := r.Store.ReadEvents(tk.ID, 0)
	noticed := false
	for _, e := range evs {
		noticed = noticed || (e.Kind == event.Notice && strings.Contains(e.Text, "the backend_dev role's skill gone was left out"))
	}
	if !noticed {
		t.Error("a missing skill should be noticed")
	}
}
