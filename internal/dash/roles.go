package dash

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/dethmasque/ackn4th/internal/role"
	"github.com/dethmasque/ackn4th/internal/skill"
)

// The roles screen (R): every role, built-in and the user's own, with an
// editor to add or change one and an import from a file or URL. Roles are
// written in the dashboard itself, so no terminal editor is needed.

// Roles configures the roles screen; nil hides it.
type Roles struct {
	// List returns every role, and the user role files that couldn't be
	// read.
	List func() (entries []RoleEntry, invalid []string, err error)
	// Save writes a user role; without overwrite an existing one is
	// refused with role.ErrExists.
	Save func(r *role.Role, overwrite bool) error
	// Import reads a role file from a path or https URL and saves it, like
	// Save. It may be slow, so it runs off the UI.
	Import func(src string, overwrite bool) (*role.Role, error)
	// Remove deletes a user role (an edited built-in reverts).
	Remove func(name string) error
}

// RoleEntry is one role on the roles screen.
type RoleEntry struct {
	Role *role.Role
	// Kind: "built-in", "yours", or "yours, overrides built-in".
	Kind string
}

func (e RoleEntry) custom() bool { return e.Kind != "built-in" }

type rolesView struct {
	entries []RoleEntry
	invalid []string
	idx     int
	err     string
	remove  string // the role d would delete, until d confirms
	edit    *roleEditor
	imp     *roleImport
}

// Role editor fields, in tab order.
const (
	reName = iota
	reTitle
	reSummary
	reExpertise
	reSkills
	reWritable
	rePrompt
	reCancel
	reSave
)

var roleFieldNames = []string{"Name", "Title", "Summary", "Expertise", "Skills", "Writable paths", "Instructions", "Cancel", "Save"}

type roleEditor struct {
	isNew   bool
	fields  [rePrompt + 1]input
	focus   int
	err     string
	replace bool      // ctrl+s again replaces an existing role
	drop    *dropdown // the skills picker, while it is open
	dropRow int       // the skills row's line in the editor, set while drawing
}

// roleLabelW is the width of the editor's field labels.
const roleLabelW = 16

type roleImport struct {
	src     input
	busy    bool
	err     string
	replace bool
}

type roleImportedMsg struct {
	r   *role.Role
	err error
}

// openRoles shows the roles screen (the R key).
func (m *model) openRoles() {
	if m.opt.RoleAdmin == nil {
		return
	}
	m.roles = &rolesView{}
	m.reloadRoles("")
}

// reloadRoles rereads the roles, selecting name if given, and refreshes
// the new-task form's role list.
func (m *model) reloadRoles(name string) {
	v := m.roles
	entries, invalid, err := m.opt.RoleAdmin.List()
	if err != nil {
		v.err = err.Error()
		return
	}
	v.entries, v.invalid = entries, invalid
	if name != "" {
		for i, e := range entries {
			if e.Role.Name == name {
				v.idx = i
			}
		}
	}
	v.idx = min(v.idx, max(0, len(entries)-1))
	// The new-task form offers the same roles.
	m.opt.Roles = m.opt.Roles[:0]
	for _, e := range entries {
		m.opt.Roles = append(m.opt.Roles, Choice{Value: e.Role.Name, Label: e.Role.Name, Note: e.Role.Title})
	}
}

func (v *rolesView) selected() (RoleEntry, bool) {
	if v.idx < len(v.entries) {
		return v.entries[v.idx], true
	}
	return RoleEntry{}, false
}

func newRoleEditor(r *role.Role, isNew bool) *roleEditor {
	e := &roleEditor{isNew: isNew}
	e.fields[reName] = newInput(r.Name)
	e.fields[reTitle] = newInput(r.Title)
	e.fields[reSummary] = newInput(r.Summary)
	e.fields[reExpertise] = newInput(strings.Join(r.Expertise, ", "))
	e.fields[reSkills] = newInput(strings.Join(r.Skills, ", "))
	e.fields[reWritable] = newInput(strings.Join(r.Writable, ", "))
	e.fields[rePrompt] = newInput(r.Prompt)
	e.fields[rePrompt].cur = 0 // instructions are read from the top
	if !isNew {
		e.focus = reTitle // a role's name is what identifies it
	}
	return e
}

