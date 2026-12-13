package accounts

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/fleet"
)

// TestMainRoundTrip drives `pfm accounts` as a user does: prefer an account,
// read the table, the JSON and --best over the shared usage cache, and see an
// off-roster preference refused.
func TestMainRoundTrip(t *testing.T) {
	runtime := cacheRuntime(t)
	now := time.Now().Truncate(time.Second)
	writeUsageCache(t, runtime, 1, 100, 30, now)
	writeUsageCache(t, runtime, 2, 40, 10, now)
	writeUsageCache(t, runtime, 3, 20, 5, now)
	run := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := Main(args, &stdout, &stderr, runtime)
		return code, stdout.String(), stderr.String()
	}

	if code, stdout, stderr := run("prefer", "2"); code != 0 || stdout != "preferred account: 2\n" || stderr != "" {
		t.Fatalf("prefer 2: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if primary, err := fleet.PrimaryAccount(runtime.Paths, runtime.Config); err != nil || primary != 2 {
		t.Fatalf("primary after prefer = %d, %v; want 2", primary, err)
	}
	if code, stdout, stderr := run("prefer", "9"); code != 1 || stdout != "" ||
		stderr != "pfm accounts prefer: primary account 9 is not in the configured roster\n" {
		t.Fatalf("prefer 9: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	code, stdout, stderr := run("--json")
	if code != 0 || stderr != "" {
		t.Fatalf("--json: code=%d stderr=%q", code, stderr)
	}
	var ranking Ranking
	if err := json.Unmarshal([]byte(stdout), &ranking); err != nil {
		t.Fatalf("--json output %q: %v", stdout, err)
	}
	if ranking.Best != 2 || ranking.Reason != ReasonPrimary || ranking.Primary != 2 ||
		ranking.BestConfigDir != accountDir(runtime, 2) {
		t.Fatalf("--json ranking = %+v, want best 2, the primary, beside account 3's larger room", ranking)
	}
	type row struct {
		id      int
		emoji   string
		primary bool
		room    float64
		full    bool
	}
	want := []row{{3, "🦉", false, 80, false}, {2, "🐙", true, 60, false}, {1, "🦊", false, 0, true}}
	if len(ranking.Accounts) != len(want) {
		t.Fatalf("--json accounts = %+v, want %+v", ranking.Accounts, want)
	}
	for i, account := range ranking.Accounts {
		got := row{account.ID, account.Emoji, account.Primary, -1, account.Full}
		if account.Room != nil {
			got.room = *account.Room
		}
		if got != want[i] || account.ConfigDir != accountDir(runtime, want[i].id) || !account.Known {
			t.Fatalf("--json account %d = %+v, want %+v at %s", i, account, want[i], accountDir(runtime, want[i].id))
		}
		if len(account.Windows) != 2 || account.Windows[0].Name != "5h" || account.Windows[1].Name != "7d" ||
			!account.Windows[0].Counted || !account.Windows[1].Counted {
			t.Fatalf("--json account %d windows = %+v, want counted 5h and 7d", i, account.Windows)
		}
	}
	if reset := ranking.Accounts[2].FullestResetsAt; reset == nil || !reset.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("full account fullestResetsAt = %v, want %v", reset, now.Add(2*time.Hour))
	}

	if code, stdout, stderr := run("--best"); code != 0 || stdout != "2\n" || stderr != "" {
		t.Fatalf("--best: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	five := " resets " + now.Add(2*time.Hour).Local().Format("Mon 15:04")
	seven := " resets " + now.Add(48*time.Hour).Local().Format("Mon 15:04")
	wantTable := strings.Join([]string{
		"ACCOUNT        ROOM        WINDOWS",
		"3 🦉            80%         5h 20%" + five + " · 7d 5%" + seven,
		"2 🐙 primary    60%         5h 40%" + five + " · 7d 10%" + seven,
		"1 🦊            0% full     5h 100%" + five + " · 7d 30%" + seven,
		"best: 2 (primary, not full)",
	}, "\n") + "\n"
	if code, stdout, stderr := run(); code != 0 || stdout != wantTable || stderr != "" {
		t.Fatalf("table: code=%d stderr=%q\nstdout:\n%s\nwant:\n%s", code, stderr, stdout, wantTable)
	}

	if code, _, _ := run("--json", "--best"); code != 2 {
		t.Fatalf("--json --best: code=%d, want 2", code)
	}
	if code, _, _ := run("prefer", "two"); code != 2 {
		t.Fatalf("prefer two: code=%d, want 2", code)
	}
}

// TestMainAllFullSaysSo: with every account full, --best names the one that
// resets first and says why on stderr.
func TestMainAllFullSaysSo(t *testing.T) {
	runtime := cacheRuntime(t)
	now := time.Now()
	writeUsageCache(t, runtime, 1, 100, 30, now)
	writeUsageCache(t, runtime, 2, 50, 100, now)
	writeUsageCache(t, runtime, 3, 100, 100, now.Add(-time.Minute))
	var stdout, stderr bytes.Buffer
	code := Main([]string{"--best"}, &stdout, &stderr, runtime)
	if code != 0 || stdout.String() != "3\n" ||
		stderr.String() != "pfm accounts: every account is full; account 3 resets first\n" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}
