package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// scheduledCrosschat is a crosschat that holds no kill, and one schedule waking the chat of session when named.
func scheduledCrosschat(session string) func(chatrouter.FakeCall) chatrouter.FakeAnswer {
	return func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
		switch call.Tool {
		case "ls":
			return chatrouter.FakeAnswer{JSON: map[string]any{"chats": []any{}}}
		case "schedule":
			rows := []any{}
			if session != "" {
				rows = append(rows, map[string]any{"schedule_id": 1, "to": "w1"})
			}
			return chatrouter.FakeAnswer{JSON: rows}
		case "resolve":
			return chatrouter.FakeAnswer{JSON: map[string]any{"chat_id": "c1", "session_id": session}}
		}
		return emptyCrosschat(call)
	}
}

func TestArchiveKeepsAChatWithASchedule(t *testing.T) {
	jailTest(t)
	values := jailPaths(t)
	const id = "11111111-1111-4111-8111-111111111111"
	source := filepath.Join(values.Roots[pfmengine.Claude][0], "-p", id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	database, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	err = database.Kill(context.Background(), store.Killed{ID: id, Engine: pfmengine.Claude, KilledAt: 42})
	if err := errors.Join(err, database.Close()); err != nil {
		t.Fatal(err)
	}
	serveCrosschat(t, scheduledCrosschat(id))
	var stdout, stderr bytes.Buffer
	code := run([]string{"archive", "--apply"}, &stdout, &stderr)
	if _, err := os.Stat(source); code != 0 || err != nil ||
		!strings.Contains(stdout.String(), "kept   "+id+": it has a schedule\n") {
		t.Fatalf(
			"code %d, transcript %v, stdout %q, stderr %q; want the scheduled chat kept",
			code,
			err,
			&stdout,
			&stderr,
		)
	}
}
