package herdr

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// ReloadRuleID names the rule that keeps Claude Code's /reload-plugins spinner
// from reading as a working pane.
const ReloadRuleID = "pfm_plugin_reload"

// reloadRule is inserted before the first [[rules]] of Herdr's Claude manifest.
const reloadRule = `[[rules]]
id = "pfm_plugin_reload"
state = "unknown"
priority = 1200
region = "bottom_non_empty_lines(16)"
skip_state_update = true
regex = ['(?m)^\s*❯ /reload-plugins\s*\n\s*[\x{002A}\x{00B7}\x{2722}\x{2733}\x{2736}\x{273B}\x{273D}]\s+\S.*…']

`

const (
	reloadMarkerHead = "# pfm-managed: Herdr's Claude manifest plus pfm's plugin-reload rule (remote sha256 "
	reloadMarkerTail = "); pfm rebuilds it whenever Herdr's manifest changes, so edits here are lost."
	reloadManifests  = `{"id":"pfm-reload-agent-manifests","method":"server.reload_agent_manifests","params":{}}`
)

var reloadMarker = lazyregexp.MustCompile(
	"^" + regexp.QuoteMeta(reloadMarkerHead) + "([0-9a-f]{64})" + regexp.QuoteMeta(reloadMarkerTail) + "$",
)

// ReloadRuleState is where Herdr's Claude override stands.
type ReloadRuleState int

const (
	// ReloadNoRemote: Herdr has not fetched its Claude manifest.
	ReloadNoRemote ReloadRuleState = iota
	// ReloadMissing: no override file.
	ReloadMissing
	// ReloadCurrent: pfm's override, built from today's remote manifest.
	ReloadCurrent
	// ReloadStale: pfm's override, built from another remote manifest.
	ReloadStale
	// ReloadForeign: an override that is not pfm's.
	ReloadForeign
	// ReloadUnsplicable: the override is missing or stale and the remote manifest cannot take pfm's rule (no
	// [[rules]] header, or not valid TOML once spliced), so none can be written.
	ReloadUnsplicable
)

func (state ReloadRuleState) String() string {
	return [...]string{"no-remote", "missing", "current", "stale", "foreign", "unsplicable"}[state]
}

// rulesHeader matches a line that is the rules array-of-tables header in any valid TOML spelling: a bare, "basic" or
// 'literal' key, with spaces or tabs around it and the brackets, and a trailing comment.
// shortcut: a line inside a multi-line string reading like the header also matches, and an escaped basic key
// ("\u0072ules") does not; upgrade to a TOML token position when Herdr ships one.
var rulesHeader = lazyregexp.MustCompile(`(?m)^[ \t]*\[\[[ \t]*(rules|"rules"|'rules')[ \t]*\]\][ \t]*(#.*)?$`)

// BuildReloadOverride is the remote manifest with pfm's rule inserted before its first rules header line, under pfm's marker line.
// A CRLF manifest is written with LF endings: TOML reads both alike, and the marker keeps the raw manifest's sha256.
func BuildReloadOverride(remote []byte) ([]byte, error) {
	sum := sha256.Sum256(remote)
	remote = bytes.ReplaceAll(remote, []byte("\r\n"), []byte("\n"))
	loc := rulesHeader.FindIndex(remote)
	if loc == nil {
		return nil, errors.New("build the Claude override: the remote manifest has no [[rules]] line")
	}
	var out bytes.Buffer
	out.WriteString(reloadMarkerHead + hex.EncodeToString(sum[:]) + reloadMarkerTail + "\n")
	out.Write(remote[:loc[0]])
	out.WriteString(reloadRule)
	out.Write(remote[loc[0]:])
	var parsed map[string]any
	if _, err := toml.Decode(out.String(), &parsed); err != nil {
		return nil, fmt.Errorf("build the Claude override: the result is not valid TOML: %w", err)
	}
	return out.Bytes(), nil
}

// readReloadRule also returns the remote bytes it hashed.
func readReloadRule(home string, env paths.Env) (state ReloadRuleState, override string, remote []byte, err error) {
	override, err = paths.HerdrClaudeOverride(home, env)
	if err != nil {
		return state, "", nil, err
	}
	manifest, err := paths.HerdrClaudeRemoteManifest(home, env)
	if err != nil {
		return state, override, nil, err
	}
	remote, err = os.ReadFile(manifest)
	if errors.Is(err, fs.ErrNotExist) {
		return ReloadNoRemote, override, nil, nil
	}
	if err != nil {
		return state, override, nil, fmt.Errorf("read Herdr's Claude manifest %s: %w", manifest, err)
	}
	current, err := os.ReadFile(override)
	if errors.Is(err, fs.ErrNotExist) {
		return ReloadMissing, override, remote, nil
	}
	if err != nil {
		return state, override, remote, fmt.Errorf("read Herdr's Claude override %s: %w", override, err)
	}
	marked := reloadMarkerSum(current)
	if marked == nil {
		return ReloadForeign, override, remote, nil
	}
	sum := sha256.Sum256(remote)
	if string(marked) == hex.EncodeToString(sum[:]) {
		return ReloadCurrent, override, remote, nil
	}
	return ReloadStale, override, remote, nil
}

