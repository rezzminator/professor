package index

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// ompRead is one read of a session file.
type ompRead struct {
	session store.OMPSession
	bytes   int64
	delta   bool
}

// readOMPSession reads file on from previous when resume allows it and the
// file is still the one previous was read from, else whole.
func readOMPSession(
	ctx context.Context, file diskFile, previous *store.OMPSession, resume bool,
) (read ompRead, err error) {
	head, err := transcript.ReadOMPHead(file.Path)
	if errors.Is(err, transcript.ErrNoOMPSession) {
		var unfinished bool
		if unfinished, read.bytes, err = ompHeadUnfinished(file.Path, err); unfinished {
			// omp is still writing the header: the chat is only a name so far.
			read.session = store.OMPSession{
				ID: ompPathID(file.Path), Path: file.Path, Size: file.Size, MTimeNS: file.MTimeNS,
			}
			return read, nil
		}
	}
	if err != nil {
		return read, err
	}
	var from transcript.Resume
	if resume && previous.Fault == "" && previous.ID == head.ID {
		from = transcript.Resume{
			Device: uint64(previous.Device), Inode: uint64(previous.Inode),
			Offset: previous.ParsedOffset, Anchor: []byte(previous.Anchor),
		}
	}
	session := &read.session
	unparsed := 0
	next, _, err := transcript.ResumeLines(file.Path, from, time.Time{}, func(start int64) {
		if read.delta = start > 0; read.delta {
			*session = *previous
		}
	}, func(line []byte, complete bool) {
		read.bytes += int64(len(line))
		if complete {
			read.bytes++ // its newline
		}
		if !complete || !relevantOMPLine(line) {
			return
		}
		record, ok := transcript.DecodeOMPRecord(line)
		if !ok {
			unparsed++
			return
		}
		foldOMPRecord(session, &record, line)
	})
	warnUnparsedLines(ctx, file.Path, unparsed)
	if err != nil {
		return read, err
	}
	session.ID, session.Path = head.ID, file.Path
	session.Size, session.MTimeNS = file.Size, file.MTimeNS
	session.Device, session.Inode = int64(next.Device), int64(next.Inode)
	session.ParsedOffset, session.Anchor = next.Offset, string(next.Anchor)
	session.Title, session.UserTitle = head.Title, head.UserTitle
	session.Directory, session.ParentID = head.CWD, head.ParentSession
	session.TimeCreatedMS = ompTimeMS(head.Timestamp)
	session.TimeUpdatedMS = max(session.TimeUpdatedMS, session.TimeCreatedMS)
	return read, nil
}

// relevantOMPLine spares the decode of a line that counts for nothing: tool
// results are most of a session's bytes. A quote inside a text is escaped, so
// only a record's own word matches whole.
func relevantOMPLine(line []byte) bool {
	for _, word := range [...]string{
		`"user"`, `"assistant"`, `"` + transcript.OMPModelUsage + `"`, `"` + transcript.OMPModelChange + `"`,
		`"` + ompHandoffOpening + `"`,
	} {
		if bytes.Contains(line, []byte(word)) {
			return true
		}
	}
	return false
}

// foldOMPRecord adds one record to the session. Every branch of the tree
// counts: a turn the user went back past was asked, answered and paid for.
func foldOMPRecord(session *store.OMPSession, record *transcript.OMPRecord, line []byte) {
	switch record.Type {
	case transcript.OMPMessageEntry:
		message := record.DecodeMessage()
		if message == nil {
			return
		}
		switch message.Role {
		case messageRoleUser:
			if message.Attribution != transcript.OMPAttributeAgent {
				addOMPPrompt(session, transcript.FlattenPromptText(message.Content))
			}
		case ompRoleAssistant:
			session.AssistantCount++
			session.Model = cmp.Or(compactModel(message.Provider, message.Model), session.Model)
			addOMPUsage(session, message.Usage)
		}
		session.TimeUpdatedMS = max(session.TimeUpdatedMS, ompTimeMS(record.Timestamp))
	case ompCustomMessage:
		if record.CustomType == ompSkillPrompt && record.Attribution != transcript.OMPAttributeAgent {
			addOMPPrompt(session, ompSkillCommand(line))
			session.TimeUpdatedMS = max(session.TimeUpdatedMS, ompTimeMS(record.Timestamp))
		}
		if record.CustomType == ompHandoffOpening {
			addOMPPrompt(session, "")
			session.TimeUpdatedMS = max(session.TimeUpdatedMS, ompTimeMS(record.Timestamp))
		}
	case transcript.OMPModelUsage:
		addOMPUsage(session, record.Usage)
	case transcript.OMPModelChange:
		// Any other role is a model for side work, not the chat's own.
		if record.Role == "" || record.Role == "default" {
			session.Model = cmp.Or(record.Model, session.Model)
		}
	}
}

