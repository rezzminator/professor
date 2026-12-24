// Package accounts is the `pfm accounts` verb and the one home of the Claude
// account ranking and best-account decision (Rank), which the verb, the usage
// prompt hook (VS Code's CLAUDE_CONFIG_DIR), pfm install and pfm doctor all
// call. Room is 100% minus an account's fullest counted limit window — every
// window but Fable, which never ranks and never makes an account full; full is
// a counted window at 100%. Best is the primary account while it is not full:
// a consumer holding a prompt cache must not flip accounts because limits
// move, which they always do. Only a full primary hands best to the top of the
// ranking among the non-full accounts, and when every account is full, to the
// one whose fullest window resets first. An account whose limits could not be
// read is unknown, never empty: it ranks after every known non-full account
// and is never picked over a full primary.
//
// cli.go: the verb — the ranked table, --json, --best and prefer N.
package accounts

import (
	"context"
	"sort"
	"time"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleet"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/stats"
	"github.com/rezzminator/professor/pfm/internal/usagehook"
)

// Reasons Ranking.Best was chosen.
const (
	// ReasonPrimary: the primary account is not full, so it stays best.
	ReasonPrimary = "primary"
	// ReasonPrimaryFull: the primary is full; best has the most room left.
	ReasonPrimaryFull = "primary-full"
	// ReasonAllFull: every account read is full; best resets first.
	ReasonAllFull = "all-full"
)

// Window is one limit window of an account; Utilization is nil when there is
// no current reading, and Counted is false for the Fable window.
type Window struct {
	Name        string     `json:"name"`
	Utilization *float64   `json:"utilization"`
	ResetsAt    *time.Time `json:"resetsAt,omitempty"`
	Counted     bool       `json:"counted"`
}

// Account is one roster account as ranked. Room is nil while Known is false.
type Account struct {
	ID              int        `json:"id"`
	ConfigDir       string     `json:"configDir"`
	Emoji           string     `json:"emoji"`
	Primary         bool       `json:"primary"`
	Known           bool       `json:"known"`
	Room            *float64   `json:"room"`
	Full            bool       `json:"full"`
	FullestResetsAt *time.Time `json:"fullestResetsAt,omitempty"`
	Status          string     `json:"status,omitempty"`
	Windows         []Window   `json:"windows"`
}

// Ranking is the ranked roster, most room first, and the best account. Best
// is 0 only for an empty roster.
type Ranking struct {
	Best          int       `json:"best"`
	BestConfigDir string    `json:"bestConfigDir"`
	Reason        string    `json:"reason"`
	Primary       int       `json:"primary"`
	Accounts      []Account `json:"accounts"`
}

// Rank orders roster by room and decides the best account; limits are matched
// to the roster by account id, and an account with no entry is unknown.
func Rank(roster []pfmconfig.Account, limits []stats.AccountLimits, primary int) Ranking {
	byID := make(map[int]stats.AccountLimits, len(limits))
	for index := range limits {
		byID[limits[index].Account] = limits[index]
	}
	ranked := make([]Account, 0, len(roster))
	for _, account := range roster {
		ranked = append(ranked, assess(account, byID[account.ID], account.ID == primary))
	}
	sort.SliceStable(ranked, func(i, j int) bool { return before(ranked[i], ranked[j]) })
	ranking := Ranking{Primary: primary, Accounts: ranked}
	best, reason := choose(ranked, primary)
	if best >= 0 {
		ranking.Best, ranking.BestConfigDir, ranking.Reason = ranked[best].ID, ranked[best].ConfigDir, reason
	}
	return ranking
}

func assess(account pfmconfig.Account, limits stats.AccountLimits, primary bool) Account {
	result := Account{
		ID: account.ID, ConfigDir: account.ConfigDir, Emoji: limits.Emoji, Primary: primary,
		Status: limits.Status, Windows: make([]Window, 0, len(limits.Windows)),
	}
	fullest, fullestReset := -1.0, time.Time{}
	for _, source := range limits.Windows {
		window := Window{Name: source.Name, Counted: source.Name != usagehook.FableWindowLabel}
		if !source.ResetAt.IsZero() {
			reset := source.ResetAt
			window.ResetsAt = &reset
		}
		if source.UsedPct != stats.UnknownUsedPct {
			used := source.UsedPct
			window.Utilization = &used
			if window.Counted && (used > fullest || used == fullest && resetsEarlier(source.ResetAt, fullestReset)) {
				fullest, fullestReset = used, source.ResetAt
			}
		}
		result.Windows = append(result.Windows, window)
	}
	switch {
	case fullest >= 0:
		room := max(0, 100-fullest)
		result.Known, result.Room, result.Full = true, &room, fullest >= 100
		if !fullestReset.IsZero() {
			result.FullestResetsAt = &fullestReset
		}
	case limits.NoWindow:
		// The provider answered with no limit window on the plan: a reading.
		room := 100.0
		result.Known, result.Room = true, &room
	case result.Status == "":
		result.Status = "no limits reading"
	}
	return result
}

