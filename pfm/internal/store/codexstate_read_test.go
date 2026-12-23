package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// L1-F4: skipping every generation is not the same as there being nothing to
// read — an all-unusable state store must be reported as an error, never as
// an empty Codex fleet, and each skip is visible on stderr. A read its context
// cancelled is no unusable generation: it comes back as the context's own
// error, with no skip line.
func TestReadCodexThreadsErrorsWhenEveryGenerationIsUnreadable(t *testing.T) {
	skip := func(generation int) string {
		return fmt.Sprintf("store: skip unusable Codex state generation {root}/state_%[1]d.sqlite: "+
			"open Codex state store \"{root}/state_%[1]d.sqlite\": sqlite database {root}/state_%[1]d.sqlite is a "+
			"file this test process did not write; a test that needs SQLite's own file calls testjail.DatabaseFiles\n",
			generation)
	}
	for _, test := range []struct {
		name string
		ctx  context.Context
		want string // threads | error | stderr
	}{
		{
			name: "every generation unreadable", ctx: context.Background(),
			want: "[]store.CodexThread(nil) | read Codex state: all 2 generation(s) were unreadable | " +
				skip(2) + skip(1),
		},
		{
			name: "a read the context cancelled", ctx: &cancelledAfterFirstCheck{Context: context.Background()},
			want: "[]store.CodexThread(nil) | context canceled | ",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			for _, name := range []string{"state_1.sqlite", "state_2.sqlite"} {
				if err := os.WriteFile(filepath.Join(root, name), []byte("not a database"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			files, err := CodexStateFiles(root)
			if err != nil {
				t.Fatalf("CodexStateFiles() error = %v", err)
			}
			if len(files) != 2 {
				t.Fatalf("CodexStateFiles() = %v, want 2 generations", files)
			}

			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			previousStderr := os.Stderr
			os.Stderr = writer
			threads, err := ReadCodexThreads(test.ctx, files)
			os.Stderr = previousStderr
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			logged, readErr := io.ReadAll(reader)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if err := reader.Close(); err != nil {
				t.Fatal(err)
			}
			if cancelled, ok := test.ctx.(*cancelledAfterFirstCheck); ok && !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v (context checked %d times), want context.Canceled", err, cancelled.checks)
			}

			if got := strings.ReplaceAll(
				fmt.Sprintf("%#v | %v | %s", threads, err, logged),
				root,
				"{root}",
			); got != test.want {
				t.Fatalf("threads | error | stderr = %q, want %q", got, test.want)
			}
		})
	}
}
