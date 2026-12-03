package cli

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/dethmasque/ackn4th/internal/gitcmd"
	"github.com/dethmasque/ackn4th/internal/onboard"
)

// Reviews: before agents get text they'll follow or code they may run
// from someone else (a skill, a cloned repository), show the person what
// it is and ask.

// maxReviewLines bounds how much of one file a review shows.
const maxReviewLines = 40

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

// diffLines renders old → new as a colored unified diff, at most
// maxReviewLines; a new file (old "") is shown whole, up to that.
func (a *app) diffLines(old, new []byte) []string {
	t := a.term
	if !utf8.Valid(old) || !utf8.Valid(new) {
		return []string{t.Gray(fmt.Sprintf("    binary, %d bytes", len(new)))}
	}
	body, _, _, ok := onboard.Unified(string(old), string(new), 2)
	if !ok {
		return []string{t.Gray("    rewritten: too different to diff")}
	}
	var out []string
	lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	for i, l := range lines {
		if i == maxReviewLines {
			out = append(out, t.Gray(fmt.Sprintf("    … %d more lines", len(lines)-i)))
			break
		}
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
