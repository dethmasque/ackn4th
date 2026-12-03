package cli

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/dethmasque/ackn4th/internal/gitcmd"
	"github.com/dethmasque/ackn4th/internal/onboard"
	"github.com/dethmasque/ackn4th/internal/ui"
)

// Reviews: before agents get text they'll follow or code they may run
// from someone else (a skill, a cloned repository), show the person what
// it is and ask.

// review shows lines in a box titled title and, when ask is set, asks
// question before going on, unless yes (a --force or --yes) answered it.
// Without a terminal, refuse is the error: it should say which flag
// answers yes.
func (a *app) review(title string, lines []string, ask bool, question string, refuse error, yes bool) error {
	a.term.Box(title, lines)
	if !ask || yes {
		return nil
	}
	return a.confirm(refuse, question)
}

// fingerprint renders a content fingerprint and a commit, short.
func (a *app) fingerprint(digest, commit string) string {
	t := a.term
	s := t.Gray(strings.TrimPrefix(digest, "sha256:")[:min(16, len(strings.TrimPrefix(digest, "sha256:")))])
	if commit != "" {
		s += t.Gray(" · commit ") + gitcmd.Short(commit)
	}
	return s
}

// diffLines renders old → new as a colored unified diff, whole: a review
// that cut it short would hide what's approved. A new file (old empty)
// is shown as it is. Text is shown with control characters made visible,
// so it can't rewrite the screen it's reviewed on.
func (a *app) diffLines(old, new []byte) []string {
	t := a.term
	if !utf8.Valid(old) || !utf8.Valid(new) {
		return []string{t.Gray(fmt.Sprintf("    binary, %d bytes", len(new)))}
	}
	split := func(s string) []string { return strings.Split(strings.TrimRight(s, "\n"), "\n") }
	var out []string
	if len(old) == 0 {
		for _, l := range split(string(new)) {
			out = append(out, "    "+ui.Printable(l))
		}
		return out
	}
	body, _, _, ok := onboard.Unified(string(old), string(new), 2)
	if !ok {
		out = append(out, t.Gray("    rewritten, too different to diff: the new text in full"))
		for _, l := range split(string(new)) {
			out = append(out, "    "+t.Green("+"+ui.Printable(l)))
		}
		return out
	}
	for _, l := range split(body) {
		l = ui.Printable(l)
		switch {
		case strings.HasPrefix(l, "+"):
			l = t.Green(l)
		case strings.HasPrefix(l, "-"):
			l = t.Red(l)
		case strings.HasPrefix(l, "@@"):
			l = t.Gray(l)
		}
		out = append(out, "    "+l)
	}
	return out
}

// diffStat is a change's +/- line counts, or "" when they can't be told.
func diffStat(old, new []byte) string {
	if !utf8.Valid(old) || !utf8.Valid(new) {
		return ""
	}
	if _, adds, dels, ok := onboard.Unified(string(old), string(new), 0); ok {
		return fmt.Sprintf(" +%d −%d", adds, dels)
	}
	return ""
}
