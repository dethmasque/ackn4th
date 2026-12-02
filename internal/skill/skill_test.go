package skill

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	for _, c := range []struct{ in, src, name, desc, prompt, renamed string }{
		// An Agent Skills SKILL.md, extra fields and all.
		{"---\nname: pdf-tools\ndescription: Fill and merge PDFs.\nlicense: MIT\n---\n# PDF\nUse pypdf.\n", "x.md", "pdf-tools", "Fill and merge PDFs.", "# PDF\nUse pypdf.", ""},
		// No front matter: named for its file, or a SKILL.md's folder.
		{"Write release notes.\n", "/tmp/release-notes.md", "release-notes", "", "Write release notes.", ""},
		{"Do it.", "https://github.com/acme/skills/blob/main/skills/go-style/SKILL.md", "go-style", "", "Do it.", ""},
		{"Do it.", `C:\skills\lint-rules\SKILL.md`, "lint-rules", "", "Do it.", ""},
		// snake_case, the role style, is converted.
		{"---\nname: release_notes\n---\nx", "a.md", "release-notes", "", "x", "release_notes"},
		{"---\nname: a--b\n---\nx", "a.md", "a-b", "", "x", "a--b"},
		// Descriptions are folded onto one line; a BOM and CRLF are fine.
		{"\uFEFF---\r\nname: a\r\ndescription: >\r\n  two\r\n  lines\r\n---\r\nx", "a.md", "a", "two lines", "x", ""},
	} {
		sk, err := Parse([]byte(c.in), c.src)
		if err != nil {
			t.Errorf("Parse(%q): %v", c.in, err)
			continue
		}
		if sk.Name != c.name || sk.Description != c.desc || sk.Prompt != c.prompt || sk.Renamed != c.renamed {
			t.Errorf("Parse(%q) = %+v", c.in, sk)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for in, want := range map[string]string{
		"---\nname: Release-Notes\n---\nx":                   "isn't kebab-case (lowercase letters and digits, joined by single hyphens): try name: release-notes",
		"---\nname: " + strings.Repeat("a", 65) + "\n---\nx": "longer than 64 characters",
		"---\nname: a\n---\n":                                "no instructions",
		"---\nname: a\nx":                                    `no closing "---" line`,
		"---\nname: a: b\n---\nx":                            "isn't valid YAML",
		"---\nname: a\ndescription: " + strings.Repeat("d", 1025) + "\n---\nx": "over 1024 characters",
	} {
		if _, err := Parse([]byte(in), "s.md"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Parse(%.40q) = %v, want …%s…", in, err, want)
		}
	}
	if _, err := Parse([]byte("x"), "/tmp/My Skill.md"); err == nil || !strings.Contains(err.Error(), "try name: my-skill") {
		t.Errorf("a file name that isn't kebab-case: %v", err)
	}
}

func TestLibrary(t *testing.T) {
	l := Library{Dir: t.TempDir()}
	now := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)

	// Import without front matter: the copy gets one, and a note.
	sk, p, err := l.Import([]byte("Bump the version, tag, push.\n"), "https://example.com/release.md", false, now)
	if err != nil || sk.Name != "release" {
		t.Fatalf("%+v %v", sk, err)
	}
	data, _ := os.ReadFile(p)
	want := "---\n# imported from https://example.com/release.md on 2026-11-30; ackn4th doesn't fetch it again: edit this copy\nname: release\n---\nBump the version, tag, push.\n"
	if string(data) != want {
		t.Errorf("saved:\n%s\nwant:\n%s", data, want)
	}
	if _, _, err := l.Import([]byte("Other."), "release.md", false, now); !errors.Is(err, ErrExists) {
		t.Errorf("a second import should need overwrite: %v", err)
	}

	// Import with front matter keeps it, renamed to kebab-case.
	if _, p, err = l.Import([]byte("---\nname: go_style # ours\nlicense: MIT\n---\nUse gofmt.\n"), "go.md", false, now); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(p)
	if !strings.HasPrefix(string(data), "---\n# imported from go.md") || !strings.Contains(string(data), "\nname: go-style # ours\nlicense: MIT\n---\nUse gofmt.\n") {
		t.Errorf("saved:\n%s", data)
	}

	if _, err := l.Save(&Skill{Name: "edit", Prompt: "x"}, false); err == nil {
		t.Error("a command word should be refused")
	}
	if _, err := l.Save(Template("lint-rules"), false); err != nil {
		t.Fatal(err)
	}
	all, bad := l.All()
	if len(bad) != 0 || len(all) != 3 || all[0].Name != "go-style" || all[1].Name != "lint-rules" || all[2].Name != "release" {
		t.Fatalf("All: %v %v", all, bad)
	}

	// A file whose name: doesn't match is reported, not loaded.
	os.WriteFile(l.Path("odd"), []byte("---\nname: other\n---\nx"), 0o600)
	if all, bad = l.All(); len(all) != 3 || len(bad) != 1 || !strings.Contains(bad[0].Error(), "make them match") {
		t.Errorf("mismatch: %v %v", all, bad)
	}
	if _, err := l.Get("nope"); err == nil || !strings.Contains(err.Error(), "no skill") {
		t.Errorf("Get missing: %v", err)
	}
	if err := l.Remove("release"); err != nil || l.Has("release") {
		t.Errorf("remove: %v", err)
	}
	if _, _, err := l.Import([]byte(strings.Repeat("x", MaxSize+1)), "big.md", false, now); err == nil {
		t.Error("an oversized skill should be refused")
	}
}

func TestSplitNames(t *testing.T) {
	got := SplitNames(`go-style, owasp-audit`, `["release-notes" 'go-style']`, "  ")
	if want := []string{"go-style", "owasp-audit", "release-notes"}; !slices.Equal(got, want) {
		t.Errorf("SplitNames = %q, want %q", got, want)
	}
	if got := SplitNames(""); got != nil {
		t.Errorf("SplitNames(\"\") = %q, want nil", got)
	}
}
