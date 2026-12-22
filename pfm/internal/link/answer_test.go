package link

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestAnswer(t *testing.T) {
	handlers := Handlers{
		Version: "0.103.0-alpha", Self: "devbox",
		List: func(repoName string, stderr io.Writer) ([]Chat, error) {
			if repoName == "broken" {
				fmt.Fprintln(stderr, "scan half done")
				return nil, errors.New("no store")
			}
			return []Chat{{Machine: "ignored", Name: "repo=" + repoName, State: "idle"}}, nil
		},
		Chat: func(args []string, origin Origin, stdout, stderr io.Writer) int {
			fmt.Fprintf(stdout, "ran %s from %+v\n", strings.Join(args, " "), origin)
			fmt.Fprint(stderr, "note\n")
			return 4
		},
		Update: func(_ context.Context, commit string) (UpdateResult, error) {
			switch commit {
			case "dirty":
				return UpdateResult{State: StateDirty, Files: 2}, nil
			case "boom":
				return UpdateResult{}, errors.New("make failed")
			}
			return UpdateResult{State: StateUpdated, Commit: commit}, nil
		},
	}
	base := `"protocol":1,"version":"0.103.0-alpha","self":"devbox"`
	rows := []struct {
		args       []string
		wantOut    string
		wantStderr string
		wantCode   int
	}{
		{args: []string{"--protocol", "1", "hello"}, wantOut: `{` + base + `}`},
		{
			args:    []string{"--protocol", "2", "chat", "last", "x"},
			wantOut: `{` + base + `,"error":"caller runs link protocol 2, this machine 1"}`,
		},
		{
			args:    []string{"--protocol", "1", "ls", "--all"},
			wantOut: `{` + base + `,"chats":[{"name":"repo=","session":"","state":"idle"}]}`,
		},
		{
			args:    []string{"--protocol", "1", "ls", "--repo", ".professor"},
			wantOut: `{` + base + `,"chats":[{"name":"repo=.professor","session":"","state":"idle"}]}`,
		},
		{
			args:    []string{"--protocol", "1", "ls", "--repo", "broken"},
			wantOut: `{` + base + `,"error":"ls: no store","stderr":"scan half done\n"}`,
		},
		{args: []string{"--protocol", "1", "ls"}, wantOut: `{` + base + `,"error":"ls takes --all or --repo NAME"}`},
		{
			args:    []string{"--protocol", "1", "chat", "last", "builder"},
			wantOut: `{` + base + `,"exit":4,"stdout":"ran last builder from {Machine: Label: ID:}\n","stderr":"note\n"}`,
		},
		{
			args: []string{
				"--protocol", "1", "--from-machine", "mac", "--from-label", "fix: tests", "--from-sid", "019ffd1e",
				"chat", "call", "builder", "hi",
			},
			wantOut: `{` + base + `,"exit":4,"stdout":"ran call builder hi from {Machine:mac Label:fix: tests ID:019ffd1e}\n","stderr":"note\n"}`,
		},
		{
			args:       []string{"--protocol", "1", "--from-label", "x", "chat", "call", "b", "hi"},
			wantStderr: AnswerUsage + "\n",
			wantCode:   2,
		},
		{args: []string{"--protocol", "1", "--from-machine"}, wantStderr: AnswerUsage + "\n", wantCode: 2},
		{
			args:    []string{"--protocol", "1", "chat", "reload"},
			wantOut: `{` + base + `,"error":"chat takes one of [last status read call ask new kill capture comms]"}`,
		},
		{
			args:    []string{"--protocol", "1", "update", "--commit", "abc"},
			wantOut: `{` + base + `,"update":{"state":"updated","commit":"abc"}}`,
		},
		{
			args:    []string{"--protocol", "1", "update", "--commit", "dirty"},
			wantOut: `{` + base + `,"update":{"state":"dirty","files":2}}`,
		},
		{
			args:    []string{"--protocol", "1", "update", "--commit", "boom"},
			wantOut: `{` + base + `,"error":"update: make failed"}`,
		},
		{args: []string{"--protocol", "1", "update"}, wantOut: `{` + base + `,"error":"update takes --commit SHA"}`},
		{args: []string{"--protocol", "1", "dance"}, wantOut: `{` + base + `,"error":"unknown link verb \"dance\""}`},
		{args: []string{"hello"}, wantStderr: AnswerUsage + "\n", wantCode: 2},
		{args: []string{"--protocol", "one", "hello"}, wantStderr: AnswerUsage + "\n", wantCode: 2},
	}
	for _, row := range rows {
		var stdout, stderr bytes.Buffer
		code := Answer(row.args, &stdout, &stderr, handlers)
		wantOut := row.wantOut
		if wantOut != "" {
			wantOut += "\n"
		}
		if code != row.wantCode || stdout.String() != wantOut || stderr.String() != row.wantStderr {
			t.Errorf(
				"Answer(%q) = %d, stdout %q, stderr %q; want %d, %q, %q",
				row.args,
				code,
				stdout.String(),
				stderr.String(),
				row.wantCode,
				wantOut,
				row.wantStderr,
			)
		}
	}
}
