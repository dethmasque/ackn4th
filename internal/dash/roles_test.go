package dash

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/dethmasque/ackn4th/internal/role"
	"github.com/dethmasque/ackn4th/internal/task"
)

// roleAdmin is the CLI's wiring, on a temporary store.
func roleAdmin(t *testing.T) (*Roles, role.Store) {
	store := role.Store{Dir: t.TempDir()}
	kind := func(r *role.Role) string {
		_, builtin := role.Builtin(r.Name)
		switch {
		case !store.Custom(r.Name):
			return "built-in"
		case builtin:
			return "yours, overrides built-in"
		}
		return "yours"
	}
	return &Roles{
		List: func() ([]RoleEntry, []string, error) {
			reg, err := role.Load(store.Dir)
			if err != nil {
				return nil, nil, err
			}
			var out []RoleEntry
			for _, r := range reg.All() {
				out = append(out, RoleEntry{Role: r, Kind: kind(r)})
			}
			return out, nil, nil
		},
		Save: func(r *role.Role, overwrite bool) error { _, err := store.Save(r, overwrite); return err },
		Import: func(src string, overwrite bool) (*role.Role, error) {
			data, err := role.Fetch(t.Context(), src)
			if err != nil {
				return nil, err
			}
			r, _, err := store.SaveFile(data, src, overwrite)
			return r, err
		},
		Remove: store.Remove,
	}, store
}

