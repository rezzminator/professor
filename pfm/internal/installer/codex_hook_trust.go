package installer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/codexappendix"
	"github.com/rezzminator/professor/pfm/internal/enginesync"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// ruleHookName prefixes the transcript name of a rule-delivery hook.
const ruleHookName = "rule-delivery-"

// The Codex hook events a rule-delivery entry hangs on.
const (
	ruleEventSessionStart = "SessionStart"
	ruleEventPreToolUse   = "PreToolUse"
	ruleEventPostToolUse  = "PostToolUse"
	ruleEventPostCompact  = "PostCompact"
)

// codexRuleHooks are the entries `engine-sync global` writes into a Codex
// home's hooks.json to deliver path-scoped rules
// (plugins/engine-sync/docs/interface.md § Path-scoped rules), byte for byte:
// pfm trusts these commands and no other, so one engine-sync writes
// differently stays untrusted.
func codexRuleHooks(env paths.Env, home, codexHome, claudeDir string) []ExpectedHook {
	// Not cmdparse.Quote: the bytes are engine-sync's own quoting.
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'" }
	command := quote(enginesync.StablePath(env, home)) + " hook codex rules " + quote(codexHome) + " " +
		quote(paths.PhysicalPath(claudeDir)) + "; exit 0"
	state := env.Get("ENGINE_SYNC_STATE")
	if !filepath.IsAbs(state) {
		base := env.Get("XDG_STATE_HOME")
		if !filepath.IsAbs(base) {
			base = filepath.Join(home, ".local", "state")
		}
		state = filepath.Join(base, "engine-sync")
	}
	waiting := `[ -z "$(ls -A ` + quote(filepath.Join(state, "rules", "waiting")) + ` 2>/dev/null)" ] || `
	rows := []struct{ event, matcher, prefix string }{
		{ruleEventSessionStart, "", ""},
		{ruleEventPreToolUse, codexToolMatcher, ""},
		{ruleEventPostToolUse, codexToolMatcher, waiting},
		{ruleEventPostCompact, "", ""},
	}
	hooks := make([]ExpectedHook, 0, len(rows))
	for _, row := range rows {
		hooks = append(hooks, ExpectedHook{
			Target:  hookTargetCodex,
			Event:   row.event,
			Matcher: row.matcher,
			Command: row.prefix + command,
			Name:    ruleHookName + row.event,
		})
	}
	return hooks
}

// carriedRuleHooks are the rule-delivery entries the account's hooks.json
// holds. Every configured home's spelling counts: homes sharing one hooks.json
// hold the entry engine-sync wrote for the last of them. A missing file, or an
// engine-sync that writes no such entry, carries none.
func (installer *engine) carriedRuleHooks(account string) ([]ExpectedHook, error) {
	path := filepath.Join(account, "hooks.json")
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s for the rule hooks: %w", path, err)
	}
	var document map[string]any
	if err := json.Unmarshal(raw, &document); err != nil {
		installer.skip("rule hook trust not recorded: invalid Codex hooks JSON at " + path + ": " + err.Error())
		return nil, nil
	}
	var carried []ExpectedHook
	for _, codexHome := range installer.codexHomes() {
		for _, hook := range codexRuleHooks(
			installer.env(), installer.options.Home, codexHome, installer.options.ConfigDir,
		) {
			if codexHookHandlerCount(document, hook) > 0 {
				carried = append(carried, hook)
			}
		}
	}
	installer.reportUnmatchedRuleHooks(path, document, carried)
	return carried, nil
}

// reportUnmatchedRuleHooks names each event whose rule-delivery entry is none
// this pfm expects: it stays untrusted, and only this line says so.
func (installer *engine) reportUnmatchedRuleHooks(path string, document map[string]any, carried []ExpectedHook) {
	matched := map[string]bool{}
	for _, hook := range carried {
		matched[hook.Event] = true
	}
	events, _ := document["hooks"].(map[string]any)
	for _, event := range []string{
		ruleEventSessionStart, ruleEventPreToolUse, ruleEventPostToolUse, ruleEventPostCompact,
	} {
		raw, err := json.Marshal(events[event])
		if err != nil {
			installer.skip("rule hook " + event + " of " + path + " not read: " + err.Error())
			continue
		}
		if !matched[event] && strings.Contains(string(raw), " hook codex rules ") {
			installer.skip("rule hook trust not recorded for " + event + " in " + path +
				": its command is not the one this pfm expects of engine-sync")
		}
	}
}