// InspectReloadRule reports the override's state and its path; a missing or stale override whose remote manifest
// BuildReloadOverride rejects is ReloadUnsplicable, returned with BuildReloadOverride's error, so a caller reads the
// state before the error.
func InspectReloadRule(home string, env paths.Env) (ReloadRuleState, string, error) {
	state, override, remote, err := readReloadRule(home, env)
	if err == nil && (state == ReloadMissing || state == ReloadStale) {
		if _, buildErr := BuildReloadOverride(remote); buildErr != nil {
			return ReloadUnsplicable, override, buildErr
		}
	}
	return state, override, err
}

// reloadManifestsTimeout bounds Herdr's answer to a manifest reload, which re-reads and compiles every agent manifest:
// on a loaded host it ran past the reporter's 1 s ioTimeout, so the install reported a reload Herdr went on to do.
// The caller's deadline still wins (a SessionStart hook's).
const reloadManifestsTimeout = 10 * time.Second

// sendReloadManifests asks a running Herdr to reload its manifests; a socket file nothing listens on means none runs.
func sendReloadManifests(ctx context.Context, env paths.Env) error {
	socket, err := paths.HerdrServerSocket(env)
	if err != nil {
		return err
	}
	if _, err := os.Stat(socket); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("inspect Herdr socket %s: %w", socket, err)
	}
	_, err = callOneWithin(ctx, socket, []byte(reloadManifests), reloadManifestsTimeout)
	if SocketGone(err) {
		return nil
	}
	return err
}

// SyncReloadRule writes the override when it is missing or stale and tells Herdr to reload. It returns the state it found.
func SyncReloadRule(ctx context.Context, home string, env paths.Env) (ReloadRuleState, bool, error) {
	state, override, remote, err := readReloadRule(home, env)
	if err != nil || (state != ReloadMissing && state != ReloadStale) {
		return state, false, err
	}
	built, err := BuildReloadOverride(remote)
	if err != nil {
		return state, false, err
	}
	if err := os.MkdirAll(filepath.Dir(override), 0o755); err != nil {
		return state, false, fmt.Errorf("create %s: %w", filepath.Dir(override), err)
	}
	if err := atomicfile.Write(override, built, 0o644); err != nil {
		return state, false, fmt.Errorf("write %s: %w", override, err)
	}
	if err := sendReloadManifests(ctx, env); err != nil {
		return state, true, fmt.Errorf(
			"%s is written and Herdr loads it at its next start; telling the running Herdr to reload failed: %w",
			override,
			err,
		)
	}
	return state, true, nil
}

// RemoveReloadRule deletes pfm's override (never a foreign one) and tells Herdr to reload.
func RemoveReloadRule(ctx context.Context, home string, env paths.Env) (bool, error) {
	owned, override, err := OwnsReloadOverride(home, env)
	if err != nil || !owned {
		return false, err
	}
	if err := os.Remove(override); err != nil {
		return false, fmt.Errorf("remove %s: %w", override, err)
	}
	if err := sendReloadManifests(ctx, env); err != nil {
		return true, fmt.Errorf(
			"%s is removed and Herdr drops it at its next start; telling the running Herdr to reload failed: %w",
			override,
			err,
		)
	}
	return true, nil
}

// reloadMarkerSum is the remote sha256 named by pfm's marker on the override's first line, nil when the
// override carries no marker (not pfm's).
func reloadMarkerSum(override []byte) []byte {
	first, _, _ := bytes.Cut(override, []byte("\n"))
	match := reloadMarker.FindSubmatch(first)
	if match == nil {
		return nil
	}
	return match[1]
}

// OwnsReloadOverride reports whether the override at its path is pfm's (carries pfm's marker), whatever Herdr's
// remote manifest holds; a missing override is not owned.
func OwnsReloadOverride(home string, env paths.Env) (bool, string, error) {
	override, err := paths.HerdrClaudeOverride(home, env)
	if err != nil {
		return false, "", err
	}
	current, err := os.ReadFile(override)
	if errors.Is(err, fs.ErrNotExist) {
		return false, override, nil
	}
	if err != nil {
		return false, override, fmt.Errorf("read Herdr's Claude override %s: %w", override, err)
	}
	return reloadMarkerSum(current) != nil, override, nil
}
