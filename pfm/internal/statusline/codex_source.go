package statusline

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/seatrecipe"
	"github.com/rezzminator/professor/pfm/internal/statusline/source"
)

// appServerRead is one Codex home's `account/rateLimits/read` exchange.
type appServerRead func(ctx context.Context, binary, codexHome string) ([]byte, error)

// codexBinaries is each Codex home's configured command.
func codexBinaries(machine pfmconfig.Config) func(home string) string {
	return func(home string) string {
		return machine.EffectiveCodex(seatrecipe.CodexHomeAccount(machine, home)).Binary
	}
}

// CodexQuotaSource reads one Codex home's rate limits from its App Server; its
// key is that home, binary the command configured for it.
func CodexQuotaSource(binary func(home string) string) source.Source {
	return codexQuotaSourceReading(binary, ReadCodexRateLimitsWithBinaryAtHome)
}

func codexQuotaSourceReading(binary func(home string) string, read appServerRead) source.Source {
	return source.Source{
		Name: pfmconfig.StatuslineSourceCodexQuota, TTL: time.Minute, Timeout: 10 * time.Second,
		Fetch: func(ctx context.Context, home string) (any, error) {
			body, err := read(ctx, binary(home), home)
			if err != nil {
				return nil, err
			}
			limits, err := parseCodexRateLimits(body)
			if err != nil {
				return nil, err
			}
			// A response with neither window is an account with no limit window
			// (on credits): an answer, never a failed fetch.
			value := map[string]any{
				"primary":   limits["primary"],
				"secondary": limits["secondary"],
				"planType":  limits["planType"],
			}
			if credits, ok := limits["credits"].(map[string]any); ok {
				value["credits"] = credits["balance"]
			}
			return value, nil
		},
	}
}

func parseCodexRateLimits(body []byte) (map[string]any, error) {
	scanner := bufio.NewScanner(strings.NewReader(string(body)))
	scanner.Buffer(make([]byte, 64*1024), 1<<20)
	for scanner.Scan() {
		var message struct {
			ID     json.RawMessage `json:"id"`
			Result struct {
				RateLimits map[string]any `json:"rateLimits"`
			} `json:"result"`
		}
		if json.Unmarshal(scanner.Bytes(), &message) != nil || string(message.ID) != "1" {
			continue
		}
		if len(message.Result.RateLimits) == 0 {
			return nil, fmt.Errorf("response id=1 from App Server omitted rateLimits")
		}
		return message.Result.RateLimits, nil
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("response from App Server omitted id=1 rate limits")
}

// codexReading is what the source daemon holds for the chat's Codex home: its
// last good value, stale while the source fails, or mark, the reason there is
// none; the zero state draws nothing.
type codexReading struct {
	home   string
	body   json.RawMessage
	goodAt time.Time
	stale  bool
	mark   codexMark
}

type codexMark string

const (
	codexDown    codexMark = "source daemon down"
	codexPending codexMark = "…"
	codexFailed  codexMark = "failed"
)

// readCodexQuota asks the source daemon for the chat's Codex home. It runs no
// process and waits on no fetch.
func readCodexQuota(runtime Runtime) codexReading {
	if runtime.Source == nil { // no daemon to ask: there is no reading
		return codexReading{mark: codexFailed}
	}
	descriptor := pfmengine.MustLookup(pfmengine.Codex)
	home := runtime.getenv(descriptor.HomeEnv)
	if home == "" {
		home = descriptor.DefaultRoots(runtime.Home)[0]
	}
	answer, err := runtime.Source(pfmconfig.StatuslineSourceCodexQuota, home)
	switch {
	case err != nil: // told once by the reader
		return codexReading{home: home, mark: codexDown}
	case len(answer.Value) != 0 && !bytes.Equal(answer.Value, []byte("null")):
		return codexReading{home: home, body: answer.Value, goodAt: answer.GoodAt, stale: answer.Error != ""}
	case answer.Error != "": // told once by the daemon
		return codexReading{home: home, mark: codexFailed}
	default: // the first fetch is still running
		return codexReading{home: home, mark: codexPending}
	}
}
