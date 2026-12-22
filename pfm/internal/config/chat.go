package config

import (
	"encoding/json"
	"fmt"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// DefaultChatBackend chooses from the requester seat or current pane environment.
const DefaultChatBackend = "auto"

// DefaultHerdrTabStatus is the installed-version colored tab marker policy.
const DefaultHerdrTabStatus = "emoji"

// DefaultChatRouter keeps every chat verb on pfm's own code; ChatRouterCrosschat hands them to crosschat.
const (
	DefaultChatRouter   = "pfm"
	ChatRouterCrosschat = "crosschat"
)

// ChatConfig selects the default birth backend and who runs the chat verbs.
type ChatConfig struct {
	Backend        string
	HerdrTabStatus string
	// Router is pfm (default) or crosschat; CrosschatBin is crosschat's binary, "" = crosschat on PATH.
	Router       string
	CrosschatBin string
}

type rawChat struct {
	Backend        *string `json:"backend,omitempty"`
	HerdrTabStatus *string `json:"herdrTabStatus,omitempty"`
	Router         *string `json:"router,omitempty"`
	CrosschatBin   *string `json:"crosschat_bin,omitempty"`
	// RetiredHerdrTabPriority accepts old config files (the example shipped the
	// key) under the strict decoder; it is never read or written.
	RetiredHerdrTabPriority json.RawMessage `json:"herdrTabPriority,omitempty"`
}

// ChatSummary renders the resolved chat settings and their configuration sources; an empty
// crosschat_bin is crosschat on PATH.
func (config Config) ChatSummary() string {
	return fmt.Sprintf(
		"config chat.backend=%s (%s)\nconfig chat.herdrTabStatus=%s (%s)\n"+
			"config chat.router=%s (%s)\nconfig chat.crosschat_bin=%s (%s)\n",
		config.Chat.Backend,
		config.Source("chat.backend"),
		config.Chat.HerdrTabStatus,
		config.Source("chat.herdrTabStatus"),
		config.Chat.Router,
		config.Source("chat.router"),
		config.Chat.CrosschatBin,
		config.Source("chat.crosschat_bin"),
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
	// An older pfm refuses unknown keys, so the router keys are written only once set.
	if (config.Chat.Router != "" && config.Chat.Router != DefaultChatRouter) ||
		config.Source("chat.router") == SourceFile {
		value["router"] = config.Chat.Router
	}
	if config.Chat.CrosschatBin != "" || config.Source("chat.crosschat_bin") == SourceFile {
		value["crosschat_bin"] = config.Chat.CrosschatBin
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
		case DefaultHerdrTabStatus, "text", "off":
			result.Chat.HerdrTabStatus = *raw.Chat.HerdrTabStatus
			result.Sources["chat.herdrTabStatus"] = SourceFile
		default:
			return fmt.Errorf("config %s: chat.herdrTabStatus must be emoji, text or off", result.Path)
		}
	}
	if raw.Chat != nil && raw.Chat.Router != nil {
		switch *raw.Chat.Router {
		case DefaultChatRouter, ChatRouterCrosschat:
			result.Chat.Router = *raw.Chat.Router
			result.Sources["chat.router"] = SourceFile
		default:
			return fmt.Errorf("config %s: chat.router must be pfm or crosschat", result.Path)
		}
	}
	if raw.Chat != nil && raw.Chat.CrosschatBin != nil {
		result.Chat.CrosschatBin = *raw.Chat.CrosschatBin
		result.Sources["chat.crosschat_bin"] = SourceFile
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
	return ChatConfig{Backend: DefaultChatBackend, HerdrTabStatus: DefaultHerdrTabStatus, Router: DefaultChatRouter}
}
