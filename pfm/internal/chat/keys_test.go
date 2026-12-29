package chat

import "testing"

// TestKeyValidAcceptsTheKeysTmuxPresses keeps the tmux key-name gate from
// rejecting a key a caller can use or accepting a token tmux would type.
func TestKeyValidAcceptsTheKeysTmuxPresses(t *testing.T) {
	for _, key := range []string{
		"Enter", "Escape", "Tab", "BTab", "BSpace", "Space", "Up", "Down",
		"Left", "Right", "Home", "End", "PageUp", "PageDown", "F1", "F12",
		"C-c", "C-o", "M-x", "S-Tab", "C-M-a",
	} {
		if !KeyValid(key) {
			t.Fatalf("%q rejected, want it accepted", key)
		}
	}
	for _, key := range []string{"F0", "F13", "Esc", "Ctrl-C", "C-", ""} {
		if KeyValid(key) {
			t.Fatalf("%q accepted, want it rejected", key)
		}
	}
}

// TestKeysRequestValidatesNamesBeforeAnyChatIsAsked pins the refusal of a request with nothing to
// press or a word tmux would type, and that a literal request has no names to refuse.
func TestKeysRequestValidatesNamesBeforeAnyChatIsAsked(t *testing.T) {
	for _, test := range []struct {
		request KeysRequest
		want    string
	}{
		{KeysRequest{Keys: []string{"Enter", "C-c"}}, ""},
		{KeysRequest{Keys: []string{"Esc", "hi"}, Literal: true}, ""},
		{KeysRequest{Literal: true}, "keys must contain at least one key"},
		{
			KeysRequest{Keys: []string{"Enter", "Esc"}},
			`"Esc" is not a tmux key — tmux would type it as text; send it literal (--literal, MCP literal=true) ` +
				"to mean that, or use one of: " + KeyNames(),
		},
	} {
		if got := errText(test.request.Validate()); got != test.want {
			t.Errorf("Validate(%+v) = %q, want %q", test.request, got, test.want)
		}
	}
}

// errText is an error's text, "" for none.
func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
