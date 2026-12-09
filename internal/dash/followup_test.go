package dash

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/dethmasque/ackn4th/internal/task"
)

type followUpCall struct {
	id, prompt string
	team       []NewAgent
	skills     []string
}

func followUpModel(t *testing.T) (*model, *[]followUpCall) {
	var launched []NewTask
	var got []followUpCall
	opt := formOptions(fixture(t), &launched)
	opt.FollowUp = func(tk *task.Task, prompt string, team []NewAgent, skills []string) error {
		got = append(got, followUpCall{tk.ID, prompt, team, skills})
		return nil
	}
	return newModel(opt), &got
}

func TestFollowUpDialog(t *testing.T) {
	m, got := followUpModel(t)
	for _, size := range [][2]int{{80, 22}, {160, 50}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m.tasks[0].Status = task.Running
		m.Update(keyMsg("a"))
		if m.form != nil || !strings.Contains(m.flash, "still running") {
			t.Fatalf("a running task can't take a follow-up: %q", m.flash)
		}
		m.tasks[0].Status = task.Completed
		m.Update(keyMsg("a"))
		if m.form == nil || m.form.team == nil {
			t.Fatal("a should open the follow-up form")
		}
		m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		if m.form == nil || len(*got) != 0 || !strings.Contains(m.form.err, "next") {
			t.Fatalf("an empty follow-up shouldn't run: %q", m.form.err)
		}
		m.Update(tea.PasteMsg{Content: "Also document DELETE"})
		m.Update(keyMsg("!"))
		checkScreen(t, m, size, "FOLLOW-UP")
		checkScreen(t, m, size, "RUN IT")
		_, cmd := m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		if cmd == nil {
			t.Fatal("ctrl+s should run the follow-up")
		}
		m.Update(cmd())
		if m.form != nil || len(*got) != 1 || (*got)[0].id != "k3f9qz" || (*got)[0].prompt != "Also document DELETE!" || (*got)[0].team != nil {
			t.Fatalf("got %+v", *got)
		}
		if !strings.Contains(m.flash, "follow-up started") {
			t.Errorf("flash %q", m.flash)
		}
		m.Update(keyMsg("a"))
		m.Update(keyMsg("esc"))
		if m.form != nil || len(*got) != 1 {
			t.Error("esc should cancel")
		}
		*got = nil
	}
}

// A follow-up can give its agents other roles, models and efforts, but
// not other providers, and agents can't be added or removed.
func TestFollowUpChangesTheTeam(t *testing.T) {
	m, got := followUpModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.tasks[0].Status = task.Completed
	m.Update(keyMsg("a"))
	f := m.form
	n := len(f.agents)
	if n != len(m.tasks[0].Agents) || n < 2 {
		t.Fatalf("the form should list the task's %d agents: %d", len(m.tasks[0].Agents), n)
	}
	for _, x := range f.fields() {
		if x.kind == "provider" || x.kind == "remove" || x.kind == "add" || x.kind == "name" || x.kind == "workspace" {
			t.Errorf("a follow-up shouldn't offer %v", x)
		}
	}
	f.focusOn(field{"role", 0})
	press(m, "x", "ctrl+n")
	if len(f.agents) != n {
		t.Error("agents can't be removed or added in a follow-up")
	}
	press(m, "enter", "down", "enter") // the role list: the next role
	newRole := f.agents[0].role
	f.focusOn(field{"effort", 1})
	press(m, "enter", "down", "enter")
	if newRole == m.tasks[0].Agents[0].Role || f.agents[1].effort == m.tasks[0].Agents[1].Effort {
		t.Fatalf("role %q effort %q unchanged", newRole, f.agents[1].effort)
	}
	f.prompt = newInput("Now review it")
	_, cmd := m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	m.Update(cmd())
	if len(*got) != 1 || len((*got)[0].team) != n {
		t.Fatalf("got %+v", *got)
	}
	team := (*got)[0].team
	if team[0].Role != newRole || team[1].Effort != f.agents[1].effort || team[0].Provider != m.tasks[0].Agents[0].Provider {
		t.Errorf("team %+v", team)
	}
}

// A follow-up shows the task's skills, and can change them.
func TestFollowUpChangesSkills(t *testing.T) {
	m, got := followUpModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.tasks[0].Status = task.Completed
	m.tasks[0].Skills = []string{"go-style"}
	m.Update(keyMsg("a"))
	f := m.form
	if f.skills.String() != "go-style" {
		t.Fatalf("the form should start with the task's skills: %q", f.skills.String())
	}
	checkScreen(t, m, [2]int{120, 40}, "SKILLS")
	f.focusOn(field{kind: "skills"})
	m.Update(tea.PasteMsg{Content: ", owasp-audit"})
	f.prompt = newInput("Audit it")
	_, cmd := m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	m.Update(cmd())
	if len(*got) != 1 || strings.Join((*got)[0].skills, " ") != "go-style owasp-audit" || (*got)[0].team != nil {
		t.Fatalf("got %+v", *got)
	}
}

