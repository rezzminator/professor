package chatmemory

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestChatsHeldTellsWhatIsMissing(t *testing.T) {
	const full, plusRoom = "2147483648", "3221225472"
	chats := []struct {
		id                   string
		scope, swap          string // the scope's limits, "" for no scope
		jobs, jobsSwap       string // its jobs', "" where it is not split
		strayed, strayedPart string // a pid's last digit and where it runs instead
		gap                  string // {scope} filled in
	}{
		{"a", plusRoom, "0", full, "0", "", "", ""},
		{"b", "", "", "", "", "", "", "it runs outside its memory scope, in " + session},
		{"c", full, "0", "", "", "", "", "{scope} holds its jobs and its engine under one limit"},
		{"d", plusRoom, "0", "2147483649", "0", "", "", "jobs of {scope} has memory.max 2.0 GB"},
		{"e", plusRoom, "0", full, "max", "", "", "jobs of {scope} has memory.swap.max max"},
		{"f", "3221225473", "0", full, "0", "", "", "{scope} has memory.max 3.0 GB"},
		{"g", plusRoom, "max", full, "0", "", "", "{scope} has memory.swap.max max"},
		{"h", plusRoom, "0", full, "0", "1", session, "its engine runs outside its memory scope, in " + session},
		{"i", plusRoom, "0", "1073741824", "0", "", "", ""}, // lowered for what the rest holds
		{"j", plusRoom, "0", full, "0", "3", "chat", "pid 1003 (\"worker\") runs outside the jobs of {scope}"},
		{"k", plusRoom, "0", full, "0", "0", "jobs", "pid 1100 (\"pfm\") runs outside the chat of {scope}"},
	}
	var processes []running
	var want []Coverage
	host := newHost(t, 2)
	for index, tc := range chats {
		pid := (index + 1) * 100
		unit := fmt.Sprintf("pfmchat-%d-%d.scope", pid, pid*10)
		group := manager + "/" + slice + "/" + unit
		for offset, one := range herdrChat(pid, tc.id) {
			switch {
			case tc.scope == "":
			case tc.strayed == strconv.Itoa(offset) && tc.strayedPart == session:
				one.group = session
			case tc.strayed == strconv.Itoa(offset):
				one.group = group + "/" + tc.strayedPart
			case tc.jobs == "":
				one.group = group
			case offset < 2:
				one.group = group + "/chat"
			default:
				one.group = group + "/jobs/deeper"
			}
			processes = append(processes, one)
		}
		if tc.scope != "" {
			host.limited(unit, tc.scope, tc.swap)
		}
		if tc.jobs != "" {
			host.limited(unit+"/jobs", tc.jobs, tc.jobsSwap)
		}
		want = append(want, Coverage{pid, "seat-" + tc.id, tc.id, strings.ReplaceAll(tc.gap, "{scope}", unit)})
	}
	for _, one := range processes {
		host.start(one)
	}
	// Every chat began at most 111 s after the boot; 6 s later each is in its part.
	host.write("proc/stat", fmt.Sprintf("btime %d\n", host.clock.Now().Unix()-117-1))
	if got, err := host.held(); err != nil || !slices.Equal(got, want) {
		t.Fatalf("ChatsHeld = %+v, %v\nwant %+v", got, err, want)
	}
	// What just began is born beside its parent, and is no fault yet.
	host.write("proc/stat", fmt.Sprintf("btime %d\n", host.clock.Now().Unix()-100-6))
	want[9].Gap, want[10].Gap = "", ""
	if got, err := host.held(); err != nil || !slices.Equal(got, want) {
		t.Fatalf("ChatsHeld over young processes = %+v, %v\nwant %+v", got, err, want)
	}
	host.write("proc/200/stat", "torn")
	if _, err := host.held(); err == nil || err.Error() != "read pid 200: malformed proc stat for pid 200" {
		t.Fatalf("ChatsHeld over an unreadable process = %v", err)
	}
}
