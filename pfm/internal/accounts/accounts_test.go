package accounts

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/stats"
	"github.com/rezzminator/professor/pfm/internal/usagehook"
)

var rankNow = time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

func window(name string, used float64, resetIn time.Duration) stats.Window {
	return stats.Window{Name: name, UsedPct: used, ResetAt: rankNow.Add(resetIn)}
}

func limitsFor(id int, windows ...stats.Window) stats.AccountLimits {
	return stats.AccountLimits{Account: id, Windows: windows}
}

func TestRankDecidesTheBestAccount(t *testing.T) {
	roster := []pfmconfig.Account{{ID: 1, ConfigDir: "/a/1"}, {ID: 2, ConfigDir: "/a/2"}, {ID: 3, ConfigDir: "/a/3"}}
	unknown := stats.AccountLimits{Account: 3, Status: "credentials file missing"}
	for _, tc := range []struct {
		name       string
		primary    int
		limits     []stats.AccountLimits
		wantOrder  []int
		wantBest   int
		wantReason string
	}{
		{
			name:    "a primary that is not full stays best beside more room",
			primary: 1,
			limits: []stats.AccountLimits{
				limitsFor(1, window("5h", 99, time.Hour), window("7d", 50, 48*time.Hour)),
				limitsFor(2, window("5h", 10, time.Hour)),
				limitsFor(3, window("5h", 20, time.Hour)),
			},
			wantOrder: []int{2, 3, 1}, wantBest: 1, wantReason: ReasonPrimary,
		},
		{
			name:    "a full primary falls to the most room",
			primary: 1,
			limits: []stats.AccountLimits{
				limitsFor(1, window("5h", 100, time.Hour)),
				limitsFor(2, window("5h", 30, time.Hour), window("7d", 60, 48*time.Hour)),
				limitsFor(3, window("5h", 20, time.Hour)),
			},
			wantOrder: []int{3, 2, 1}, wantBest: 3, wantReason: ReasonPrimaryFull,
		},
		{
			name:    "the 7d window alone makes an account full",
			primary: 2,
			limits: []stats.AccountLimits{
				limitsFor(1, window("5h", 0, time.Hour)),
				limitsFor(2, window("5h", 0, time.Hour), window("7d", 100, 48*time.Hour)),
				limitsFor(3, window("5h", 10, time.Hour)),
			},
			wantOrder: []int{1, 3, 2}, wantBest: 1, wantReason: ReasonPrimaryFull,
		},
		{
			name:    "Fable at 100% neither ranks nor fills",
			primary: 1,
			limits: []stats.AccountLimits{
				limitsFor(1, window("5h", 40, time.Hour), window(usagehook.FableWindowLabel, 100, 48*time.Hour)),
				limitsFor(2, window("5h", 50, time.Hour)),
				limitsFor(3, window("5h", 45, time.Hour)),
			},
			wantOrder: []int{1, 3, 2}, wantBest: 1, wantReason: ReasonPrimary,
		},
		{
			name:    "an unknown account ranks after every known non-full one and is never picked",
			primary: 1,
			limits: []stats.AccountLimits{
				limitsFor(1, window("5h", 100, time.Hour)),
				limitsFor(2, window("5h", 100, 2*time.Hour)),
				unknown,
			},
			wantOrder: []int{1, 2, 3}, wantBest: 1, wantReason: ReasonAllFull,
		},
		{
			name:    "every account full: the earliest reset is best",
			primary: 1,
			limits: []stats.AccountLimits{
				limitsFor(1, window("5h", 100, 3*time.Hour)),
				limitsFor(2, window("5h", 100, 2*time.Hour)),
				limitsFor(3, window("7d", 100, time.Hour)),
			},
			wantOrder: []int{3, 2, 1}, wantBest: 3, wantReason: ReasonAllFull,
		},
		{
			name:    "equal room: the earlier reset of the fullest window first",
			primary: 3,
			limits: []stats.AccountLimits{
				limitsFor(1, window("5h", 40, 3*time.Hour)),
				limitsFor(2, window("5h", 40, 2*time.Hour)),
				limitsFor(3, window("5h", 100, time.Hour)),
			},
			wantOrder: []int{2, 1, 3}, wantBest: 2, wantReason: ReasonPrimaryFull,
		},
		{
			name:    "equal room and reset: the lower id first",
			primary: 3,
			limits: []stats.AccountLimits{
				limitsFor(2, window("5h", 40, time.Hour)),
				limitsFor(1, window("5h", 40, time.Hour)),
				limitsFor(3, window("5h", 100, time.Hour)),
			},
			wantOrder: []int{1, 2, 3}, wantBest: 1, wantReason: ReasonPrimaryFull,
		},
		{
			name:    "an unknown primary stays best",
			primary: 3,
			limits: []stats.AccountLimits{
				limitsFor(1, window("5h", 10, time.Hour)),
				limitsFor(2, window("5h", 20, time.Hour)),
				unknown,
			},
			wantOrder: []int{1, 2, 3}, wantBest: 3, wantReason: ReasonPrimary,
		},
		{
			name:    "a reading past its reset is no reading",
			primary: 1,
			limits: []stats.AccountLimits{
				limitsFor(1, stats.Window{Name: "5h", UsedPct: stats.UnknownUsedPct}),
				limitsFor(2, window("5h", 100, time.Hour)),
				limitsFor(3, window("5h", 99.5, time.Hour)),
			},
			wantOrder: []int{3, 2, 1}, wantBest: 1, wantReason: ReasonPrimary,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ranking := Rank(roster, tc.limits, tc.primary)
			order := make([]int, 0, len(ranking.Accounts))
			for _, account := range ranking.Accounts {
				order = append(order, account.ID)
			}
			wantDir := "/a/" + string(rune('0'+tc.wantBest))
			if !equalInts(order, tc.wantOrder) || ranking.Best != tc.wantBest || ranking.Reason != tc.wantReason ||
				ranking.BestConfigDir != wantDir || ranking.Primary != tc.primary {
				t.Fatalf(
					"order=%v best=%d dir=%q reason=%q primary=%d; want order=%v best=%d dir=%q reason=%q primary=%d",
					order,
					ranking.Best,
					ranking.BestConfigDir,
					ranking.Reason,
					ranking.Primary,
					tc.wantOrder,
					tc.wantBest,
					wantDir,
					tc.wantReason,
					tc.primary,
				)
			}
		})
	}
}