func splitList(s string) []string {
	var out []string
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

func (e *roleEditor) role() *role.Role {
	f := func(i int) string { return strings.TrimSpace(e.fields[i].String()) }
	return &role.Role{
		Name: f(reName), Title: f(reTitle), Summary: f(reSummary),
		Expertise: splitList(f(reExpertise)), Skills: splitList(f(reSkills)),
		Writable: splitList(f(reWritable)), Prompt: f(rePrompt),
	}
}

// rolesKey handles keys on the roles screen.
func (m *model) rolesKey(k string) tea.Cmd {
	v := m.roles
	if k == "ctrl+c" {
		return tea.Quit
	}
	if v.edit != nil {
		m.roleEditKey(k)
		return nil
	}
	if v.imp != nil {
		return m.roleImportKey(k)
	}
	if k != "d" {
		v.remove = ""
	}
	switch k {
	case "esc", "q":
		m.roles = nil
	case "up", "k":
		if len(v.entries) > 0 {
			v.idx = (v.idx - 1 + len(v.entries)) % len(v.entries)
		}
	case "down", "j":
		if len(v.entries) > 0 {
			v.idx = (v.idx + 1) % len(v.entries)
		}
	case "a", "n":
		v.err = ""
		v.edit = newRoleEditor(role.Template("new_role"), true)
		v.edit.fields[reName] = newInput("")
	case "e", "enter":
		if e, ok := v.selected(); ok {
			v.err = ""
			v.edit = newRoleEditor(e.Role, false)
		}
	case "i":
		v.err = ""
		v.imp = &roleImport{}
	case "d", "x", "delete":
		e, ok := v.selected()
		switch {
		case !ok:
		case !e.custom():
			v.err = e.Role.Name + " is built in: edit it to make your own version, which you can remove later"
		case v.remove != e.Role.Name:
			v.remove = e.Role.Name
		default:
			v.remove = ""
			if err := m.opt.RoleAdmin.Remove(e.Role.Name); err != nil {
				v.err = err.Error()
				return nil
			}
			v.err = ""
			if e.Kind == "yours" {
				m.say("removed role " + e.Role.Name)
			} else {
				m.say("removed your edit: " + e.Role.Name + " is the built-in again")
			}
			m.reloadRoles(e.Role.Name)
		}
	}
	return nil
}

func (m *model) roleEditKey(k string) {
	v, e := m.roles, m.roles.edit
	if k != "ctrl+s" {
		e.replace = false
	}
	if e.drop != nil {
		m.roleDropKey(k)
		return
	}
	switch k {
	case "esc":
		v.edit = nil
		return
	case "tab", "down":
		if k == "tab" || e.focus != rePrompt {
			e.focus = (e.focus + 1) % (reSave + 1)
			if !e.isNew && e.focus == reName {
				e.focus = reTitle
			}
			return
		}
	case "shift+tab", "up":
		if k == "shift+tab" || e.focus != rePrompt {
			e.focus = (e.focus - 1 + reSave + 1) % (reSave + 1)
			if !e.isNew && e.focus == reName {
				e.focus = reSave
			}
			return
		}
	case "ctrl+s":
		m.saveRole()
		return
	case "enter", "space":
		switch e.focus {
		case reCancel:
			v.edit = nil
			return
		case reSave:
			m.saveRole()
			return
		}
		if k == "enter" && e.focus == reSkills {
			m.openRoleSkills()
			return
		}
		if k == "enter" && e.focus != rePrompt {
			e.focus++
			return
		}
	case "left", "right":
		if e.focus == reCancel || e.focus == reSave {
			e.focus = reCancel + reSave - e.focus
			return
		}
	}
	if e.focus < len(e.fields) && (e.isNew || e.focus != reName) {
		if e.fields[e.focus].edit(k, e.focus == rePrompt) {
			e.err = ""
		}
	}
}

// openRoleSkills shows the skills picker under the editor's skills field:
// the library's skills with the role's ticked, the same list the new-task
// form opens on its skills field.
func (m *model) openRoleSkills() {
	e := m.roles.edit
	d, err := skillsDropdown(m.opt.Skills, skill.SplitNames(e.fields[reSkills].String()))
	if err != nil {
		e.err = err.Error()
		return
	}
	e.drop = d
}

// roleDropKey moves in the skills picker, ticks with space, and takes the
// ticks with enter.
func (m *model) roleDropKey(k string) {
	e := m.roles.edit
	d := e.drop
	switch k {
	case "esc":
		e.drop = nil
	case "up", "k":
		d.idx = (d.idx - 1 + len(d.choices)) % len(d.choices)
	case "down", "j":
		d.idx = (d.idx + 1) % len(d.choices)
	case "pgup":
		d.idx = max(0, d.idx-8)
	case "pgdown":
		d.idx = min(len(d.choices)-1, d.idx+8)
	case "space":
		d.multi[d.idx] = !d.multi[d.idx]
	case "enter", "tab":
		e.fields[reSkills] = newInput(pickSkillsInto(e.fields[reSkills].String(), d))
		e.drop, e.err = nil, ""
	default:
		// Type a letter to jump to the next skill starting with it.
		if r := []rune(k); len(r) == 1 && unicode.IsLetter(r[0]) {
			for n := 1; n <= len(d.choices); n++ {
				i := (d.idx + n) % len(d.choices)
				if strings.HasPrefix(strings.ToLower(d.choices[i].label()), strings.ToLower(k)) {
					d.idx = i
					break
				}
			}
		}
	}
}

func (m *model) saveRole() {
	v, e := m.roles, m.roles.edit
	r := e.role()
	if r.Title == "" && r.Name != "" {
		r.Title = role.Template(r.Name).Title
	}
	if err := role.Validate(r); err != nil {
		e.err = err.Error()
		return
	}
	err := m.opt.RoleAdmin.Save(r, !e.isNew || e.replace)
	if errors.Is(err, role.ErrExists) {
		e.err, e.replace = "you already have a role "+r.Name+": ctrl+s again replaces it", true
		return
	}
	if err != nil {
		e.err = err.Error()
		return
	}
	v.edit = nil
	m.say("saved role " + r.Name + " · it's in the new-task form's role list")
	m.reloadRoles(r.Name)
}

func (m *model) roleImportKey(k string) tea.Cmd {
	v, im := m.roles, m.roles.imp
	if im.busy {
		return nil
	}
	switch k {
	case "esc":
		v.imp = nil
		return nil
	case "enter", "ctrl+s":
		src := strings.TrimSpace(im.src.String())
		if src == "" {
			im.err = "type a file path or an https:// URL"
			return nil
		}
		im.busy, im.err = true, ""
		imp, overwrite := m.opt.RoleAdmin.Import, im.replace
		return func() tea.Msg {
			r, err := imp(src, overwrite)
			return roleImportedMsg{r, err}
		}
	}
	im.replace = false
	if im.src.edit(k, false) {
		im.err = ""
	}
	return nil
}

func (m *model) roleImported(msg roleImportedMsg) {
	if m.roles == nil || m.roles.imp == nil {
		return
	}
	im := m.roles.imp
	im.busy = false
	switch {
	case errors.Is(msg.err, role.ErrExists):
		im.err, im.replace = "you already have a role by that name: enter again replaces it", true
	case msg.err != nil:
		// The source is in the field just above: start with what's wrong.
		im.err = strings.TrimPrefix(msg.err.Error(), strings.TrimSpace(im.src.String())+": ")
	default:
		m.roles.imp = nil
		renamed := ""
		if msg.r.Renamed != "" {
			renamed = " (renamed from " + msg.r.Renamed + ": role names are snake_case)"
		}
		m.say("imported role " + msg.r.Name + renamed + " · read its instructions before using it")
		m.reloadRoles(msg.r.Name)
	}
}

// rolePaste inserts pasted text into the focused field.
func (m *model) rolePaste(s string) {
	v := m.roles
	s = strings.ReplaceAll(s, "\r\n", "\n")
	switch {
	case v.edit != nil && v.edit.focus < len(v.edit.fields) && (v.edit.isNew || v.edit.focus != reName):
		if v.edit.focus != rePrompt {
			s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
		}
		v.edit.fields[v.edit.focus].insert(s)
	case v.imp != nil && !v.imp.busy:
		v.imp.src.insert(strings.TrimSpace(strings.ReplaceAll(cleanText(s), "\n", " ")))
	}
}

// typingRole reports whether a roles-screen text field has focus.
func (v *rolesView) typingRole() (string, bool) {
	switch {
	case v == nil:
	case v.edit != nil && v.edit.focus < len(v.edit.fields):
		return fmt.Sprint("role.", v.edit.focus), true
	case v.imp != nil:
		return "role.import", true
	}
	return "", false
}

func (m *model) drawRoles(lines []string) string {
	v := m.roles
	w := min(104, m.w-6)
	inner := w - 4
	var out []string
	add := func(s ...string) {
		for _, l := range s {
			out = append(out, " "+l)
		}
	}
	title := "ROLES"
	switch {
	case v.edit != nil:
		title = m.drawRoleEditor(add, inner)
	case v.imp != nil:
		title = "IMPORT A ROLE"
		m.drawRoleImport(add, inner)
	default:
		m.drawRoleList(add, inner)
	}
	box := panel(title, "", out, w, len(out)+2, true, bg2)
	for i := range lines[:len(lines)-1] {
		lines[i] = onp(bg0)(fgp(backdropFg)(ansi.Strip(lines[i])))
	}
	h := len(out) + 2
	x, y := (m.w-w-2)/2, max(0, (m.h-1-h-1)/2)
	shadow(lines, x, y, w, h, m.w)
	overlayAt(lines, box, x, y, m.w)
	if e := v.edit; e != nil && e.drop != nil {
		d := e.drop
		d.w = min(inner-roleLabelW, 64)
		field := y + 1 + e.dropRow // the line the skills field is on
		below := m.h - 2 - (field + 1) - 2
		above := field - 2
		rows := min(len(d.choices), 10)
		dy := field + 1
		if below < min(rows, 5) && above > below {
			rows = min(rows, above)
			dy = field - rows - 2
		} else {
			rows = min(rows, max(1, below))
		}
		dx := min(x+2+roleLabelW, m.w-d.w-2)
		block := d.box(rows)
		shadow(lines, dx, dy, d.w, rows+2, m.w)
		overlayAt(lines, block, dx, dy, m.w)
	}
	lines[len(lines)-1] = m.footer()
	return strings.Join(lines, "\n")
}

func (m *model) drawRoleList(add func(...string), inner int) {
	v := m.roles
	add("", pText("Each agent plays a role: its instructions, and the paths it may change."), "")
	rows := max(3, m.h-18)
	top := min(max(0, v.idx-rows/2), max(0, len(v.entries)-rows))
	nameW, kindW := 20, 26
	for i := top; i < min(len(v.entries), top+rows); i++ {
		e := v.entries[i]
		kind := pFaint(fit(e.Kind, kindW))
		if e.custom() {
			kind = pLime(fit(e.Kind, kindW))
		}
		row := pText(bold(fit(e.Role.Name, nameW))) + " " + pDim(fit(e.Role.Title, inner-nameW-kindW-2)) + " " + kind
		if i == v.idx {
			row = onp(mix(bg2, green, 0.22))(fill(row, inner, mix(bg2, green, 0.22)))
		}
		add(row)
	}
	add("")
	if e, ok := v.selected(); ok {
		writes := "read-only"
		if !e.Role.ReadOnly() {
			writes = "writes " + strings.Join(e.Role.Writable, ", ")
		}
		skills := "no skills"
		if len(e.Role.Skills) > 0 {
			skills = "skills " + strings.Join(e.Role.Skills, ", ")
		}
		add(pDim(fit(e.Role.Summary, inner)), pFaint(fit(writes, inner)), pFaint(fit(skills, inner)))
	}
	for _, bad := range v.invalid {
		add(pRed(fit("✗ skipped "+bad, inner)))
	}
	switch {
	case v.remove != "":
		add(pAmber(fit("press d again to delete your role "+v.remove, inner)))
	case v.err != "":
		add(pRed("✗ " + fit(v.err, inner-2)))
	default:
		add("")
	}
	add("", pDim("a adds · e or ⏎ edits · i imports · d removes yours · esc closes"))
}

func (m *model) drawRoleEditor(add func(...string), inner int) string {
	e := m.roles.edit
	// count the editor's own lines, so the picker knows which one the
	// skills field is on
	line, emit := 0, add
	add = func(s ...string) {
		emit(s...)
		line += len(s)
	}
	title := "NEW ROLE"
	if !e.isNew {
		title = "EDIT ROLE " + strings.ToUpper(e.fields[reName].String())
	}
	labelW := roleLabelW
	row := func(i int, hint string) {
		label := bold(pLime(fit(strings.ToUpper(roleFieldNames[i]), labelW)))
		fw := inner - labelW
		if i == reName && !e.isNew {
			add(label + pText(e.fields[i].String()) + pFaint("  (a role's name can't change)"))
			return
		}
		in := e.fields[i]
		if e.focus != i {
			in.cur = 0 // show the start of a long value
		}
		add(label + textField(in, fw, e.focus == i))
		if hint != "" {
			add(strings.Repeat(" ", labelW) + pFaint(fit(hint, fw)))
		}
	}
	add("")
	row(reName, "lower_snake_case, e.g. game_designer; a built-in's name overrides it")
	row(reTitle, "")
	row(reSummary, "")
	row(reExpertise, "labels for people, comma-separated, e.g. Go, API design · agents don't see them")
	e.dropRow = line
	row(reSkills, "skills from your library (ackn4th skills) · ⏎ picks them · every agent with the role follows them")
	row(reWritable, "globs, comma-separated, e.g. src/**, *.md · empty = read-only · ** = everything")
	add("", bold(pLime("INSTRUCTIONS"))+pDim("   what the agent should do and care about · enter adds a line"))
	pw := inner - 2
	prompt := e.fields[rePrompt]
	if e.focus != rePrompt {
		prompt.cur = 0
	}
	plines := editorLines(prompt, pw, e.focus == rePrompt)
	ph := max(3, min(12, m.h-31))
	if len(plines) > ph {
		at := cursorLine(prompt, pw)
		start := min(max(0, at-ph+1), len(plines)-ph)
		plines = plines[start : start+ph]
	}
	for len(plines) < ph {
		plines = append(plines, "")
	}
	edgeC := fgp(edge)
	if e.focus == rePrompt {
		edgeC = fgp(green)
	}
	add(edgeC("╭" + strings.Repeat("─", pw) + "╮"))
	for _, l := range plines {
		add(edgeC("│") + fill(l, pw, bg1) + edgeC("│"))
	}
	add(edgeC("╰" + strings.Repeat("─", pw) + "╯"))
	if e.err != "" {
		add(pRed("✗ " + fit(e.err, inner-2)))
	} else {
		add("")
	}
	cb, sb := button("CANCEL", e.focus == reCancel, bg2, false), button("SAVE", e.focus == reSave, bg2, true)
	pad := strings.Repeat(" ", max(0, inner-width(cb)-width(sb)-2))
	add(pad+cb+"  "+sb, pad+buttonShadow("CANCEL", bg2)+"  "+buttonShadow("SAVE", bg2))
	return title
}

// whereRoles describes the roles screen for the voice.
func (m *model) whereRoles() string {
	v := m.roles
	switch {
	case v.edit != nil:
		e := v.edit
		head := "Edit role " + e.fields[reName].String() + ". "
		if e.isNew {
			head = "New role. "
		}
		if e.err != "" {
			return "Error: " + e.err
		}
		switch e.focus {
		case reCancel, reSave:
			return head + roleFieldNames[e.focus] + ", button. Control s saves."
		}
		val := strings.TrimSpace(e.fields[e.focus].String())
		if val == "" {
			val = "empty"
		}
		return head + roleFieldNames[e.focus] + ", text field: " + val
	case v.imp != nil:
		if v.imp.err != "" {
			return "Error: " + v.imp.err
		}
		return "Import a role. Path or https URL, text field: " + cmpOr(strings.TrimSpace(v.imp.src.String()), "empty") + ". Enter imports."
	}
	if v.remove != "" {
		return "Press d again to delete your role " + v.remove + "."
	}
	if v.err != "" {
		return "Error: " + v.err
	}
	e, ok := v.selected()
	if !ok {
		return "Roles. None."
	}
	return fmt.Sprintf("Roles, %d of %d: %s, %s, %s. %s A adds, E edits, I imports, D removes yours, escape closes.",
		v.idx+1, len(v.entries), e.Role.Name, e.Role.Title, e.Kind, e.Role.Summary)
}

// roleFormatURL is the full reference for role files.
const roleFormatURL = "https://github.com/dethmasque/ackn4th/blob/main/roles/README.md#the-file-format"

// roleFormatExample is a role file, annotated, for the import screen.
var roleFormatExample = []struct{ line, note string }{
	{"---", ""},
	{"name: game_designer", "required · lower_snake_case; kebab-case is converted"},
	{"title: Game Designer", "optional · shown in lists"},
	{"summary: Designs levels.", "optional · one line"},
	{"expertise: [level design]", "optional · labels for people"},
	{"skills: [balance-sheets]", "optional · skills from your library"},
	{`writable: ["design/**"]`, "optional · globs it may change; none = read-only"},
	{"---", ""},
	{"You design the game's levels…", "required · the agent's instructions"},
}

// drawRoleImport draws the import screen. Text wraps rather than being
// cut off: an error is often the only explanation of what went wrong.
func (m *model) drawRoleImport(add func(...string), inner int) {
	im := m.roles.imp
	para := func(style func(string) string, s string) {
		for _, l := range wrap(s, inner) {
			add(style(l))
		}
	}
	add("")
	para(pText, "A role file from a path or an https URL. GitHub file pages work as they are.")
	para(pDim, "An imported role is instructions your agents will follow: read it first.")
	add("", bold(pLime("FROM")), textField(im.src, inner, !im.busy), "")
	switch {
	case im.busy:
		add(pDim(m.spin(spinner) + " importing…"))
	case im.err != "":
		mark := "✗ "
		for _, l := range wrap(im.err, inner-2) {
			add(pRed(mark + l))
			mark = "  "
		}
	default:
		add("")
	}
	// The format, when the screen has room for it: about 14 more lines.
	if m.h >= 34 {
		add("", bold(pLime("FORMAT")))
		col := 0
		for _, e := range roleFormatExample {
			col = max(col, width(e.line))
		}
		for _, e := range roleFormatExample {
			l := pText(e.line)
			if e.note != "" && col+4+width(e.note) <= inner {
				l = pText(fit(e.line, col)) + "   " + pDim(e.note)
			}
			add(l)
		}
		add("")
		para(pDim, "Full reference: "+roleFormatURL+" · or let ackn4th roles add <name> write one to start from.")
	}
	add("", pDim("⏎ imports · esc goes back"))
}
