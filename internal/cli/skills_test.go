package cli

import (
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dethmasque/ackn4th/internal/config"
	"github.com/dethmasque/ackn4th/internal/task"
	"github.com/dethmasque/ackn4th/internal/ui"
)

// skillsApp is an app in a throwaway home whose library has go-style.
func skillsApp(t *testing.T) *app {
	t.Setenv("ACKN4TH_HOME", t.TempDir())
	lib, err := skillLibrary()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := lib.Import([]byte("---\nname: go-style\n---\nRun gofmt.\n"), "go-style.md", false, time.Now()); err != nil {
		t.Fatal(err)
	}
	return &app{cfg: config.Default(), term: ui.NewTerm(io.Discard, false), store: task.NewStore(t.TempDir())}
}

// --skills takes names in any list shape, each once, and only from the
// library.
func TestTaskSkillsFlag(t *testing.T) {
	skillsApp(t)
	got, err := taskSkills([]string{"go-style", `["go-style"]`})
	if err != nil || !slices.Equal(got, []string{"go-style"}) {
		t.Fatalf("got %v, %v", got, err)
	}
	if got, err := taskSkills(nil); err != nil || got != nil {
		t.Errorf("no skills: %v, %v", got, err)
	}
	if _, err := taskSkills([]string{"go-style,nope"}); err == nil || !strings.Contains(err.Error(), `no skill "nope"`) {
		t.Errorf("a skill not in the library should fail: %v", err)
	}
	if _, err := taskSkills([]string{"Go_Style"}); err == nil {
		t.Error("a name that isn't kebab-case should fail")
	}
	// A task's own skills pass, in the library or not: runs leave out a
	// missing one, so it mustn't block a follow-up.
	if got, err := taskSkills([]string{"gone,go-style"}, "gone"); err != nil || !slices.Equal(got, []string{"gone", "go-style"}) {
		t.Errorf("a skill the task had: %v, %v", got, err)
	}
}

// skills attach --task gives a task a skill, once; detach takes it off;
// a running task is refused.
func TestSetTaskSkill(t *testing.T) {
	a := skillsApp(t)
	tk := &task.Task{ID: task.NewID(), Prompt: "p", Workspace: t.TempDir(), Status: task.Completed, Agents: []task.AgentSpec{{Role: "backend_dev", Provider: "claude"}}}
	if err := a.store.Create(tk); err != nil {
		t.Fatal(err)
	}
	load := func() *task.Task {
		got, err := a.store.Load(tk.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	for range 2 {
		if err := a.setTaskSkill(load(), "go-style", true); err != nil {
			t.Fatal(err)
		}
	}
	if got := load().Skills; !slices.Equal(got, []string{"go-style"}) {
		t.Fatalf("attached twice: %v", got)
	}
	if err := a.setTaskSkill(load(), "go-style", false); err != nil || len(load().Skills) != 0 {
		t.Fatalf("detach: %v %v", load().Skills, err)
	}

	release, err := a.store.Lock(tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if locked, err := a.store.Locked(tk.ID); err != nil || !locked {
		t.Skip("no run lock on this platform")
	}
	running := load()
	running.Status = task.Running
	if err := a.setTaskSkill(running, "go-style", true); err == nil || !strings.Contains(err.Error(), "stop it first") {
		t.Errorf("a running task should be refused: %v", err)
	}
	if len(load().Skills) != 0 {
		t.Error("a refused attach shouldn't save")
	}
}
