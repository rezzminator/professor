package fleet

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/codexmeta"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// Data is the index DB's side of one scan: every indexed chat the view can
// compose, plus the operator's kills.
type Data struct {
	Transcripts []store.Transcript
	Rollouts    []store.Rollout
	// Conversations are those Rollouts form; nil when a load did not resolve
	// them, and compose does.
	Conversations    *store.CodexConversations
	OpenCodeSessions []store.OpenCodeSession
	OMPSessions      []store.OMPSession
	CxNames          map[string]string
	Killed           []store.Killed
	// Spaces is each indexed chat's recorded space by every id its rows carry
	// (`pfm chat space`, store.Store.ChatSpaces).
	Spaces map[string]string
	// CachedCounts, when set, carries the default view's killed/suppressed
	// totals — LoadDefaultData reads only the default view's candidates, so
	// compose cannot count the hidden chats from the rows it was given.
	CachedCounts *store.CachedCounts
	// Hidden is the chats CachedCounts totals, for a recount around live rows.
	Hidden store.HiddenChats
}

// LoadData reads every indexed chat — the all and killed views.
func LoadData(ctx context.Context, database *store.Store) (Data, error) {
	transcripts, err := database.Transcripts(ctx)
	if err != nil {
		return Data{}, err
	}
	rollouts, conversations, err := database.CodexRollouts(ctx)
	if err != nil {
		return Data{}, err
	}
	openCodeSessions, err := database.OpenCodeSessions(ctx)
	if err != nil {
		return Data{}, err
	}
	ompSessions, err := database.OMPSessions(ctx)
	if err != nil {
		return Data{}, err
	}
	cxNames, err := database.CxNames(ctx)
	if err != nil {
		return Data{}, err
	}
	killed, err := database.KilledChats(ctx)
	if err != nil {
		return Data{}, err
	}
	spaces, err := database.ChatSpaces(ctx)
	if err != nil {
		return Data{}, err
	}
	return Data{
		Transcripts:      transcripts,
		Rollouts:         rollouts,
		Conversations:    conversations,
		OpenCodeSessions: openCodeSessions,
		OMPSessions:      ompSessions,
		CxNames:          cxNames,
		Killed:           killed,
		Spaces:           spaces,
	}, nil
}

// LoadDefaultData reads the default view's resume candidates: every chat
// not killed, empty or background, the hidden ones only counted.
func LoadDefaultData(ctx context.Context, database *store.Store) (Data, error) {
	view, err := database.DefaultCandidates(ctx)
	if err != nil {
		return Data{}, err
	}
	counts := view.Hidden.Counts(store.LiveClaims{})
	// DefaultCandidates covers Claude and Codex alone: the OpenCode mirror and the
	// omp sessions are read whole, and compose filters them itself.
	openCodeSessions, err := database.OpenCodeSessions(ctx)
	if err != nil {
		return Data{}, err
	}
	ompSessions, err := database.OMPSessions(ctx)
	if err != nil {
		return Data{}, err
	}
	cxNames, err := database.CxNames(ctx)
	if err != nil {
		return Data{}, err
	}
	spaces, err := database.ChatSpaces(ctx)
	if err != nil {
		return Data{}, err
	}
	return Data{
		Transcripts:      view.Transcripts,
		Rollouts:         view.Rollouts,
		OpenCodeSessions: openCodeSessions,
		OMPSessions:      ompSessions,
		CxNames:          cxNames,
		Killed:           view.Killed,
		Spaces:           spaces,
		CachedCounts:     &counts,
		Hidden:           view.Hidden,
	}, nil
}

// EnrichLive adds the index rows a default load left out but a live chat
// needs: the transcript behind every crumb and agent, and the whole rollout
// lineage behind every live Codex process.
func EnrichLive(
	ctx context.Context,
	database *store.Store,
	data Data,
	live gather.Snapshot,
) (Data, error) {
	transcriptIDs := make(map[string]int, len(data.Transcripts))
	for index := range data.Transcripts {
		transcript := data.Transcripts[index]
		transcriptIDs[transcript.UUID] = index
	}
	wantedTranscripts := make(map[string]struct{})
	for _, crumb := range live.Crumbs {
		id := strings.TrimSuffix(
			filepath.Base(crumb.TranscriptPath),
			filepath.Ext(crumb.TranscriptPath),
		)
		if id != "" {
			wantedTranscripts[id] = struct{}{}
		}
	}
	for _, agent := range live.Agents {
		if agent.SessionID != "" {
			wantedTranscripts[agent.SessionID] = struct{}{}
		}
	}
	// Each live chat's whole continued-in chain is loaded, not just the id
	// its crumb or agent names: Claude moves a running chat into a background
	// job under a new session id while the host keeps the old one, and
	// followContinuations can only follow the handoff to a successor it was
	// given.
	for id := range wantedTranscripts {
		if err := loadChain(ctx, database, &data, transcriptIDs, id); err != nil {
			return Data{}, err
		}
	}

	rolloutIDs := make(map[string]struct{}, len(data.Rollouts))
	for index := range data.Rollouts {
		rollout := data.Rollouts[index]
		rolloutIDs[rollout.ID] = struct{}{}
	}
	for _, process := range live.Codex {
		id := rolloutIDFromPath(process.RolloutPath)
		if id == "" {
			continue
		}
		if _, found := rolloutIDs[id]; found {
			continue
		}
		family, err := database.RolloutLineage(ctx, id)
		if err != nil {
			return Data{}, err
		}
		for index := range family {
			rollout := family[index]
			if _, found := rolloutIDs[rollout.ID]; found {
				continue
			}
			data.Rollouts, data.Conversations = append(data.Rollouts, rollout), nil
			rolloutIDs[id] = struct{}{}
			rolloutIDs[rollout.ID] = struct{}{}
		}
	}
	return data, nil
}

// loadChain adds id's transcript and every continued-in successor the data
// lacks, indexing each in loaded; it stops at an id the store does not hold
// and at any cycle.
func loadChain(ctx context.Context, database *store.Store, data *Data, loaded map[string]int, id string) error {
	seen := make(map[string]struct{})
	for id != "" {
		if _, cycle := seen[id]; cycle {
			return nil
		}
		seen[id] = struct{}{}
		index, found := loaded[id]
		if !found {
			transcript, stored, err := database.Transcript(ctx, id)
			if err != nil {
				return err
			}
			if !stored {
				return nil
			}
			data.Transcripts = append(data.Transcripts, transcript)
			index = len(data.Transcripts) - 1
			loaded[id] = index
		}
		id = data.Transcripts[index].ContinuedIn
	}
	return nil
}

// rolloutIDFromPath strips a rollout file name down to its thread id:
// rollout-2026-01-02T03-04-05-<id>.jsonl → <id> (codexmeta.RolloutID).
// An empty path — a rollout-less Codex process, the normal shape since Codex
// 0.146.1 — has no id; filepath.Base would answer ".".
func rolloutIDFromPath(path string) string {
	if path == "" {
		return ""
	}
	return codexmeta.RolloutID(filepath.Base(path))
}
