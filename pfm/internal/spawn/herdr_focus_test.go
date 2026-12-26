package spawn

import (
	"context"
	"testing"
)

func TestHerdrTerminalFocused(t *testing.T) {
	for _, test := range []struct {
		name, terminal string
		focusless      bool
		want           bool
		wantErr        string
	}{
		{name: "the focused one", terminal: "term-a", want: true},
		{name: "another one", terminal: "term-b"},
		{name: "one Herdr does not list", terminal: "term-c", wantErr: "terminal term-c is in no pane of Herdr's list"},
		{
			name: "a Herdr that says nothing of focus", terminal: "term-a", focusless: true,
			wantErr: "herdr pane.list does not say whether terminal term-a is focused",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			socket := servePlaceHerdr(t, &placeHerdr{
				panes: map[string]string{
					"wE:p1": "term-a",
					"wE:p2": "term-b",
				},
				focused:   "wE:p1",
				focusless: test.focusless,
			})
			got, err := HerdrTerminalFocused(context.Background(), socket, test.terminal)
			if message := errorText(err); got != test.want || message != test.wantErr {
				t.Fatalf(
					"HerdrTerminalFocused(%s) = %v, %q; want %v, %q",
					test.terminal,
					got,
					message,
					test.want,
					test.wantErr,
				)
			}
		})
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