// The follow-up's skills picker attaches and detaches the task's skills:
// space ticks, enter keeps what's ticked, esc changes nothing. A skill the
// library lacks is listed, so it can come off.
func TestFollowUpPicksSkills(t *testing.T) {
	m, got := followUpModel(t)
	m.opt.Skills = func() []Choice {
		return []Choice{{Value: "go-style", Note: "How we write Go"}, {Value: "owasp-audit", Note: "OWASP Top 10"}}
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.tasks[0].Status = task.Completed
	m.tasks[0].Skills = []string{"gone", "go-style"}
	m.Update(keyMsg("a"))
	f := m.form
	f.focusOn(field{kind: "skills"})
	press(m, "enter")
	d := f.skillPicker().drop
	if d == nil || len(d.choices) != 3 {
		t.Fatalf("enter should open the picker with the library and the missing skill: %+v", d)
	}
	checkScreen(t, m, [2]int{120, 40}, "OWASP Top 10")
	checkScreen(t, m, [2]int{120, 40}, "not in your library")
	press(m, "esc")
	if f.skillPicker().drop != nil || f.skills.String() != "gone, go-style" {
		t.Fatalf("esc should change nothing: %q", f.skills.String())
	}
	press(m, "enter", "space", "down", "space", "down", "space", "enter") // detach go-style, attach owasp-audit, detach gone
	if f.skillPicker().drop != nil || f.skills.String() != "owasp-audit" {
		t.Fatalf("skills = %q", f.skills.String())
	}
	press(m, "enter", "space", "enter") // attach go-style again: after the ones kept
	if f.skills.String() != "owasp-audit, go-style" {
		t.Fatalf("skills = %q", f.skills.String())
	}
	f.prompt = newInput("Audit it")
	_, cmd := m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	m.Update(cmd())
	if len(*got) != 1 || strings.Join((*got)[0].skills, " ") != "owasp-audit go-style" {
		t.Fatalf("got %+v", *got)
	}

	// With nothing to pick, it says so instead of opening.
	m.opt.Skills = func() []Choice { return nil }
	m.tasks[0].Status, m.tasks[0].Skills = task.Completed, nil
	m.Update(keyMsg("a"))
	if m.form == nil {
		t.Fatalf("the follow-up form didn't open: %q", m.flash)
	}
	m.form.focusOn(field{kind: "skills"})
	press(m, "enter")
	if m.form.drop != nil || !strings.Contains(m.form.err, "library is empty") {
		t.Errorf("an empty library: drop %v, err %q", m.form.drop != nil, m.form.err)
	}
}

// A skill the library lacks is caught while the form is open, unless
// the task already had it: a skill removed since mustn't block follow-ups.
func TestFollowUpUnknownSkill(t *testing.T) {
	m, got := followUpModel(t)
	m.opt.Skills = func() []Choice { return []Choice{{Value: "go-style"}} }
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.tasks[0].Status = task.Completed
	m.tasks[0].Skills = []string{"gone"}
	m.Update(keyMsg("a"))
	f := m.form
	f.prompt = newInput("More")
	f.skills = newInput("gone, test")
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if m.form == nil || len(*got) != 0 || !strings.Contains(f.err, `no skill "test"`) || f.current().kind != "skills" {
		t.Fatalf("form open %v, err %q, focus %v, got %+v", m.form != nil, f.err, f.current(), *got)
	}
	f.skills = newInput("gone, go-style")
	_, cmd := m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatalf("the task's own skill shouldn't block it: %q", f.err)
	}
	m.Update(cmd())
	if len(*got) != 1 || strings.Join((*got)[0].skills, " ") != "gone go-style" {
		t.Fatalf("got %+v", *got)
	}
}

type messageCall struct{ id, to, text string }

// `a` on a running task messages its team, without stopping it.
func TestMessageDialog(t *testing.T) {
	var launched []NewTask
	var sent []messageCall
	opt := formOptions(fixture(t), &launched)
	opt.FollowUp = func(*task.Task, string, []NewAgent, []string) error { return nil }
	opt.Message = func(tk *task.Task, to, text string) error {
		sent = append(sent, messageCall{tk.ID, to, text})
		return nil
	}
	m := newModel(opt)
	for _, size := range [][2]int{{80, 22}, {160, 50}} {
		sent = nil
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m.tasks[0].Status = task.Running
		m.Update(keyMsg("a"))
		if m.form == nil || !m.form.message {
			t.Fatal("a on a running task should open the message form")
		}
		checkScreen(t, m, size, "MESSAGE THE TEAM")
		checkScreen(t, m, size, "SEND")
		m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		if len(sent) != 0 || !strings.Contains(m.form.err, "write the message") {
			t.Fatalf("an empty message shouldn't send: %q", m.form.err)
		}
		m.Update(tea.PasteMsg{Content: "@nobody hi"})
		m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		if len(sent) != 0 || !strings.Contains(m.form.err, `no "nobody" agent`) {
			t.Fatalf("an unknown @role shouldn't send: %q", m.form.err)
		}
		m.form.prompt = newInput("@" + m.tasks[0].Agents[0].Role + " Use the existing logger")
		_, cmd := m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		if cmd == nil {
			t.Fatal("ctrl+s should send")
		}
		m.Update(cmd())
		want := messageCall{"k3f9qz", m.tasks[0].Agents[0].Role, "Use the existing logger"}
		if m.form != nil || len(sent) != 1 || sent[0] != want {
			t.Fatalf("sent %+v, want %+v", sent, want)
		}
		if !strings.Contains(m.flash, "keeps running") {
			t.Errorf("flash %q", m.flash)
		}
		m.Update(keyMsg("a"))
		m.form.prompt = newInput("Everyone: stop touching main.go")
		_, cmd = m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		m.Update(cmd())
		if len(sent) != 2 || sent[1].to != "all" {
			t.Fatalf("without @ it goes to everyone: %+v", sent)
		}
	}
}
