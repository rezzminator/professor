package themesync

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestHerdrClientStartIsTheLastStartLineOfItsLogTail: the identity of a
// session's client is the last app.startup line, "" for an absent log or one
// with no start, attached once a handshake follows that start, and an
// unreadable log is an error.
func TestHerdrClientStartIsTheLastStartLineOfItsLogTail(t *testing.T) {
	dir := t.TempDir()
	start := func(n string) string {
		return "2026-12-14T09:43:0" + n + ".5Z  INFO herdr::logging: herdr starting event=\"app.startup\" subsystem=\"client\" pid=" + n + "\n"
	}
	other := "2026-12-14T09:43:09.9Z  INFO herdr: event=\"app.tick\"\n"
	handshake := "2026-12-14T09:43:09.6Z  INFO herdr::client::handshake: endpoint handshake succeeded generation=1\n"
	big := strings.Repeat(other, herdrClientTail/len(other)+10)
	for _, tc := range []struct {
		name, content, want string
		attached            bool
	}{
		{"two starts", start("1") + other + start("2") + other, strings.TrimSuffix(start("2"), "\n"), false},
		{"no start", other, "", false},
		{"a start before the bounded tail is out of reach", start("1") + big, "", false},
		{"a start inside the tail", big + start("3"), strings.TrimSuffix(start("3"), "\n"), false},
		{"a start then its handshake", start("1") + handshake + other, strings.TrimSuffix(start("1"), "\n"), true},
		{"a handshake before the last start", start("1") + handshake + start("2"), strings.TrimSuffix(start("2"), "\n"), false},
	} {
		log := filepath.Join(dir, "log")
		if err := os.WriteFile(log, []byte(tc.content), 0o644); err != nil {
			t.Fatal(err)
		}
		if got, attached, err := herdrClientStart(log); got != tc.want || attached != tc.attached || err != nil {
			t.Errorf("%s: herdrClientStart = %q, %t, %v; want %q, %t",
				tc.name, got, attached, err, tc.want, tc.attached)
		}
	}
	if got, attached, err := herdrClientStart(filepath.Join(dir, "absent")); got != "" || attached || err != nil {
		t.Errorf("absent log: %q, %t, %v; want an empty identity", got, attached, err)
	}
	if got, _, err := herdrClientStart(dir); got != "" || err == nil {
		t.Errorf("a directory as log: %q, %v; want an error", got, err)
	}
}
