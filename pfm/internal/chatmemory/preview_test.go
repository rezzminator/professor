package chatmemory

import (
	"strings"
	"testing"
)

func TestPreviewPrintsAndDoesNothing(t *testing.T) {
	shown := newHost(t, 1, herdrChat(100, "a")...)
	shown.keeper.Preview = true
	var printed strings.Builder
	shown.keeper.Log, shown.keeper.Runner = &printed, previewRunner{&printed}
	shown.keeper.Groups.Write = previewWrite(&printed)
	if calls := shown.mustPass(); len(calls) != 0 || shown.group(100) != session || shown.score(103) != "0" {
		t.Fatalf("a preview acted: %q, %s, %s", calls, shown.group(100), shown.score(103))
	}
	jobs := shown.path(scopeFiles(chatA)) + "/jobs/"
	for _, line := range []string{
		"would split " + chatA + " into chat and jobs\n",
		"would write 101 to " + shown.path(scopeFiles(chatA)) + "/chat/cgroup.procs\n",
		"would write 103 to " + jobs + "cgroup.procs\n",
		"would write +memory to " + shown.path(scopeFiles(chatA)) + "/cgroup.subtree_control\n",
		"would write 0 to " + jobs + "memory.swap.max\n",
		"would write 1073741824 to " + jobs + "memory.max\n",
		" StartTransientUnit ssa(sv)a(sa(sv)) " + chatA + " fail 9 Delegate b true PIDs au 4 100 101 102 103 ",
		" SetUnitProperties sba(sv) pfmchats.slice true 1 CPUWeight t 1000\n",
		"would set the kill score of pid 102 (bash) to 500\n",
		"would set the kill score of pid 103 (worker) to 500\n",
	} {
		if strings.Count(printed.String(), line) != 1 {
			t.Errorf("the preview does not say %q once:\n%s", line, printed.String())
		}
	}
}
