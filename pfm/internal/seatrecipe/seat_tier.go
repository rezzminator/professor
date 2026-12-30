package seatrecipe

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/action"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/sessiontier"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// seatTier is a model and an effort, each "" when none is known.
type seatTier struct{ model, effort string }

// currentTier is the tier seat's chat runs on now: what Claude Code last told
// the statusline, the newest turn of a Codex rollout, the newest prompt of an
// OpenCode session, what an omp session restores. A chat none of them knows is
// the zero tier.
func currentTier(
	ctx context.Context,
	runtime pfmconfig.Runtime,
	seat fleetdb.Seat,
	env []string,
) (seatTier, error) {
	if seat.SessionID == "" {
		return seatTier{}, nil
	}
	switch pfmengine.ID(seat.Engine) {
	case pfmengine.Claude:
		record, err := sessiontier.ReadRecord(runtime.Paths.SIDDir, seat.SessionID)
		return seatTier{model: record.Model, effort: record.Level}, err
	case pfmengine.Codex:
		path, err := transcript.FindCodexHistory(ctx, CodexSeatHomes(runtime, env), seat.SessionID)
		if err != nil || path == "" {
			return seatTier{}, err
		}
		model, effort, err := transcript.CodexTier(ctx, path)
		return seatTier{model: model, effort: effort}, err
	case pfmengine.OpenCode:
		return openCodeTier(ctx, runtime.Paths.Roots[pfmengine.OpenCode], seat.SessionID)
	case pfmengine.OMP:
		path, err := transcript.FindOMPSession(OMPSeatHomes(runtime, env), seat.SessionID)
		if err != nil || path == "" {
			return seatTier{}, err
		}
		model, effort, err := transcript.OMPTier(path)
		return seatTier{model: model, effort: effort}, err
	}
	return seatTier{}, nil
}

func openCodeTier(ctx context.Context, roots []string, session string) (seatTier, error) {
	for _, root := range roots {
		rows, err := index.ReadOpenCodeSessionRows(ctx, root, session)
		if errors.Is(err, index.ErrNoOpenCodeStore) || errors.Is(err, index.ErrNoOpenCodeSession) {
			continue
		}
		if err != nil {
			return seatTier{}, err
		}
		for _, row := range slices.Backward(rows.Messages) {
			message, err := index.DecodeOpenCodeMessage(row.Data)
			if err != nil {
				return seatTier{}, err
			}
			if asked := message.Model; asked != nil && asked.ProviderID != "" && asked.ModelID != "" {
				return seatTier{model: asked.ProviderID + "/" + asked.ModelID, effort: asked.Variant}, nil
			}
		}
	}
	return seatTier{}, nil
}

// OMPSeatHomes is CodexSeatHomes for omp's agent directories.
func OMPSeatHomes(runtime pfmconfig.Runtime, env []string) []string {
	homes := slices.Clone(runtime.Paths.Roots[pfmengine.OMP])
	add := func(home string) {
		if home != "" && !slices.Contains(homes, home) {
			homes = append(homes, home)
		}
	}
	for _, account := range runtime.Config.OMPAccounts {
		add(account.Home)
	}
	add(recipeDirectory(pfmengine.OMP, env))
	return homes
}

// CodexSeatHomes is every Codex home a seat's rollout can be under: pfm's
// roots, the configured accounts' and the CODEX_HOME of its recipe's env.
func CodexSeatHomes(runtime pfmconfig.Runtime, env []string) []string {
	homes := slices.Clone(runtime.Paths.Roots[pfmengine.Codex])
	for _, home := range append(runtime.Config.CodexHomes(), lastEnvValue(env, "CODEX_HOME")) {
		if home != "" && !slices.Contains(homes, home) {
			homes = append(homes, home)
		}
	}
	return homes
}

// switchedFrom is the part of now the person switched to since the chat was
// launched on launched. A tier the launch did not name is not judged: nothing
// tells the engine's own default from a choice.
func (now seatTier) switchedFrom(engine pfmengine.ID, launched seatTier) seatTier {
	var switched seatTier
	if launched.model != "" && now.model != "" && !namesModel(engine, launched.model, now.model) {
		switched.model = now.model
	}
	if launched.effort != "" && now.effort != "" && !strings.EqualFold(launched.effort, now.effort) &&
		launchableEffort(engine, now.effort) {
		switched.effort = now.effort
	}
	return switched
}

func launchableEffort(engine pfmengine.ID, effort string) bool {
	var err error
	switch engine {
	case pfmengine.Claude:
		_, err = action.ClaudeEffort(effort)
	case pfmengine.Codex:
		_, err = action.CodexEffort(effort)
	case pfmengine.OMP:
		_, err = action.OMPEffort(effort)
	default:
		_, err = action.OpenCodeEffort(effort)
	}
	return err == nil
}

// namesModel reports whether launched, a --model word, is the model whose id
// is now. Claude takes an alias for the newest model of a family.
func namesModel(engine pfmengine.ID, launched, now string) bool {
	if engine != pfmengine.Claude {
		return launched == now
	}
	alias, marker := sessiontier.SplitMarker(strings.ToLower(launched))
	if _, current := sessiontier.SplitMarker(now); current != "" && marker == "" {
		return false // the wider context window was picked in the chat
	}
	switch {
	case strings.ContainsAny(alias, "0123456789"):
		return sessiontier.SameModel(launched, now)
	case alias == "default", alias == "best":
		return true // no id tells which model these are
	case alias == "opusplan":
		return strings.Contains(now, "opus") || strings.Contains(now, "sonnet")
	}
	return strings.Contains(now, alias)
}
