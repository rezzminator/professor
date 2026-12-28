package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
)

// The machine file's links block and self name: each SSH link to another machine's pfm (internal/link
// does the work) and the name this machine's own listings show on local rows. Both are machine-only.
const (
	KeyLinks = "links"
	KeySelf  = "self"
)

// Link is one links.{name} entry as `pfm link add` or `pfm link test` last probed it: the ssh host
// the user's ssh config resolves, the absolute path of pfm there, the remote's self name, its link
// protocol and its pfm version.
type Link struct {
	Host     string `json:"host"`
	PFM      string `json:"pfm"`
	Self     string `json:"self"`
	Protocol int    `json:"protocol"`
	Version  string `json:"version"`
}

// LinkConfig is the machine's self name ("" when unset) and its links by name, embedded in Config.
type LinkConfig struct {
	Self  string
	Links map[string]Link
}

// LinkNames is every link's name, sorted.
func (links LinkConfig) LinkNames() []string {
	names := make([]string, 0, len(links.Links))
	for name := range links.Links {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// seatHandle is naming.SeatPrefix without its colon, spelled here because naming's tests import
// testjail, which imports this package; link's tests hold the two equal.
const seatHandle = "seat"

type rawLinkKeys struct {
	Links map[string]Link `json:"links,omitempty"`
	Self  *string         `json:"self,omitempty"`
}

// ValidateLinkName is the one rule for a link name and a machine's self name: a chat address is
// {link}:{chat}, so a name holds no ':' and no whitespace, and never "seat", whose seat: prefix
// already addresses a durable seat.
func ValidateLinkName(name string) error {
	switch {
	case name == "":
		return errors.New("link names cannot be empty")
	case strings.Contains(name, ":"):
		return errors.New("link names cannot contain ':'")
	case strings.IndexFunc(name, unicode.IsSpace) >= 0:
		return errors.New("link names cannot contain whitespace")
	case strings.EqualFold(name, seatHandle):
		return fmt.Errorf("link names cannot be %q: %s: addresses a durable seat", name, seatHandle)
	}
	return nil
}

// ValidateLinkHost refuses an ssh host ssh would read as an option or split into words.
func ValidateLinkHost(host string) error {
	switch {
	case host == "":
		return errors.New("ssh host cannot be empty")
	case strings.HasPrefix(host, "-"):
		return fmt.Errorf("ssh host %q cannot start with '-'", host)
	case strings.IndexFunc(host, unicode.IsSpace) >= 0:
		return fmt.Errorf("ssh host %q cannot contain whitespace", host)
	}
	return nil
}

func validateLink(name string, link Link) error {
	if err := ValidateLinkName(name); err != nil {
		return err
	}
	if err := ValidateLinkHost(link.Host); err != nil {
		return err
	}
	if !filepath.IsAbs(link.PFM) {
		return fmt.Errorf("pfm path %q is not absolute", link.PFM)
	}
	return nil
}

func applyLinks(result *Config, raw rawLinkKeys) error {
	if raw.Self != nil && *raw.Self != "" {
		if err := ValidateLinkName(*raw.Self); err != nil {
			return fmt.Errorf("config %s: %s: %w", result.Path, KeySelf, err)
		}
		result.Self = *raw.Self
		result.Sources[KeySelf] = SourceFile
	}
	if raw.Links == nil {
		return nil
	}
	result.Links = make(map[string]Link, len(raw.Links))
	for name, link := range raw.Links {
		if err := validateLink(name, link); err != nil {
			return fmt.Errorf("config %s: %s.%s: %w", result.Path, KeyLinks, name, err)
		}
		result.Links[name] = link
	}
	result.Sources[KeyLinks] = SourceFile
	return nil
}

// marshalLinks writes links and self only when set: a machine with no links keeps a file an older
// pfm, whose strict reader predates them, still loads.
func marshalLinks(config Config, value map[string]any) {
	if len(config.Links) > 0 {
		value[KeyLinks] = config.Links
	}
	if config.Self != "" {
		value[KeySelf] = config.Self
	}
}

// WriteLinks replaces the machine file's self name and links block, every other key kept as the
// file holds it; each name and link is validated first, so a write never leaves a file Load refuses.
func WriteLinks(config Config, self string, links map[string]Link) error {
	if self != "" {
		if err := ValidateLinkName(self); err != nil {
			return err
		}
	}
	for name, link := range links {
		if err := validateLink(name, link); err != nil {
			return fmt.Errorf("link %s: %w", name, err)
		}
	}
	return updateMachineFile(config, func(top map[string]json.RawMessage) error {
		// An empty block or self is removed, not written empty, as marshalLinks leaves it out.
		delete(top, KeyLinks)
		delete(top, KeySelf)
		if len(links) > 0 {
			encoded, err := json.Marshal(links)
			if err != nil {
				return fmt.Errorf("encode %s: %w", KeyLinks, err)
			}
			top[KeyLinks] = encoded
		}
		if self == "" {
			return nil
		}
		encoded, err := json.Marshal(self)
		if err != nil {
			return fmt.Errorf("encode %s: %w", KeySelf, err)
		}
		top[KeySelf] = encoded
		return nil
	})
}

// updateMachineFile is the one read-edit-write of the machine file: edit changes its top-level keys,
// the version is stamped, and the whole file is replaced atomically. A file that does not exist yet
// starts empty.
func updateMachineFile(config Config, edit func(top map[string]json.RawMessage) error) error {
	if config.Path == "" {
		return NoConfigPathError(nil)
	}
	top := make(map[string]json.RawMessage)
	if config.Exists {
		content, err := os.ReadFile(config.Path)
		if err != nil {
			return fmt.Errorf("read config %s for update: %w", config.Path, err)
		}
		if err := json.Unmarshal(content, &top); err != nil {
			return configJSONError(config.Path, err)
		}
	}
	version, _ := json.Marshal(Version)
	top[keyVersion] = version
	if err := edit(top); err != nil {
		return err
	}
	content, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config %s: %w", config.Path, err)
	}
	content = append(content, '\n')
	return atomicfile.Write(config.Path, content, 0o600)
}