// wireCodexHookTrust records or removes, per physical account, Codex's trust
// of the handlers wireHandlerTrust names.
func (installer *engine) wireCodexHookTrust(carriesHook map[string][]ExpectedHook) error {
	if _, err := codexOwnedHooks(installer.options.Home); err != nil {
		return err
	}
	seenAccounts := map[string]bool{}
	for _, account := range installer.codexHomes() {
		physical := physicalSettingsPath(account)
		if seenAccounts[physical] {
			continue
		}
		seenAccounts[physical] = true
		if err := installer.wireHandlerTrust(account, carriesHook); err != nil {
			//nolint:staticcheck // Codex is a product name.
			failure := fmt.Errorf(
				"Codex hook trust for %s: %w",
				account,
				err,
			)
			installer.deferFailure(installer.fail(failure))
		}
	}
	return nil
}

// wireHandlerTrust trusts, quietly, every handler the account's hooks.json
// carries that pfm owns or engine-sync wrote for rule delivery. A trust Codex
// already holds for the exact handler is no change, so a repeat install stays
// changed=0; a handler its operator disabled is left alone, and so is a rule
// hook whose recorded trust its operator took back. Any other state of an
// owned handler, an unreadable one included, records the trust again, and that
// call reports its own error. The one receipt names both kinds, so an
// uninstall removes both.
func (installer *engine) wireHandlerTrust(account string, carriesHook map[string][]ExpectedHook) error {
	if installer.options.Mode == ModeUninstall {
		if !codexappendix.HookTrustRecorded(account) {
			return nil
		}
		return installer.change(
			"remove Codex hook trust "+account,
			func() error { return codexappendix.UnregisterHookTrust(account) },
		)
	}
	carried := carriesHook[physicalSettingsPath(filepath.Join(account, "hooks.json"))]
	// A rule-hook failure is returned only after pfm's own handlers are trusted.
	rules, rulesErr := installer.carriedRuleHooks(account)
	if len(carried) == 0 && len(rules) == 0 {
		return rulesErr
	}
	if installer.options.CodexBinary == "" {
		installer.skip("Codex hook trust not recorded for " + account +
			": no Codex binary configured — the hooks stay untrusted")
		return rulesErr
	}
	ctx := codexappendix.WithAppServerRunner(context.Background(), installer.processRunner())
	var untrusted []codexappendix.Handler
	judge := func(hooks []ExpectedHook, states []codexappendix.HandlerTrust) {
		for index, state := range states {
			name := hooks[index].Name
			switch {
			case state.Err == nil && state.Trusted:
				installer.ok(name + " hook trusted in " + account)
			case errors.Is(state.Err, codexappendix.ErrNativeHookDisabled):
				installer.skip(name + " hook trust in " + account + ": its operator disabled the handler, left alone")
			case errors.Is(state.Err, codexappendix.ErrNativeHookRevoked):
				installer.skip(name + " hook trust in " + account + ": its operator took the trust back, left alone")
			default:
				untrusted = append(untrusted, state.Handler)
			}
		}
	}
	handlers := func(hooks []ExpectedHook) []codexappendix.Handler {
		out := make([]codexappendix.Handler, 0, len(hooks))
		for _, hook := range hooks {
			out = append(out, codexHandler(hook))
		}
		return out
	}
	if len(carried) != 0 {
		judge(carried, codexappendix.NativeHookTrustStates(
			ctx, installer.options.CodexBinary, account, handlers(carried),
		))
	}
	if len(rules) != 0 {
		states, err := codexappendix.OfferedHookTrusts(ctx, installer.options.CodexBinary, account, handlers(rules))
		if err != nil {
			rulesErr = fmt.Errorf("read the rule hooks' trust in %s: %w", account, err)
		} else {
			judge(rules, states)
		}
	}
	if len(untrusted) == 0 {
		return rulesErr
	}
	return errors.Join(rulesErr, installer.change("trust Codex hooks "+account, func() error {
		if err := codexappendix.RegisterHookTrusts(
			ctx, installer.options.CodexBinary, account, untrusted,
		); err != nil {
			return fmt.Errorf("record Codex hook trust for %s: %w", account, err)
		}
		return nil
	}))
}
