package dash

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/dethmasque/ackn4th/internal/skill"
)

// skillsField is a skills input with the library picker that hangs under
// it, so a screen opens the same list, takes the same keys and draws the
// same hint wherever skills are edited instead of keeping its own copy.
type skillsField struct {
	in      *input    // the comma-separated skills, owned by the screen
	drop    *dropdown // the picker, while it is open
	dropRow int       // the field's line, set while drawing, for the picker
}

// open builds the picker from the library and the skills the field already
// holds. The library is read here rather than kept, so a screen that swaps
// its skill source is honoured.
func (s *skillsField) open(lib func() []Choice) error {
	d, err := skillsDropdown(lib, skill.SplitNames(s.in.String()))
	if err != nil {
		return err
	}
	s.drop = d
	return nil
}

// key handles the picker's keys and reports whether it took the key: esc
// closes it and changes nothing, space ticks, enter keeps the ticks.
func (s *skillsField) key(k string) bool {
	d := s.drop
	if d == nil {
		return false
	}
	switch k {
	case "esc":
		s.drop = nil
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
		*s.in = newInput(pickSkillsInto(s.in.String(), d))
		s.drop = nil
	default:
		// Type a letter to jump to the next choice starting with it.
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
	return true
}

// field draws the input, or the hint naming the library when the field is
// empty and nobody is typing in it, so both screens say what enter offers.
func (s *skillsField) field(lib func() []Choice, w int, focused bool) string {
	if s.in.String() == "" && !focused {
		return onp(bg3)(fill(" "+pFaint(ansi.Truncate(skillsHint(lib), w-2, "…")), w, bg3))
	}
	return textField(*s.in, w, focused)
}
