package hookentry

import (
	"strings"
	"testing"
)

// TestGuardPythonNamesAreBounded: names built from names are each followed once, so a chain that fans out
// at every step answers; past a path's longest length it is no path.
func TestGuardPythonNamesAreBounded(t *testing.T) {
	chain := func(fan int) string {
		code := "import os\nv0 = 'a'\n"
		for i, name := range []string{"v1", "v2"} {
			part := "v" + string(rune('0'+i))
			code += name + " = os.path.join(" + strings.TrimSuffix(strings.Repeat(part+", ", fan), ", ") + ")\n"
		}
		return code + "open(v2, 'w')\n"
	}
	for _, row := range []struct {
		name string
		fan  int
		want []string
		ok   bool
	}{
		{"as long as a path may be", 45, []string{strings.TrimSuffix(strings.Repeat("a/", 45*45), "/")}, true},
		{"longer than any path", 46, nil, false},
	} {
		judge := &pcmGuardJudge{}
		code := chain(row.fan)
		got, ok := judge.writes(pcmGuardPython, code)
		if strings.Join(got, "\n") != strings.Join(row.want, "\n") || ok != row.ok {
			t.Errorf("%s: writes = %q, %v; want %q, %v", row.name, got, ok, row.want, row.ok)
		}
		if names := judge.budget.cost / (pcmGuardNameCost * len(code)); names != 3 {
			t.Errorf("%s: %d names followed, want 3", row.name, names)
		}
	}
	// An open bracket is walked to the end of the code, each one again: the walks are charged.
	judge := &pcmGuardJudge{}
	if _, ok := judge.writes(pcmGuardPython, strings.Repeat("open(\n", 20000)); ok || !judge.budget.overrun {
		t.Errorf("open brackets: ok=%v overrun=%v, want false, true", ok, judge.budget.overrun)
	}
}
