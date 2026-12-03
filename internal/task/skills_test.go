package task

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dethmasque/ackn4th/internal/event"
	"github.com/dethmasque/ackn4th/internal/fetch"
	"github.com/dethmasque/ackn4th/internal/provider"
	"github.com/dethmasque/ackn4th/internal/role"
	"github.com/dethmasque/ackn4th/internal/skill"
	"github.com/dethmasque/ackn4th/internal/tools"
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
	if _, _, err := r.Skills.Import(skill.Source{Data: []byte("---\nname: go-style\ndescription: How we write Go.\n---\nRun gofmt. Wrap errors with %w.\n"), From: "go-style.md"}, false, time.Now()); err != nil {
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

// A task's skills reach every agent's system prompt, after its role's own
// and once each; one missing from the library is noticed once.
func TestTaskSkills(t *testing.T) {
	var claudeIn, geminiIn []string
	scripts := map[string]*script{
		"claude": {name: "claude", inputs: &claudeIn, replies: done("built")},
		"gemini": {name: "gemini", inputs: &geminiIn, replies: done("reviewed")},
	}
	r, tk := setup(t, scripts,
		AgentSpec{Role: "backend_dev", Provider: "claude"},
		AgentSpec{Role: "code_reviewer", Provider: "gemini"})
	roles := t.TempDir()
	os.WriteFile(filepath.Join(roles, "backend_dev.md"), []byte("---\nname: backend_dev\nskills: [go-style]\nwritable: [\"**\"]\n---\nBuild it.\n"), 0o600)
	os.WriteFile(filepath.Join(roles, "code_reviewer.md"), []byte("---\nname: code_reviewer\n---\nReview it.\n"), 0o600)
	reg, err := role.Load(roles)
	if err != nil {
		t.Fatal(err)
	}
	r.Roles = reg
	r.Skills = skill.Library{Dir: t.TempDir()}
	for _, src := range []string{
		"---\nname: go-style\n---\nRun gofmt.\n",
		"---\nname: owasp-audit\n---\nCheck the OWASP Top 10.\n",
	} {
		if _, _, err := r.Skills.Import(skill.Source{Data: []byte(src), From: "skill.md"}, false, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	tk.Skills = []string{"owasp-audit", "go-style", "gone"}
	if err := r.Store.Save(tk); err != nil {
		t.Fatal(err)
	}
	got, err := r.Run(context.Background(), tk.ID, false)
	if err != nil || got.Status != Completed {
		t.Fatalf("%s %v", got.Status, err)
	}
	dev := scripts["claude"].systems[0].Own
	if strings.Count(dev, "## Skill: go-style") != 1 {
		t.Errorf("go-style is the role's and the task's, so it should be there once:\n%s", dev)
	}
	if i, j := strings.Index(dev, "## Skill: go-style"), strings.Index(dev, "## Skill: owasp-audit"); i < 0 || j < i {
		t.Errorf("the role's skills should come before the task's:\n%s", dev)
	}
	rev := scripts["gemini"].systems[0].Own
	for _, want := range []string{"## Skill: owasp-audit", "## Skill: go-style"} {
		if !strings.Contains(rev, want) {
			t.Errorf("the reviewer's prompt lacks the task's %q:\n%s", want, rev)
		}
	}
	evs, _, _ := r.Store.ReadEvents(tk.ID, 0)
	noticed := 0
	for _, e := range evs {
		if e.Kind == event.Notice && strings.Contains(e.Text, "the task's skill gone was left out") {
			noticed++
		}
	}
	if noticed != 1 {
		t.Errorf("a missing task skill should be noticed once, got %d", noticed)
	}
}

// A skill's files are copied into its agents' scratch directories at each
// start, named in their prompts, and readable with read_skill_file, which
// every agent's tool list then has.
func TestSkillFiles(t *testing.T) {
	scripts := map[string]*script{
		"claude": {name: "claude", replies: done("built")},
		"gemini": {name: "gemini", replies: done("reviewed")},
	}
	r, tk := setup(t, scripts,
		AgentSpec{Role: "backend_dev", Provider: "claude"},
		AgentSpec{Role: "code_reviewer", Provider: "gemini"})
	r.Skills = skill.Library{Dir: t.TempDir()}
	files := []fetch.File{{Path: "scripts/scan.sh", Data: []byte("echo scanned"), Exec: true}, {Path: "references/cvss.md", Data: []byte("CVSS 4.0")}}
	if _, _, err := r.Skills.Import(skill.Source{Data: []byte("Run scripts/scan.sh."), Files: files, From: "x", Name: "vuln-scan"}, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	tk.Agents[0].Role = "backend_dev"
	tk.Skills = nil
	r.Store.Save(tk)
	roles := t.TempDir()
	os.WriteFile(filepath.Join(roles, "backend_dev.md"), []byte("---\nname: backend_dev\nskills: [vuln-scan]\nwritable: [\"**\"]\n---\nBuild it.\n"), 0o600)
	reg, err := role.Load(roles)
	if err != nil {
		t.Fatal(err)
	}
	r.Roles = reg
	// A stale copy from an earlier run is replaced.
	stale := filepath.Join(r.Store.ScratchPath(tk.ID, 0), "skills", "gone", "x")
	os.MkdirAll(filepath.Dir(stale), 0o700)
	os.WriteFile(stale, []byte("x"), 0o600)

	rn, err := r.setup(tk)
	if err != nil {
		t.Fatal(err)
	}
	defer rn.close()
	dir := filepath.Join(r.Store.ScratchPath(tk.ID, 0), "skills")
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if data, err := os.ReadFile(filepath.Join(dir, "vuln-scan", "scripts", "scan.sh")); err != nil || string(data) != "echo scanned" {
		t.Errorf("copy: %q %v", data, err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("the earlier run's copy should be gone")
	}
	own := rn.systems[0].Own
	for _, want := range []string{filepath.Join(dir, "vuln-scan") + " (read-only)", "read_skill_file, path vuln-scan/<file>", "- references/cvss.md\n- scripts/scan.sh\n"} {
		if !strings.Contains(own, want) {
			t.Errorf("prompt lacks %q:\n%s", want, own)
		}
	}
	if strings.Contains(rn.systems[1].Own, "read_skill_file") {
		t.Error("the reviewer has no skill files")
	}
	has := false
	for _, s := range rn.tools {
		has = has || s.Name == tools.ReadSkillFile
	}
	if !has {
		t.Error("read_skill_file should be in the shared tool list")
	}
	call := func(n int, path string) tools.Result {
		in, _ := json.Marshal(map[string]string{"path": path})
		return rn.agents[n].Exec.Run(context.Background(), provider.ToolCall{Name: tools.ReadSkillFile, Input: in})
	}
	if res := call(0, "vuln-scan/references/cvss.md"); res.IsError || strings.TrimSpace(res.Content) != "CVSS 4.0" {
		t.Errorf("read: %+v", res)
	}
	if res := call(0, "vuln-scan"); res.IsError || !strings.Contains(res.Content, "vuln-scan/scripts/scan.sh") {
		t.Errorf("list: %+v", res)
	}
	for _, bad := range []string{"../../task.json", "/etc/passwd", "vuln-scan/nope"} {
		if res := call(0, bad); !res.IsError {
			t.Errorf("%s should fail: %+v", bad, res)
		}
	}
	if res := call(1, "vuln-scan/references/cvss.md"); !res.IsError || !strings.Contains(res.Content, "none of your skills") {
		t.Errorf("the reviewer: %+v", res)
	}
}

// A task notes which commit its workspace was on at each start.
func TestOrigin(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	var in []string
	scripts := map[string]*script{"claude": {name: "claude", inputs: &in, replies: done("built")}}
	r, tk := setup(t, scripts, AgentSpec{Role: "backend_dev", Provider: "claude"})
	if tk.Origin() != "" {
		t.Fatal("no commit yet")
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-q", "--allow-empty", "-m", "init"}} {
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = tk.Workspace
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	os.WriteFile(filepath.Join(tk.Workspace, "new.txt"), []byte("x"), 0o600)
	if _, err := r.Run(context.Background(), tk.ID, false); err != nil {
		t.Fatal(err)
	}
	got, err := r.Store.Load(tk.ID)
	if err != nil || len(got.Commit) != 40 || got.Uncommitted < 1 || !strings.HasPrefix(got.Origin(), "commit "+got.Commit[:12]+", ") {
		t.Errorf("%q %d %q %v", got.Commit, got.Uncommitted, got.Origin(), err)
	}
}
