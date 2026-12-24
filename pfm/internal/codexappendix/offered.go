package codexappendix

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
)

// ErrNativeHookRevoked marks a handler whose recorded trust its operator took back.
var ErrNativeHookRevoked = errors.New("operator revoked hook trust")

// OfferedHookTrusts judges handlers another program wrote, with one discovery.
// Per handler: Trusted when Codex trusts the hash the receipt records;
// ErrNativeHookDisabled or ErrNativeHookRevoked when the operator turned it off
// or took that trust back; neither when RegisterHookTrusts may be asked to
// trust it, an unlisted handler included, so that call reports it. An error is
// a discovery or receipt that could not be read.
func OfferedHookTrusts(ctx context.Context, binary, account string, handlers []Handler) ([]HandlerTrust, error) {
	physical, err := filepath.EvalSymlinks(account)
	if err != nil {
		return nil, fmt.Errorf("resolve Codex account %s: %w", account, err)
	}
	// The receipt is read first: a trust another process records meanwhile is
	// then absent here, never read as one the operator took back.
	receipt, err := readHookReceipt(physical)
	if err != nil {
		return nil, err
	}
	discovered, _, err := discoverUserHooks(ctx, binary, physical)
	if err != nil {
		return nil, err
	}
	states := make([]HandlerTrust, len(handlers))
	for index, handler := range handlers {
		states[index].Handler = handler
		found := matchHandler(discovered, handler)
		if len(found) != 1 {
			continue
		}
		h := found[0]
		recorded := h.CurrentHash != "" && receipt[h.Key] == h.CurrentHash
		switch {
		case !h.Enabled:
			states[index].Err = ErrNativeHookDisabled
		case recorded && h.TrustStatus == trustedState:
			states[index].Trusted = true
		case recorded:
			states[index].Err = ErrNativeHookRevoked
		}
	}
	return states, nil
}

// discoverUserHooks is what Codex's hooks/list answers for the account at
// physical, narrowed to the user handlers of its own hooks.json, and that
// file's resolved path.
func discoverUserHooks(ctx context.Context, binary, physical string) ([]hook, string, error) {
	expectedSource, err := filepath.EvalSymlinks(filepath.Join(physical, "hooks.json"))
	if err != nil {
		return nil, "", fmt.Errorf("resolve hooks.json of Codex account %s: %w", physical, err)
	}
	raw, err := rpc(ctx, binary, physical, "hooks/list", map[string]any{rpcCWDsKey: []string{physical}})
	if err != nil {
		return nil, "", fmt.Errorf("list hooks of Codex account %s: %w", physical, err)
	}
	var listed struct {
		Data []struct {
			Hooks []hook `json:"hooks"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &listed); err != nil {
		return nil, "", fmt.Errorf("decode hook discovery of Codex account %s: %w", physical, err)
	}
	var own []hook
	for _, group := range listed.Data {
		for index := range group.Hooks {
			h := group.Hooks[index]
			// A source that does not resolve is not this account's hooks.json.
			if source, err := filepath.EvalSymlinks(h.SourcePath); err == nil && source == expectedSource &&
				h.Source == "user" {
				own = append(own, h)
			}
		}
	}
	return own, expectedSource, nil
}

// matchHandler is every discovered hook with exactly the handler's command,
// matcher and event.
func matchHandler(discovered []hook, handler Handler) []hook {
	var found []hook
	for index := range discovered {
		h := discovered[index]
		if h.Command == handler.Command && h.Matcher == handler.Matcher && h.EventName == handler.Event {
			found = append(found, h)
		}
	}
	return found
}
