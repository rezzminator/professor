package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestDefaultPluginsAddition: an explicit claude.plugins lacking an offered
// name gains it as a bare entry, every other key kept; a name listed in any
// form, or under a retired name renamed to it, is no addition; a file on the
// default list is never touched; an absent or unparsable file is an error.
func TestDefaultPluginsAddition(t *testing.T) {
	names := map[string]string{"forward-compaction": "handoff-compaction"}
	for _, tc := range []struct {
		name, file, want, wantErr string
		offer, added              []string
	}{
		{
			name:  "explicit list lacks the name",
			file:  `{"version":2,"claude":{"cache1h":true,"plugins":["auto-effort",{"id":"x@m","source":"o/r"}]}}`,
			offer: []string{"god-speed", "auto-effort"}, added: []string{"god-speed"},
			want: `{
  "claude": {
    "cache1h": true,
    "plugins": [
      "auto-effort",
      {
        "id": "x@m",
        "source": "o/r"
      },
      "god-speed"
    ]
  },
  "version": 2
}
`,
		},
		{name: "listed under another marketplace", file: `{"claude":{"plugins":["god-speed@elsewhere"]}}`, offer: []string{"god-speed"}},
		{name: "listed under its retired name", file: `{"claude":{"plugins":["forward-compaction"]}}`, offer: []string{"handoff-compaction"}},
		{name: "default list", file: `{"version":2,"claude":{"cache1h":true}}`, offer: []string{"god-speed"}},
		{name: "null list", file: `{"claude":{"plugins":null}}`, offer: []string{"god-speed"}},
		{
			name: "empty list", file: `{"claude":{"plugins":[]}}`, offer: []string{"god-speed"}, added: []string{"god-speed"},
			want: "{\n  \"claude\": {\n    \"plugins\": [\n      \"god-speed\"\n    ]\n  }\n}\n",
		},
		{
			name: "bad entry", file: `{"claude":{"plugins":[7]}}`, offer: []string{"god-speed"},
			wantErr: "config {path}: claude.plugins[0] must be a plugin id string or an {\"id\",\"source\"} object, got 7",
		},
		{
			name: "unparsable", file: `{"claude":`, offer: []string{"god-speed"},
			wantErr: "parse config {path} at byte 10: unexpected end of JSON input",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), FileName)
			if err := os.WriteFile(path, []byte(tc.file), 0o600); err != nil {
				t.Fatal(err)
			}
			content, added, err := DefaultPluginsAddition(path, tc.offer, names)
			if tc.wantErr != "" {
				want := strings.ReplaceAll(tc.wantErr, "{path}", path)
				if err == nil || err.Error() != want {
					t.Fatalf("err = %v, want %s", err, want)
				}
				return
			}
			if err != nil || string(content) != tc.want || !slices.Equal(added, tc.added) {
				t.Fatalf("%s: content %q, added %v, err %v\nwant %q, %v", path, content, added, err, tc.want, tc.added)
			}
		})
	}
	if _, _, err := DefaultPluginsAddition(
		filepath.Join(t.TempDir(), FileName),
		[]string{"god-speed"},
		nil,
	); !errors.Is(
		err,
		fs.ErrNotExist,
	) {
		t.Fatalf("absent file: err = %v, want fs.ErrNotExist", err)
	}
}
