package ui

import "testing"

func TestPrintable(t *testing.T) {
	for in, want := range map[string]string{
		"plain text":           "plain text",
		"a\r\x1b[Kforged":      `a\r\x1b[Kforged`,
		"\x1b]52;c;ZXZpbA==\a": `\x1b]52;c;ZXZpbA==\x07`,
		"two\nlines":           `two\nlines`,
		"tab\there":            "tab    here",
		"admin\u202Etxt.exe":        "admin<U+202E>txt.exe",
		"zero\u200Bwidth":           "zero<U+200B>width",
		"café ✓":               "café ✓",
		"\u009b31m":            `\u009b31m`,
	} {
		if got := Printable(in); got != want {
			t.Errorf("Printable(%q) = %q, want %q", in, got, want)
		}
	}
}