const (
	ompRoleAssistant = "assistant"
	// A skill the user typed as a command is kept as a custom message, the skill's text its content.
	ompCustomMessage = "custom_message"
	ompSkillPrompt   = "skill-prompt"
	// What a chat opens with that took over another's work (OPENING in the professor plugin's omp/newchat.ts): the user's
	// /handoff asked for it, and he may never write a word there.
	ompHandoffOpening = "professor-handoff-opening"
)

func addOMPPrompt(session *store.OMPSession, text string) {
	session.PromptCount++
	if session.FirstPrompt == "" {
		session.FirstPrompt = clip(text)
	}
}

// ompSkillCommand is the skill-prompt record's command as the user typed it.
func ompSkillCommand(line []byte) string {
	var record struct {
		Details struct {
			Name string `json:"name"`
			Args string `json:"args"`
		} `json:"details"`
	}
	if transcript.DecodeTolerant(line, &record) != nil || record.Details.Name == "" {
		return ""
	}
	return strings.TrimSpace("/skill:" + record.Details.Name + " " + record.Details.Args)
}

func addOMPUsage(session *store.OMPSession, usage *transcript.OMPUsage) {
	if usage == nil {
		return
	}
	session.TokensInput += usage.Input
	session.TokensOutput += usage.Output
	session.TokensCacheRead += usage.CacheRead
	session.TokensCacheWrite += usage.CacheWrite
	if usage.Cost != nil && usage.Cost.Total != nil {
		session.CostNanoUSD += int64(math.Round(*usage.Cost.Total * 1e9))
	}
}

func ompTimeMS(stamp string) int64 {
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return 0
	}
	return at.UnixMilli()
}

// ompHeadUnfinished tells a file omp is still writing the head of from a
// damaged one: it holds no whole line but the title slot. cause is returned
// for a damaged file.
func ompHeadUnfinished(path string, cause error) (unfinished bool, bytesRead int64, err error) {
	unfinished = true
	_, bytesRead, err = transcript.ReadLines(path, 0, func(line []byte, complete bool) {
		if !complete || len(bytes.TrimSpace(line)) == 0 {
			return
		}
		record, ok := transcript.DecodeOMPRecord(line)
		unfinished = unfinished && ok && record.Type == transcript.OMPTitle
	})
	if err != nil {
		return false, bytesRead, err
	}
	if !unfinished {
		return false, bytesRead, cause
	}
	return true, bytesRead, nil
}

// faultedOMPSession is previous, or a row with the file's name alone, carrying
// why file could not be read. A file that was read and is damaged is not read
// again until it changes; one that could not be opened is, on every pass.
func faultedOMPSession(file diskFile, previous store.OMPSession, cause error) store.OMPSession {
	previous.ID = cmp.Or(previous.ID, ompPathID(file.Path))
	previous.Path, previous.Fault = file.Path, cause.Error()
	previous.Size, previous.MTimeNS = file.Size, 0
	if errors.Is(cause, transcript.ErrNoOMPSession) {
		previous.MTimeNS = file.MTimeNS
	}
	previous.TimeUpdatedMS = cmp.Or(previous.TimeUpdatedMS, file.MTimeNS/int64(time.Millisecond))
	return previous
}

// ompPathID is the session id path's name carries, else its whole name.
func ompPathID(path string) string {
	if id, ok := pfmengine.OMPFileID(path); ok {
		return id
	}
	return strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
}