func TestRankAccountFields(t *testing.T) {
	roster := []pfmconfig.Account{{ID: 1, ConfigDir: "/a/1"}, {ID: 2, ConfigDir: "/a/2"}, {ID: 3, ConfigDir: "/a/3"}}
	ranking := Rank(roster, []stats.AccountLimits{
		limitsFor(1, window("5h", 100, time.Hour), window(usagehook.FableWindowLabel, 20, 48*time.Hour)),
		{Account: 2, NoWindow: true, Status: "no limit window on this plan"},
	}, 1)
	byID := map[int]Account{}
	for _, account := range ranking.Accounts {
		byID[account.ID] = account
	}
	full := byID[1]
	if !full.Known || !full.Full || full.Room == nil || *full.Room != 0 || !full.Primary ||
		full.FullestResetsAt == nil || !full.FullestResetsAt.Equal(rankNow.Add(time.Hour)) ||
		len(full.Windows) != 2 || !full.Windows[0].Counted || full.Windows[1].Counted {
		t.Fatalf("full account = %+v", full)
	}
	noWindow := byID[2]
	if !noWindow.Known || noWindow.Full || noWindow.Room == nil || *noWindow.Room != 100 {
		t.Fatalf("no-window account = %+v", noWindow)
	}
	missing := byID[3]
	if missing.Known || missing.Room != nil || missing.Full || missing.Status != "no limits reading" {
		t.Fatalf("account with no limits entry = %+v", missing)
	}
	if empty := Rank(nil, nil, 1); empty.Best != 0 || empty.BestConfigDir != "" || empty.Reason != "" {
		t.Fatalf("empty roster ranking = %+v", empty)
	}
}

