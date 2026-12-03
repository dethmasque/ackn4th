package ui

import (
	"fmt"
	"strings"
	"unicode"
)

// Printable makes text from elsewhere (a skill, a repository, a file
// name) safe to show on a terminal: control characters, which could move
// the cursor, erase or forge what's on screen, or write the clipboard,
// show as escapes (\x1b, \r), and characters that change how text reads
// without showing (bidi overrides, zero-width ones) as <U+202E>. Tabs
// become four spaces; invalid UTF-8 shows as �.
func Printable(s string) string {
	if isPlain(s) {
		return s
	}
	var b strings.Builder
	for _, r := range strings.ToValidUTF8(s, "�") {
		switch {
		case r == '\t':
			b.WriteString("    ")
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r >= 0x80 && r < 0xa0:
			fmt.Fprintf(&b, `\u%04x`, r)
		case Hidden(r):
			fmt.Fprintf(&b, "<U+%04X>", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Hidden reports whether r changes how text reads without showing: a
// bidi control, a zero-width or other format character, or a tag.
func Hidden(r rune) bool {
	return unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Bidi_Control, r) || (r >= 0xE0000 && r <= 0xE007F)
}

func isPlain(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c >= 0x7f {
			return false
		}
	}
	return true
}

// ShellArg quotes s for a command line the person may paste, when it
// holds anything a shell would read: a path or URL from a source, say.
func ShellArg(s string) string {
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./:@%+=,~#", r)) {
			return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
		}
	}
	return s
}
