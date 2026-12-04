package ui

import (
	"strings"
	"testing"
)

// A table fits the terminal by narrowing its widest columns, cutting
// their cells; piped (no Cols), it prints whole.
func TestTableFits(t *testing.T) {
	team := strings.Repeat("backend_dev ⇄ ", 20) + "qa"
	rows := [][]string{{"fix PR #37", "zh4s89", team, "8 MiB"}, {"svg", "5a9tcc", "qa ⇄ dev", "-"}}
	var out strings.Builder
	tm := &Term{W: &out, Width: 80, Cols: 80}
	tm.Table([]string{"NAME", "ID", "TEAM", "SIZE"}, rows)
	for _, l := range strings.Split(strings.TrimRight(out.String(), "\n"), "\n") {
		if n := visibleLen(l); n > 80 {
			t.Errorf("%d wide: %s", n, l)
		}
	}
	if !strings.Contains(out.String(), "…") || !strings.Contains(out.String(), "fix PR #37") || !strings.Contains(out.String(), "zh4s89") {
		t.Errorf("only the wide column should be cut:\n%s", out.String())
	}
	out.Reset()
	tm.Cols = 0
	tm.Table([]string{"NAME", "ID", "TEAM", "SIZE"}, rows)
	if !strings.Contains(out.String(), team) {
		t.Error("piped, cells print whole")
	}
}
