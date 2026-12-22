package link

import (
	"fmt"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// SelfName is the name this machine's own rows show: the configured self name, else the host name
// up to its first dot.
func SelfName(cfg config.LinkConfig, env paths.Env) (string, error) {
	if cfg.Self != "" {
		return cfg.Self, nil
	}
	host, err := env.Hostname()
	if err != nil {
		return "", fmt.Errorf("self name: host name: %w", err)
	}
	host, _, _ = strings.Cut(host, ".")
	return host, nil
}
