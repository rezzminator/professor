// Package codexmeta reads bounded rollout identity metadata without indexing a
// transcript or depending on fleet state.
//
// This file reads a rollout's file name. The others:
//   - header.go: the identity a rollout's first lines carry.
//   - rollouts.go: opens rollouts, plain or compressed, and finds an agent path's.
//   - rollouts_walk.go: lists a Codex home's rollouts.
//   - session_index.go: Codex's ledger of thread names.
package codexmeta

import (
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

// rolloutName is Codex's rollout file name, rollout-<local date>T<HH-MM-SS>-<thread id>.jsonl
// with .zst once compressed. The id class excludes JavaScript's line terminators, the Node engine's `.`.
var rolloutName = lazyregexp.MustCompile(
	`^rollout-(\d{4}-\d{2}-\d{2})T(\d{2})-(\d{2})-(\d{2})-([^\n\r\x{2028}\x{2029}]+)\.jsonl(?:\.zst)?$`,
)

// ParseRolloutName reads a rollout file's base name: the thread id, and the
// start stamp, which Codex writes in the host's local time (loc). ok is false
// for a name off the pattern; stamped is false when the stamp is no real
// instant.
func ParseRolloutName(name string, loc *time.Location) (id string, started time.Time, stamped, ok bool) {
	match := rolloutName.FindStringSubmatch(name)
	if match == nil {
		return "", time.Time{}, false, false
	}
	started, err := time.ParseInLocation("2006-01-02T15:04:05", match[1]+"T"+match[2]+":"+match[3]+":"+match[4], loc)
	return match[5], started, err == nil, true
}

// RolloutID is the thread id a rollout's file name carries, or the name's
// stem without its rollout- prefix when the name is off the pattern.
func RolloutID(name string) string {
	if id, _, _, ok := ParseRolloutName(name, time.UTC); ok {
		return id
	}
	if stem, ok := RolloutStem(name); ok {
		name = stem
	}
	return strings.TrimPrefix(name, rolloutPrefix)
}
