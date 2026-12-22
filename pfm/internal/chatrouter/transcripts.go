package chatrouter

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// readEntry is one entry of `crosschat read --json`; a tool's input is its text.
type readEntry struct {
	Role string    `json:"role"`
	Text string    `json:"text"`
	Tool string    `json:"tool"`
	At   time.Time `json:"at"`
}

// entries is the last tail entries of the chat or transcript file address names.
func entries(ctx context.Context, server *conn, address string, tail int) ([]transcript.Entry, error) {
	answer, err := words(ctx, server, newRequest("read",
		map[string]any{flagJSON: true, "tail": strconv.Itoa(tail)}, address))
	if err != nil {
		return nil, err
	}
	var read []readEntry
	if err := json.Unmarshal([]byte(answer.Text), &read); err != nil {
		return nil, fmt.Errorf("read crosschat read --json: %w", err)
	}
	out := make([]transcript.Entry, 0, len(read))
	for _, entry := range read {
		converted := transcript.Entry{Role: entry.Role, Text: entry.Text, Tool: entry.Tool}
		if entry.Role == transcript.RoleTool {
			converted.Text, converted.Input = "", entry.Text
		}
		if !entry.At.IsZero() {
			converted.Timestamp = entry.At.UTC().Format(entryStamp)
		}
		out = append(out, converted)
	}
	return out, nil
}

// Read is the last tail entries of the chat's transcript, newest last. truncated says that
// earlier ones were left out.
func (verbs Verbs) Read(
	ctx context.Context, target string, tail int,
) (headless.Chat, []transcript.Entry, bool, error) {
	found := headless.Chat{Name: target}
	server, err := verbs.connect(ctx)
	if err != nil {
		return found, nil, false, err
	}
	defer server.close()
	facts, err := verbs.facts(ctx, server, "status", target, map[string]any{flagJSON: true}, codeNotRunning)
	if err != nil {
		return found, nil, false, err
	}
	found.Name, found.Engine, found.Path = facts.name(), pfmEngine(facts.Engine), facts.TranscriptPath
	if found.Path == "" {
		return found, nil, false, fmt.Errorf("%w: %q", chat.ErrNoTranscript, found.Name)
	}
	found.Path = realPath(found.Path)
	read, err := entries(ctx, server, facts.address(), tail+1)
	if cut := len(read) - tail; cut > 0 {
		return found, read[cut:], true, err
	}
	return found, read, false, err
}

// realPath is the file behind an account's links: every account's store is one. A path that cannot be
// followed stays as it is.
func realPath(path string) string {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		return target
	}
	return path
}

// History is the last count user and assistant messages of the transcript target names, a session id prefix
// or a path, and the file they came from; project keeps only that Claude project folder.
func (verbs Verbs) History(
	ctx context.Context, target string, count int, projects ...string,
) (string, []transcript.HistoryMessage, error) {
	server, err := verbs.connect(ctx)
	if err != nil {
		return "", nil, err
	}
	defer server.close()
	// Each project is tried in turn while the last one holds no such session; "" searches them all.
	var answer Answer
	for _, project := range projects {
		flags := map[string]any{}
		if project != "" {
			flags["project"] = project
		}
		answer, err = words(ctx, server, newRequest("history", flags, target))
		if answer.Exit != codeNoSuchChat {
			break
		}
	}
	if err != nil {
		return "", nil, err
	}
	path, _, _ := strings.Cut(answer.Text, "\n")
	source := target
	if strings.HasSuffix(path, ".jsonl") {
		source = path
	}
	read, err := entries(ctx, server, source, wholeTranscript)
	if err != nil {
		return path, nil, err
	}
	if source == path {
		path = realPath(path)
	}
	var messages []transcript.HistoryMessage
	for _, entry := range read {
		if entry.Role == transcript.RoleUser || entry.Role == transcript.RoleAssistant {
			messages = append(messages, transcript.HistoryMessage{
				Timestamp: entry.Timestamp, Role: entry.Role, Text: entry.Text,
			})
		}
	}
	return path, messages[max(0, len(messages)-count):], nil
}

// Recovered is what a Codex recovery rebuilt: its counts and the folder its files are in.
type Recovered struct {
	ThreadID, Folder             string
	Messages, Carried, Malformed int
}

// Recover rebuilds a Codex conversation from its rollout.
func (verbs Verbs) Recover(ctx context.Context, target string) (Recovered, error) {
	server, err := verbs.connect(ctx)
	if err != nil {
		return Recovered{}, err
	}
	defer server.close()
	answer, err := words(ctx, server, newRequest("recover", nil, target))
	if err != nil {
		return Recovered{}, err
	}
	var recovered Recovered
	counts := map[string]*int{
		"messages": &recovered.Messages, "carried through compaction": &recovered.Carried,
		"malformed lines": &recovered.Malformed,
	}
	for _, line := range strings.Split(answer.Text, "\n") {
		if id, found := strings.CutPrefix(line, "recovered "); found {
			recovered.ThreadID = id
			continue
		}
		key, value, _ := strings.Cut(line, ": ")
		if key == "folder" {
			recovered.Folder = value
		}
		if count := counts[key]; count != nil {
			if *count, err = strconv.Atoi(value); err != nil {
				return Recovered{}, fmt.Errorf("read crosschat recover line %q: %w", line, err)
			}
		}
	}
	if recovered.ThreadID == "" || recovered.Folder == "" {
		return Recovered{}, fmt.Errorf("read crosschat recover: no thread and folder in %q", answer.Text)
	}
	return recovered, nil
}

// Save appends a conversation to file: the transcript file when named, else the chat target names, else the
// calling chat's. It returns how many user messages that conversation holds.
func (verbs Verbs) Save(ctx context.Context, file, target, transcriptPath string) (int, error) {
	server, err := verbs.connect(ctx)
	if err != nil {
		return 0, err
	}
	defer server.close()
	flags := map[string]any{}
	switch {
	case transcriptPath != "":
		flags["transcript"] = transcriptPath
	case target != "":
		flags[keyChat] = target
	}
	answer, err := words(ctx, server, newRequest("save", flags, file))
	if err != nil {
		return 0, err
	}
	var saved struct {
		Address string `json:"address"`
	}
	if err := json.Unmarshal(answer.JSON, &saved); err != nil {
		return 0, fmt.Errorf("read crosschat save: %w", err)
	}
	source := transcriptPath
	if source == "" {
		source = saved.Address
	}
	read, err := entries(ctx, server, source, wholeTranscript)
	if err != nil {
		return 0, fmt.Errorf("saved, but count the user messages: %w", err)
	}
	users := 0
	for _, entry := range read {
		if entry.Role == transcript.RoleUser {
			users++
		}
	}
	return users, nil
}

// Transcript is every entry of the transcript file at path, as crosschat reads it.
func (verbs Verbs) Transcript(ctx context.Context, path string) ([]transcript.Entry, error) {
	server, err := verbs.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer server.close()
	return entries(ctx, server, path, wholeTranscript)
}
