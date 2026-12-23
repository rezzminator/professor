package store

import (
	"cmp"
	"context"
	"slices"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/naming"
)

// CachedCounts separates explicit kills from rows omitted because
// they are empty or background; compose adds them to the counts of the rows
// it builds (compose.Input.CachedCounts).
type CachedCounts struct {
	Killed     int
	Suppressed int
}

// LiveClaims names the chats compose shows as live rows
// (compose.Output.LiveClaims), which it never draws as resumable; nor are
// they counted, since compose counts their live rows itself.
type LiveClaims struct {
	// Transcripts holds Claude session ids.
	Transcripts map[string]struct{}
	// Rollouts holds Codex thread ids; a lineage is claimed when its root or
	// any member is.
	Rollouts map[string]struct{}
}

// HiddenChats is every chat DefaultCandidates left out of the default view,
// each by the ids a live row can claim it under.
type HiddenChats []hiddenChat

type hiddenChat struct {
	engine pfmengine.ID
	root   string
	// members holds a Codex lineage's thread ids, nil for a Claude chat.
	members []string
	killed  bool
}

// Counts totals the hidden chats, killed apart from empty or background,
// leaving out every chat claims names: compose counts a live row itself.
func (hidden HiddenChats) Counts(claims LiveClaims) CachedCounts {
	var counts CachedCounts
	for index := range hidden {
		chat := &hidden[index]
		if chat.claimed(claims) {
			continue
		}
		if chat.killed {
			counts.Killed++
		} else {
			counts.Suppressed++
		}
	}
	return counts
}

func (chat *hiddenChat) claimed(claims LiveClaims) bool {
	claimed := claims.Transcripts
	if chat.engine == pfmengine.Codex {
		claimed = claims.Rollouts
	}
	if len(claimed) == 0 {
		return false
	}
	if _, live := claimed[chat.root]; live {
		return true
	}
	return slices.ContainsFunc(chat.members, func(member string) bool {
		_, live := claimed[member]
		return live
	})
}

// DefaultView is what DefaultCandidates reads: the default view's resumable
// chats newest first, the chats it hides, and the kills both were judged by.
type DefaultView struct {
	Transcripts []Transcript
	Rollouts    []Rollout
	Hidden      HiddenChats
	Killed      []Killed
}

// DefaultCandidates reads the rows capable of appearing in the default view:
// every resumable Claude chat and Codex conversation that is not killed, empty
// or background, by the predicates compose applies. The kills are read once,
// so the frame cannot disagree with itself.
func (s *Store) DefaultCandidates(ctx context.Context) (DefaultView, error) {
	killed, err := s.KilledChats(ctx)
	if err != nil {
		return DefaultView{}, err
	}
	view := DefaultView{Killed: killed}
	if err := s.defaultTranscripts(ctx, &view); err != nil {
		return DefaultView{}, err
	}
	if err := s.defaultRollouts(ctx, &view); err != nil {
		return DefaultView{}, err
	}
	return view, nil
}

// defaultTranscripts sorts the Claude chats into view. A label-killed chat is
// hidden as killed, never as suppressed, as compose's countOmitted tests
// row.Killed first: killed is dead, empty or not. A superseded segment is no
// chat of its own and counts nowhere.
func (s *Store) defaultTranscripts(ctx context.Context, view *DefaultView) error {
	transcripts, err := s.Transcripts(ctx)
	if err != nil {
		return err
	}
	killed := make(map[string]struct{}, len(view.Killed))
	for index := range view.Killed {
		killed[view.Killed[index].ID] = struct{}{}
	}
	for index := range transcripts {
		transcript := &transcripts[index]
		if transcript.Superseded {
			continue
		}
		_, dead := killed[transcript.UUID]
		dead = dead || naming.LabelKilled(transcript.Label())
		if dead || transcript.IsBG || transcript.Size <= 0 || transcript.PromptCount <= 0 {
			view.Hidden = append(view.Hidden, hiddenChat{engine: pfmengine.Claude, root: transcript.UUID, killed: dead})
			continue
		}
		view.Transcripts = append(view.Transcripts, *transcript)
	}
	slices.SortFunc(view.Transcripts, func(left, right Transcript) int {
		return cmp.Or(
			cmp.Compare(right.EffectiveActivityNS(), left.EffectiveActivityNS()),
			cmp.Compare(left.UUID, right.UUID),
		)
	})
	return nil
}

func (s *Store) defaultRollouts(ctx context.Context, view *DefaultView) error {
	lineages, _, err := s.codexLineages(ctx)
	if err != nil {
		return err
	}
	cxNames, err := s.CxNames(ctx)
	if err != nil {
		return err
	}
	// Anything but a derived engine.Claude counts. An engine derives empty when neither
	// index table claims the id, and an empty engine means "killed whatever the
	// engine" everywhere else in the tree (compose.go:665) — a kill must not
	// quietly lapse because the row that named its engine was pruned.
	killedByID := make(map[string]Killed, len(view.Killed))
	for _, killed := range view.Killed {
		if killed.Engine != pfmengine.Claude {
			killedByID[killed.ID] = killed
		}
	}
	for index := range lineages {
		lineage := &lineages[index]
		dead := codexLineageKilled(*lineage, killedByID) || codexLineageLabelKilled(*lineage, cxNames)
		if dead || codexLineageSuppressed(*lineage) {
			view.Hidden = append(view.Hidden, hiddenChat{
				engine: pfmengine.Codex, root: lineage.RootID, members: lineage.MemberIDs, killed: dead,
			})
			continue
		}
		view.Rollouts = append(view.Rollouts, lineage.Newest)
	}
	slices.SortFunc(view.Rollouts, func(left, right Rollout) int {
		return cmp.Or(cmp.Compare(right.MTimeNS, left.MTimeNS), cmp.Compare(left.LineageRoot, right.LineageRoot))
	})
	return nil
}
