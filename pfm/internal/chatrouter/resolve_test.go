package chatrouter

import (
	"testing"
)

// A command that streams is given the address crosschat answers to: the name typed where it knows it, else the
// session of the chat found by it, else that chat's id.
func TestLocatedNamesAChatAsCrosschatKnowsIt(t *testing.T) {
	unknown := FakeAnswer{Exit: codeNoSuchChat, Text: "crosschat: no chat w1"}
	for _, test := range []struct {
		name    string
		answers []FakeAnswer
		want    string
	}{
		{name: "a name crosschat knows", answers: []FakeAnswer{{JSON: map[string]any{"chat_id": "c1"}}}, want: "w1"},
		{
			name:    "its session",
			answers: []FakeAnswer{unknown, {JSON: map[string]any{"chat_id": "c1", "session_id": "s-1"}}},
			want:    "s-1",
		},
		{name: "a chat without one", answers: []FakeAnswer{unknown, {JSON: map[string]any{"chat_id": "c1"}}}, want: "c1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			verbs, _ := over(t, acting(t), test.answers...)
			server, err := verbs.connect(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer server.close()
			if got, err := verbs.located(t.Context(), server, "w1"); err != nil || got != test.want {
				t.Errorf("located = %q, %v; want %q", got, err, test.want)
			}
		})
	}
}
