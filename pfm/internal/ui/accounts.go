package ui

import (
	"maps"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// Account roster helpers: pure functions over the id lists a snapshot carries, then the prompt cache each
// account's chats open on.

// defaultNewChatEngine is the first engine with an account, Claude when none has one.
func defaultNewChatEngine(claude, codex, openCode, omp []int) pfmengine.ID {
	switch {
	case len(normalizedAccountIDs(claude)) != 0:
		return pfmengine.Claude
	case len(normalizedAccountIDs(codex)) != 0:
		return pfmengine.Codex
	case len(normalizedAccountIDs(openCode)) != 0:
		return pfmengine.OpenCode
	case len(normalizedAccountIDs(omp)) != 0:
		return pfmengine.OMP
	}
	return pfmengine.Claude
}

func copyEmojis(values map[int]string) map[int]string {
	if len(values) == 0 {
		return nil
	}
	result := make(map[int]string, len(values))
	for id, emoji := range values {
		result[id] = emoji
	}
	return result
}

func positiveOr(value, fallback int) int {
	if value > 0 {
		return value
	}
	return fallback
}

func validAccount(account int, roster []int) int {
	ids := normalizedAccountIDs(roster)
	for _, id := range ids {
		if account == id {
			return account
		}
	}
	if len(ids) == 0 {
		return 0
	}
	return ids[0]
}

func normalizedAccountIDs(values []int) []int {
	if len(values) == 0 {
		return nil
	}
	result := make([]int, 0, len(values))
	seen := make(map[int]bool, len(values))
	for _, value := range values {
		if value > 0 && !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	return result
}

// defaultCache is the prompt cache a new chat on engine's account opens on: that account's last launch's, else
// the configured value for Claude and 1h, what omp does on a Claude subscription, for omp. Claude's account 1
// and omp's are two accounts, so each engine has a memory of its own.
func (model Model) defaultCache(engine pfmengine.ID, account int) bool {
	if engine == pfmengine.OMP {
		choice, chosen := model.remembered.OMPCache1H[account]
		return choice || !chosen
	}
	if choice, ok := model.cache1HByAccount[account]; ok {
		return choice
	}
	return model.cache1H
}

// openingCache is the prompt cache row's chat opens on: the one an omp chat was last started with, else the
// account's (defaultCache). A Claude chat's own goes with its recorded account (stepDefaults).
func (model Model) openingCache(row compose.Row, engine pfmengine.ID, account int) bool {
	if engine == pfmengine.OMP && (row.C1H || row.C5M) {
		return row.C1H
	}
	return model.defaultCache(engine, account)
}

// chooseCache keeps a new chat's cache choice for its engine alone.
func (model *Model) chooseCache(engine pfmengine.ID, account int, cache1H bool) {
	switch {
	case !pfmengine.OffersCache(engine):
	case engine == pfmengine.OMP:
		// Every copy of the Model shares the map.
		chosen := maps.Clone(model.remembered.OMPCache1H)
		if chosen == nil {
			chosen = make(map[int]bool, 1)
		}
		chosen[account] = cache1H
		model.remembered.OMPCache1H = chosen
	default:
		model.cache1H = cache1H
	}
}

// outcomeCache is the prompt cache the outcome's row starts under: the picker's for Claude, an omp chat's own.
func (model Model) outcomeCache() bool {
	if engine := rowEngine(model.outcomeRow.Kind); engine == pfmengine.OMP {
		return model.openingCache(model.outcomeRow, engine, model.ompPrimary)
	}
	return model.cache1H
}

// headerCache is the prompt cache of the account the header shows: omp's where no other engine has one.
func (model Model) headerCache() bool {
	if len(model.accountIDs)+len(model.codexAccountIDs)+len(model.openCodeAccountIDs) == 0 &&
		len(model.ompAccountIDs) != 0 {
		return model.defaultCache(pfmengine.OMP, model.ompPrimary)
	}
	return model.cache1H
}
