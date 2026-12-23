package codexappendix

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// A handler another program wrote is offered for trust unless the operator
// turned it off or took back the trust the receipt records.
func TestOfferedHookTrustsKeepsWhatTheOperatorRefused(t *testing.T) {
	for _, row := range []struct {
		name, status, receipt string
		enabled, trusted      bool
		refused               error
		alter                 func(own listedHook) []listedHook
	}{
		{name: "never recorded", status: "untrusted", enabled: true},
		{name: "trusted by hand, not recorded", status: "trusted", enabled: true},
		{name: "recorded for an older command", status: "modified", receipt: "sha256:older", enabled: true},
		{name: "recorded and trusted", status: "trusted", receipt: trustHash, enabled: true, trusted: true},
		{name: "recorded then taken back", status: "untrusted", receipt: trustHash, enabled: true, refused: ErrNativeHookRevoked},
		{name: "turned off", status: "untrusted", refused: ErrNativeHookDisabled},
		{name: "turned off while recorded and trusted", status: "trusted", receipt: trustHash, refused: ErrNativeHookDisabled},
		{
			name: "listed without a hash", status: "untrusted", receipt: "", enabled: true,
			alter: func(own listedHook) []listedHook { own.CurrentHash = ""; return []listedHook{own} },
		},
		{
			name: "listed twice", status: "trusted", receipt: trustHash, enabled: true,
			alter: func(own listedHook) []listedHook { return []listedHook{own, own} },
		},
		{
			name: "another source", status: "trusted", receipt: trustHash, enabled: true,
			alter: func(own listedHook) []listedHook { own.Source = "project"; return []listedHook{own} },
		},
		{
			name: "another file", status: "trusted", receipt: trustHash, enabled: true,
			alter: func(own listedHook) []listedHook {
				own.SourcePath = filepath.Dir(own.SourcePath) + "/other.json"
				return []listedHook{own}
			},
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			account, binary, _ := stageTrustAccount(t, func(account string) []listedHook {
				h := ownHook(account, row.status)
				h.Enabled = row.enabled
				if row.alter != nil {
					return row.alter(h)
				}
				return []listedHook{h}
			})
			if row.receipt != "" {
				writeReceiptFile(t, account, `{"`+account+`/hooks.json:session_start:0:0":"`+row.receipt+`"}`)
			}
			states, err := OfferedHookTrusts(context.Background(), binary, account, []Handler{ownHandler})
			if err != nil {
				t.Fatal(err)
			}
			if len(states) != 1 || states[0].Trusted != row.trusted || !errors.Is(states[0].Err, row.refused) ||
				(row.refused == nil && states[0].Err != nil) {
				t.Fatalf("states=%+v, want trusted=%t err=%v", states, row.trusted, row.refused)
			}
		})
	}
}
