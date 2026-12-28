package config

import (
	"encoding/json"
	"fmt"
	"strconv"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// DefaultChatBackend chooses from the requester seat or current pane environment.
const DefaultChatBackend = "auto"

// DefaultHerdrTabStatus is the installed-version colored tab marker policy.
const DefaultHerdrTabStatus = "emoji"

// ChatConfig selects the default birth backend.
type ChatConfig struct {
	Backend        string
	HerdrTabStatus string
	// MemoryLimitGB is what the programs one chat starts may hold together, in GiB, its engine and its own pfm and
	// crosschat programs apart; 0 is no limit.
	MemoryLimitGB int
}

// KeyChatMemoryLimitGB names the memory limit of one chat's programs together, in GiB, RAM plus swap; null
// or unset is no limit. internal/chatmemory enforces it, on Linux under a systemd user manager.
const KeyChatMemoryLimitGB = "chat.memoryLimitGB"

// valueOff is a setting turned off, as the file and `pfm config show` write it.
const valueOff = "off"

// maxChatMemoryLimitGB, a million GiB, keeps the limit in bytes far inside a 64-bit count.
const maxChatMemoryLimitGB = 1_000_000

type rawChat struct {
	Backend        *string `json:"backend,omitempty"`
	HerdrTabStatus *string `json:"herdrTabStatus,omitempty"`
	MemoryLimitGB  *int    `json:"memoryLimitGB,omitempty"`
	// The retired keys accept old config files (the example shipped them) under
	// the strict decoder; they are never read or written.
	RetiredHerdrTabPriority json.RawMessage `json:"herdrTabPriority,omitempty"`
	RetiredRouter           json.RawMessage `json:"router,omitempty"`
	RetiredCrosschatBin     json.RawMessage `json:"crosschat_bin,omitempty"`
}

// ChatSummary renders the resolved chat settings and their configuration sources.
func (config Config) ChatSummary() string {
	limit := valueOff
	if config.Chat.MemoryLimitGB > 0 {
		limit = strconv.Itoa(config.Chat.MemoryLimitGB)
	}
	return fmt.Sprintf(
		"config chat.backend=%s (%s)\nconfig chat.herdrTabStatus=%s (%s)\nconfig %s=%s (%s)\n",
		config.Chat.Backend,
		config.Source("chat.backend"),
		config.Chat.HerdrTabStatus,
		config.Source("chat.herdrTabStatus"),
		KeyChatMemoryLimitGB, limit, config.Source(KeyChatMemoryLimitGB),
	)
}

// marshalChat preserves explicit selections without making an untouched default
// file incompatible with older strict readers that have no chat section.
func marshalChat(config Config) map[string]any {
	value := make(map[string]any)
	if config.Chat.Backend != DefaultChatBackend || config.Source("chat.backend") == SourceFile {
		value["backend"] = config.Chat.Backend
	}
	if config.Chat.HerdrTabStatus != DefaultHerdrTabStatus || config.Source("chat.herdrTabStatus") == SourceFile {
		value["herdrTabStatus"] = config.Chat.HerdrTabStatus
	}
	if config.Chat.MemoryLimitGB > 0 {
		value["memoryLimitGB"] = config.Chat.MemoryLimitGB
	}
	return value
}

// applyChatAndAsk decodes the chat birth and one-shot engine preferences.
func applyChatAndAsk(result *Config, raw rawConfig) error {
	if raw.Chat != nil && raw.Chat.Backend != nil {
		switch *raw.Chat.Backend {
		case DefaultChatBackend, "tmux", "herdr":
			result.Chat.Backend = *raw.Chat.Backend
			result.Sources["chat.backend"] = SourceFile
		default:
			return fmt.Errorf("config %s: chat.backend must be auto, tmux or herdr", result.Path)
		}
	}
	if raw.Chat != nil && raw.Chat.HerdrTabStatus != nil {
		switch *raw.Chat.HerdrTabStatus {
		case DefaultHerdrTabStatus, "text", valueOff:
			result.Chat.HerdrTabStatus = *raw.Chat.HerdrTabStatus
			result.Sources["chat.herdrTabStatus"] = SourceFile
		default:
			return fmt.Errorf("config %s: chat.herdrTabStatus must be emoji, text or off", result.Path)
		}
	}
	if raw.Chat != nil && raw.Chat.MemoryLimitGB != nil {
		limit := *raw.Chat.MemoryLimitGB
		if limit < 1 || limit > maxChatMemoryLimitGB {
			return fmt.Errorf(
				"config %s: %s must be a whole number of GB from 1 to %d, or null for no limit",
				result.Path, KeyChatMemoryLimitGB, maxChatMemoryLimitGB,
			)
		}
		result.Chat.MemoryLimitGB = limit
		result.Sources[KeyChatMemoryLimitGB] = SourceFile
	}
	if raw.Ask != nil {
		if raw.Ask.Engine != nil {
			id, err := pfmengine.Parse(*raw.Ask.Engine)
			if err != nil {
				return fmt.Errorf("config %s: %w", result.Path, err)
			}
			result.Ask.Engine = id
			result.Sources["ask.engine"] = SourceFile
		}
		for id, rawPrefs := range raw.Ask.Prefs {
			prefs := result.Ask.Prefs[id]
			applyEnginePrefs(&prefs, rawPrefs)
			result.Ask.Prefs[id] = prefs
			name := pfmengine.MustLookup(id).LongName
			if rawPrefs.Model != nil {
				result.Sources["ask."+name+".model"] = SourceFile
			}
			if rawPrefs.Effort != nil {
				result.Sources["ask."+name+".effort"] = SourceFile
			}
		}
	}

	return nil
}

// defaultChatConfig is the chat block of a machine config with nothing set.
func defaultChatConfig() ChatConfig {
	return ChatConfig{Backend: DefaultChatBackend, HerdrTabStatus: DefaultHerdrTabStatus}
}
