package mockengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
)

// openCodeCrosschat is the file pfm stages to load crosschat's OpenCode plugin.
const openCodeCrosschat = "pfm-crosschat.js"

// openCodeWatch plays crosschat's OpenCode plugin (plugins/crosschat/plugins/crosschat/opencode.js): one
// `crosschat watch` child fed a JSON line for each thing the session does, whose own lines hand it prompts
// and orders. nil is a session without the plugin.
type openCodeWatch struct {
	child  *exec.Cmd
	lines  io.WriteCloser
	sender *json.Encoder
	chat   string // the chat crosschat started this process for, told once
	frames chan string
	done   chan struct{}
	mu     sync.Mutex // one line at a time, the session's or an answer
}

type openCodeWatchLine struct {
	Op        string `json:"op"`
	ID        int64  `json:"id,omitempty"`
	Session   string `json:"session,omitempty"`
	Directory string `json:"directory,omitempty"`
	Title     string `json:"title,omitempty"`
	Renamed   bool   `json:"renamed,omitempty"`
	Text      string `json:"text,omitempty"`
	Model     string `json:"model,omitempty"`
	Answer    string `json:"answer,omitempty"`
	Chat      string `json:"chat,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Arg       string `json:"arg,omitempty"`
	OK        bool   `json:"ok,omitempty"`
	Error     string `json:"error,omitempty"`
}

// openWatch starts the watch when pfm staged the plugin and the scenario names it.
func (session *openCodeSession) openWatch() error {
	proc := session.proc
	root := proc.script.Plugins[crosschatPlugin]
	staged := filepath.Join(proc.env("HOME"), ".config", engineOpenCode, "plugins", openCodeCrosschat)
	if root == "" || proc.env("CROSSCHAT_OFF") == "1" {
		return nil
	}
	if _, err := os.Stat(staged); err != nil {
		warn(proc.stderr, "crosschat's plugin is not loaded: %v", err)
		return nil
	}
	child := exec.Command(filepath.Join(root, "libexec", "crosschat"),
		"watch", "--engine", engineOpenCode, "--host-pid", strconv.Itoa(os.Getpid()))
	child.Dir = proc.cwd
	lines, err := child.StdinPipe()
	if err != nil {
		return fmt.Errorf("feed crosschat watch: %w", err)
	}
	orders, err := child.StdoutPipe()
	if err != nil {
		return fmt.Errorf("read crosschat watch: %w", err)
	}
	if err := child.Start(); err != nil {
		return fmt.Errorf("start crosschat watch: %w", err)
	}
	watch := &openCodeWatch{
		child: child, lines: lines, sender: json.NewEncoder(lines), chat: proc.env("CROSSCHAT_CHAT"),
		frames: make(chan string, 64), done: make(chan struct{}),
	}
	session.watch = watch
	go watch.listen(orders)
	return session.tell(openCodeWatchLine{Op: "start", Directory: proc.cwd, Title: session.title})
}

// listen turns the watch's lines into what the owner would type, until it ends.
func (watch *openCodeWatch) listen(orders io.Reader) {
	defer close(watch.done)
	for decoder := json.NewDecoder(orders); ; {
		var order openCodeWatchLine
		if decoder.Decode(&order) != nil {
			return // the watch ended
		}
		typed := map[string]string{"rename": "/rename " + order.Arg, orderStop: commandExit}[order.Kind]
		if order.Op == "inject" {
			typed = order.Text
		}
		answer := openCodeWatchLine{Op: "ack", ID: order.ID, OK: typed != ""}
		if typed == "" {
			answer.Error = "the mock plays no " + order.Kind
		}
		if watch.send(answer) != nil {
			return // the session closed the watch
		}
		if typed != "" {
			watch.frames <- typed
		}
	}
}

func (watch *openCodeWatch) send(line openCodeWatchLine) error {
	watch.mu.Lock()
	defer watch.mu.Unlock()
	return watch.sender.Encode(line)
}

// tell sends the watch one line about the session.
func (session *openCodeSession) tell(line openCodeWatchLine) error {
	watch := session.watch
	if watch == nil {
		return nil
	}
	line.Session, line.Chat, watch.chat = session.id, watch.chat, ""
	if err := watch.send(line); err != nil {
		return fmt.Errorf("tell crosschat watch %s: %w", line.Op, err)
	}
	return nil
}

// incoming is the prompts and commands crosschat hands the session.
func (session *openCodeSession) incoming() <-chan string {
	if session.watch == nil {
		return nil
	}
	return session.watch.frames
}

// closeWatch ends the watch, which records the chat's end.
func (session *openCodeSession) closeWatch() error {
	watch := session.watch
	if watch == nil {
		return nil
	}
	session.watch = nil
	failures := watch.lines.Close()
	<-watch.done
	return errors.Join(failures, watch.child.Wait())
}

func (session *openCodeSession) prompt(text string) (string, error) {
	return "", session.tell(
		openCodeWatchLine{Op: "prompt", Text: text, Model: session.provider + "/" + session.modelID},
	)
}

func (session *openCodeSession) rename(name string) error {
	if _, err := session.database.ExecContext(
		session.proc.ctx,
		"UPDATE session SET title = ? WHERE id = ?",
		name,
		session.id,
	); err != nil {
		return fmt.Errorf("rename opencode session: %w", err)
	}
	renamed := session.title != name // the automatic title is set before it is told: any other is a person's
	session.title = name
	if session.call.subcommand != openCodeRunSubcommand {
		return errors.Join(
			session.paintTitle(),
			session.tell(openCodeWatchLine{Op: "title", Title: name, Renamed: renamed}),
		)
	}
	return nil
}