func typeText(m *model, s string) {
	for _, r := range s {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func key(m *model, k string) tea.Cmd {
	codes := map[string]tea.Key{
		"tab": {Code: tea.KeyTab}, "enter": {Code: tea.KeyEnter}, "esc": {Code: tea.KeyEscape},
		"down": {Code: tea.KeyDown}, "ctrl+s": {Code: 's', Mod: tea.ModCtrl}, "R": {Code: 'r', Text: "R", Mod: tea.ModShift},
	}
	k2, ok := codes[k]
	if !ok {
		k2 = tea.Key{Code: rune(k[0]), Text: k}
	}
	_, cmd := m.Update(tea.KeyPressMsg(k2))
	return cmd
}

func TestRolesScreen(t *testing.T) {
	var launched []NewTask
	opt := formOptions(task.NewStore(t.TempDir()), &launched)
	admin, store := roleAdmin(t)
	opt.RoleAdmin = admin
	sp := &fakeSpeaker{}
	m := newModel(opt)
	m.speaker = sp
	sizes := [][2]int{{80, 22}, {120, 40}, {200, 60}}
	check := func(want string) {
		t.Helper()
		for _, size := range sizes {
			m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			checkScreen(t, m, size, want)
		}
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	}

	key(m, "R")
	if m.roles == nil || len(m.roles.entries) != 18 {
		t.Fatalf("roles screen: %+v", m.roles)
	}
	check("a adds")
	if !strings.Contains(sp.last(), "Roles, 1 of 18: backend_dev") {
		t.Errorf("voice: %q", sp.last())
	}

	// Add one in the editor.
	key(m, "a")
	check("NEW ROLE")
	typeText(m, "game_designer")
	key(m, "tab")
	typeText(m, "Game Designer")
	key(m, "tab")
	key(m, "tab")
	typeText(m, "level design, balancing")
	if !strings.Contains(sp.last(), "Expertise, text field") {
		t.Errorf("voice: %q", sp.last())
	}
	key(m, "tab")
	typeText(m, "Level Design") // a label in the skills field is refused
	key(m, "ctrl+s")
	if m.roles.edit == nil || !strings.Contains(m.roles.edit.err, "isn't a skill name") {
		t.Fatalf("a label as a skill: %+v", m.roles.edit)
	}
	m.roles.edit.fields[reSkills] = newInput("")
	m.roles.edit.focus = reSkills
	key(m, "tab")
	m.roles.edit.fields[reWritable] = newInput("")
	typeText(m, "design/**")
	key(m, "tab")
	m.roles.edit.fields[rePrompt] = newInput("")
	m.Update(tea.PasteMsg{Content: "You design the game.\nKeep it fun."})
	check("INSTRUCTIONS")
	key(m, "ctrl+s")
	if m.roles.edit != nil {
		t.Fatalf("not saved: %s", m.roles.edit.err)
	}
	reg, _ := role.Load(store.Dir)
	r, err := reg.Get("game_designer")
	if err != nil || r.Prompt != "You design the game.\nKeep it fun." || !slices.Equal(r.Expertise, []string{"level design", "balancing"}) || len(r.Skills) != 0 || !slices.Equal(r.Writable, []string{"design/**"}) {
		t.Fatalf("saved %+v, %v", r, err)
	}
	if !slices.ContainsFunc(m.opt.Roles, func(c Choice) bool { return c.Value == "game_designer" }) {
		t.Error("the new-task form should offer the new role")
	}

	// Adding it again asks before replacing.
	key(m, "a")
	typeText(m, "game_designer")
	m.roles.edit.fields[rePrompt] = newInput("Other.")
	key(m, "ctrl+s")
	if m.roles.edit == nil || !m.roles.edit.replace {
		t.Fatal("an existing role should need a second ctrl+s")
	}
	key(m, "esc")

	// Editing a built-in makes an override; removing it reverts.
	m.roles.idx = slices.IndexFunc(m.roles.entries, func(e RoleEntry) bool { return e.Role.Name == "code_reviewer" })
	key(m, "e")
	if m.roles.edit.focus != reTitle {
		t.Error("editing starts past the locked name")
	}
	m.roles.edit.fields[rePrompt] = newInput("Review harder.")
	key(m, "ctrl+s")
	e, _ := m.roles.selected()
	if e.Role.Name != "code_reviewer" || e.Kind != "yours, overrides built-in" {
		t.Fatalf("after edit: %+v", e)
	}
	key(m, "d")
	check("press d again")
	key(m, "d")
	if e, _ := m.roles.selected(); e.Kind != "built-in" || store.Custom("code_reviewer") {
		t.Error("removing the override should restore the built-in")
	}
	key(m, "d")
	if !strings.Contains(m.roles.err, "built in") {
		t.Errorf("removing a built-in: %q", m.roles.err)
	}

	// Import from a file.
	src := filepath.Join(t.TempDir(), "lore.md")
	os.WriteFile(src, []byte("---\nname: lore_writer\n---\nWrite the lore.\n"), 0o600)
	key(m, "i")
	check("IMPORT A ROLE")
	typeText(m, src)
	cmd := key(m, "enter")
	m.Update(cmd())
	if m.roles.imp != nil || !store.Custom("lore_writer") {
		t.Fatalf("import: %+v", m.roles.imp)
	}
	key(m, "i")
	typeText(m, src)
	m.Update(key(m, "enter")())
	if m.roles.imp == nil || !m.roles.imp.replace {
		t.Fatal("importing an existing role should ask to replace")
	}
	key(m, "esc")
	key(m, "esc")
	if m.roles != nil {
		t.Error("esc should close the screen")
	}
}

// The import screen wraps a long error instead of cutting it off, and
// shows the file format when there's room.
func TestRoleImportErrorWraps(t *testing.T) {
	var launched []NewTask
	opt := formOptions(task.NewStore(t.TempDir()), &launched)
	opt.RoleAdmin, _ = roleAdmin(t)
	m := newModel(opt)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	src := filepath.Join(t.TempDir(), "a-rather-long-directory-name", "code-reviewer.md")
	os.MkdirAll(filepath.Dir(src), 0o700)
	os.WriteFile(src, []byte("---\nname: Code-Reviewer\ndescription: Reviews code.\n---\nReview it.\n"), 0o600)
	key(m, "R")
	key(m, "i")
	typeText(m, src)
	m.Update(key(m, "enter")())
	if m.roles.imp == nil || !strings.Contains(m.roles.imp.err, "try name: code_reviewer") {
		t.Fatalf("error: %+v", m.roles.imp)
	}
	for _, size := range [][2]int{{80, 22}, {120, 40}, {200, 60}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		checkScreen(t, m, size, "")
		flat := strings.Join(strings.Fields(ansi.Strip(m.render())), " ")
		if !strings.Contains(flat, "try name: code_reviewer") {
			t.Errorf("%v: the end of the error is cut off:\n%s", size, ansi.Strip(m.render()))
		}
		if format := strings.Contains(flat, "FORMAT"); format != (size[1] >= 34) {
			t.Errorf("%v: format shown = %v", size, format)
		}
		if size[0] == 120 {
			t.Log("\n" + ansi.Strip(m.render()))
		}
	}
}

// The role editor's skills field opens the same picker the new-task form
// does: space ticks, enter keeps what's ticked, esc changes nothing, and a
// name the library lacks is listed so it can come off.
func TestRoleEditorPicksSkills(t *testing.T) {
	var launched []NewTask
	opt := formOptions(task.NewStore(t.TempDir()), &launched)
	var store role.Store
	opt.RoleAdmin, store = roleAdmin(t)
	opt.Skills = func() []Choice {
		return []Choice{{Value: "go-style", Note: "How we write Go"}, {Value: "owasp-audit", Note: "OWASP Top 10"}}
	}
	m := newModel(opt)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	pressKeys := func(keys ...string) {
		for _, k := range keys {
			var km tea.KeyPressMsg
			switch k {
			case "enter":
				km = tea.KeyPressMsg{Code: tea.KeyEnter}
			case "space":
				km = tea.KeyPressMsg{Code: ' ', Text: " "}
			case "down":
				km = tea.KeyPressMsg{Code: tea.KeyDown}
			case "esc":
				km = tea.KeyPressMsg{Code: tea.KeyEscape}
			default:
				km = tea.KeyPressMsg{Code: rune(k[0]), Text: k}
			}
			m.Update(km)
		}
	}
	key(m, "R")
	m.roles.idx = slices.IndexFunc(m.roles.entries, func(e RoleEntry) bool { return e.Role.Name == "backend_dev" })
	key(m, "e")
	e := m.roles.edit
	if e == nil {
		t.Fatal("no editor")
	}
	e.fields[reSkills] = newInput("gone, go-style")
	e.focus = reSkills
	pressKeys("enter")
	if e.skills.drop == nil || len(e.skills.drop.choices) != 3 {
		t.Fatalf("enter should open the picker with the library and the missing skill: %+v", e.skills.drop)
	}
	checkScreen(t, m, [2]int{120, 40}, "OWASP Top 10")
	checkScreen(t, m, [2]int{120, 40}, "not in your library")
	checkScreen(t, m, [2]int{120, 40}, "space picks")
	pressKeys("esc")
	if e.skills.drop != nil || e.fields[reSkills].String() != "gone, go-style" {
		t.Fatalf("esc should change nothing: %q", e.fields[reSkills].String())
	}
	// detach go-style, attach owasp-audit, detach gone
	pressKeys("enter", "space", "down", "space", "down", "space", "enter")
	if e.skills.drop != nil || e.fields[reSkills].String() != "owasp-audit" {
		t.Fatalf("skills = %q", e.fields[reSkills].String())
	}
	pressKeys("enter", "space", "enter") // attach go-style again, after the one kept
	if got := e.fields[reSkills].String(); got != "owasp-audit, go-style" {
		t.Fatalf("skills = %q", got)
	}
	key(m, "ctrl+s")
	if m.roles.edit != nil {
		t.Fatalf("not saved: %s", m.roles.edit.err)
	}
	reg, _ := role.Load(store.Dir)
	r, err := reg.Get("backend_dev")
	if err != nil || !slices.Equal(r.Skills, []string{"owasp-audit", "go-style"}) {
		t.Fatalf("saved %+v, %v", r, err)
	}

	// An empty skills field names the library, the way the new-task
	// form's does, so the editor says what enter would offer.
	m.opt.Skills = func() []Choice { return []Choice{{Value: "go-style", Note: "How we write Go"}} }
	key(m, "e")
	m.roles.edit.fields[reSkills] = newInput("")
	m.roles.edit.focus = reName
	checkScreen(t, m, [2]int{120, 40}, "picks from your library: go-style")

	// With nothing to pick it says so instead of opening.
	m.opt.Skills = func() []Choice { return nil }
	key(m, "e")
	m.roles.edit.fields[reSkills] = newInput("")
	m.roles.edit.focus = reSkills
	pressKeys("enter")
	if m.roles.edit.skills.drop != nil || !strings.Contains(m.roles.edit.err, "library is empty") {
		t.Errorf("an empty library: drop %v, err %q", m.roles.edit.skills.drop != nil, m.roles.edit.err)
	}
}