// class orders known non-full accounts, then known full ones, then unknown.
func class(account Account) int {
	switch {
	case !account.Known:
		return 2
	case account.Full:
		return 1
	}
	return 0
}

func before(left, right Account) bool {
	if class(left) != class(right) {
		return class(left) < class(right)
	}
	if class(left) == 2 {
		return left.ID < right.ID
	}
	if *left.Room != *right.Room {
		return *left.Room > *right.Room
	}
	leftReset, rightReset := resetOf(left), resetOf(right)
	if !leftReset.Equal(rightReset) {
		return resetsEarlier(leftReset, rightReset)
	}
	return left.ID < right.ID
}

func resetOf(account Account) time.Time {
	if account.FullestResetsAt == nil {
		return time.Time{}
	}
	return *account.FullestResetsAt
}

// resetsEarlier puts a known reset before an unknown (zero) one.
func resetsEarlier(left, right time.Time) bool {
	if left.IsZero() || right.IsZero() {
		return !left.IsZero() && right.IsZero()
	}
	return left.Before(right)
}

// choose returns the index of the best account in ranked, -1 for none.
func choose(ranked []Account, primary int) (int, string) {
	for index, account := range ranked {
		if account.ID == primary && !account.Full {
			return index, ReasonPrimary
		}
	}
	for index, account := range ranked {
		if class(account) == 0 {
			return index, ReasonPrimaryFull
		}
	}
	for index, account := range ranked {
		if class(account) == 1 {
			return index, ReasonAllFull
		}
	}
	return -1, ""
}

// Sample ranks the roster over sampler's limits.
func Sample(ctx context.Context, runtime pfmconfig.Runtime, sampler *stats.LimitsSampler, primary int) Ranking {
	limits, _ := sampler.Sample(ctx)
	return Rank(runtime.Config.Accounts, limits, primary)
}

// LiveSampler reads the roster's limits as the Limits tab does: the shared
// cache while fresh, a request when it is not.
func LiveSampler(runtime pfmconfig.Runtime) *stats.LimitsSampler {
	limitAccounts := make([]stats.LimitAccount, 0, len(runtime.Config.Accounts))
	for _, account := range runtime.Config.Accounts {
		limitAccounts = append(limitAccounts, stats.LimitAccount{
			ID: account.ID, Emoji: runtime.Config.EmojiFor(account.ID), Engine: pfmengine.Claude,
			Label:     pfmconfig.DisplayAccountDir(runtime.Paths.Home, account.ID, account.ConfigDir),
			ConfigDir: account.ConfigDir, ClaudeBinary: runtime.Config.EffectiveClaude(account.ID).Binary,
			Roster: &runtime.Config,
		})
	}
	sampler := stats.NewLimitsSampler(limitAccounts)
	sampler.Version, sampler.Offline = runtime.Version, paths.UsageOffline()
	return sampler
}

// Cached is the decision over the shared usage cache alone: no request and no
// credential probe, so a prompt hook, install or doctor can afford it. A cold
// or stale-past-horizon cache reads as unknown.
func Cached(ctx context.Context, runtime pfmconfig.Runtime, primary int) Ranking {
	sampler := LiveSampler(runtime)
	sampler.Offline, sampler.Ack = true, nil
	return Sample(ctx, runtime, sampler, primary)
}

// BestConfigDir is the best account's config directory over the cache. A
// primary account it cannot read is an error, never the implicit account
// standing in, so a store outage never moves a consumer off its account.
func BestConfigDir(ctx context.Context, runtime pfmconfig.Runtime) (string, error) {
	primary, err := fleet.PrimaryAccount(runtime.Paths, runtime.Config)
	if err != nil {
		return "", err
	}
	return Cached(ctx, runtime, primary).BestConfigDir, nil
}