// TestCachedReadsTheSharedCacheAlone stages the usage cache the prompt hook
// writes: a fresh full primary hands best to the other account, and a record
// past the stale horizon reads as unknown, never as room.
func TestCachedReadsTheSharedCacheAlone(t *testing.T) {
	runtime := cacheRuntime(t)
	now := time.Now()
	writeUsageCache(t, runtime, 1, 100, 30, now)
	writeUsageCache(t, runtime, 2, 40, 10, now)
	writeUsageCache(t, runtime, 3, 0, 0, now.Add(-2*usagehook.StaleHorizon))
	ranking := Cached(context.Background(), runtime, 1)
	if ranking.Best != 2 || ranking.Reason != ReasonPrimaryFull || ranking.BestConfigDir != accountDir(runtime, 2) {
		t.Fatalf("ranking = %+v, want best 2 (%s) for a full primary", ranking, accountDir(runtime, 2))
	}
	last := ranking.Accounts[2]
	if last.ID != 3 || last.Known || last.Room != nil {
		t.Fatalf("stale account = %+v, want account 3 unknown", last)
	}
	writeUsageCache(t, runtime, 1, 70, 30, now)
	if best := Cached(context.Background(), runtime, 1); best.Best != 1 || best.Reason != ReasonPrimary {
		t.Fatalf("ranking = %+v, want the primary once it is not full", best)
	}
}

func cacheRuntime(t *testing.T) pfmconfig.Runtime {
	t.Helper()
	home := t.TempDir()
	t.Setenv(paths.EnvHome, home)
	t.Setenv(paths.EnvUsageOffline, "1")
	runtime := pfmconfig.Runtime{Paths: paths.Values{Home: home, StateDB: filepath.Join(home, "pfm.db")}}
	for id, emoji := range map[int]string{1: "🦊", 2: "🐙", 3: "🦉"} {
		dir := filepath.Join(home, "acct", string(rune('0'+id)))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		runtime.Config.Accounts = append(
			runtime.Config.Accounts,
			pfmconfig.Account{ID: id, ConfigDir: dir, Emoji: emoji},
		)
	}
	sortAccounts(runtime.Config.Accounts)
	return runtime
}

func sortAccounts(accounts []pfmconfig.Account) {
	for i := range accounts {
		for j := i + 1; j < len(accounts); j++ {
			if accounts[j].ID < accounts[i].ID {
				accounts[i], accounts[j] = accounts[j], accounts[i]
			}
		}
	}
}

func accountDir(runtime pfmconfig.Runtime, id int) string {
	account, _ := runtime.Config.AccountByID(id)
	return account.ConfigDir
}

// writeUsageCache publishes account id's shared cache record confirmed at
// fetched, its 5h reset two hours and its 7d reset two days after it.
func writeUsageCache(t *testing.T, runtime pfmconfig.Runtime, id int, five, seven float64, fetched time.Time) {
	t.Helper()
	usage := usagehook.Usage{
		FiveHour: usagehook.Window{Utilization: &five, ResetsAt: fetched.Add(2 * time.Hour).Format(time.RFC3339)},
		SevenDay: usagehook.Window{Utilization: &seven, ResetsAt: fetched.Add(48 * time.Hour).Format(time.RFC3339)},
	}
	record := usagehook.CacheRecord{Usage: usage, ConfigDir: accountDir(runtime, id), FetchedAt: &fetched}
	if err := usagehook.WriteCacheRecord(usagehook.CachePath(usagehook.DefaultCacheDir(), id), record); err != nil {
		t.Fatal(err)
	}
}

func equalInts(left, right []int) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}
