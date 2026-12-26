package obs

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

// Never a credential, a token, a prompt body or a transcript line in the log.
func TestScrubRefusesCredentialsTokensPromptsAndTranscriptLines(t *testing.T) {
	ctx, recorder := Test(t)
	const (
		credential = "sk-ant-api03-SECRETKEYMATERIAL"
		token      = "Bearer eyJhbGciOiJIUzI1NiJ9.PAYLOAD.SIGNATURE"
		oauth      = "claudeAiOauth{refresh:REFRESHME}"
	)
	prompt := "You are a helpful assistant. " + strings.Repeat("prompt-body ", 60)
	transcript := strings.Repeat("assistant: the user's private transcript line ", 20)

	Logger(ctx).Info("probe",
		FieldChat, "cc-7",
		"secret", credential,
		"authorization", token,
		FieldErr, "refresh failed: "+oauth,
		"prompt", prompt,
		"transcript", transcript,
	)

	noSecrets(t, recorder.Raw(), credential, token, oauth, "prompt-body", "private transcript line")
	record := onlyRecord(t, recorder)
	// A refused field is still THERE, marked: a vanished one would read as a call
	// site that never logged it.
	for _, key := range []string{"secret", "authorization", "prompt", "transcript", FieldErr} {
		value, _ := record.Field(key)
		if value != redactedValue {
			t.Fatalf("field %q = %v, want %s; fields %v", key, value, redactedValue, record.Fields)
		}
	}
	wantFields(t, record, fields{FieldChat: "cc-7"})
}

func TestScrubRefusesUndeclaredKeysAndCapsOversizeValues(t *testing.T) {
	if Declared("nobody-declared-this") {
		t.Fatal("an undeclared key reported as declared")
	}
	for _, key := range []string{FieldCmd, FieldChat, FieldSeat, FieldEngine, FieldSock, FieldDur, FieldErr} {
		if !Declared(key) {
			t.Fatalf("spec field %q is not on the allow-list", key)
		}
	}
	oversize := strings.Repeat("x", MaxValueBytes+1)
	got := Scrub(nil, slog.String(FieldErr, oversize))
	if want := oversize[:MaxValueBytes] + "…(truncated 1 bytes)"; got.Value.String() != want {
		t.Fatalf(
			"oversize value = len %d, want the %d byte head plus the marker", len(got.Value.String()), MaxValueBytes,
		)
	}
	fits := strings.Repeat("x", MaxValueBytes)
	if kept := Scrub(nil, slog.String(FieldErr, fits)); kept.Value.String() != fits {
		t.Fatalf("a %d byte value was not kept whole", MaxValueBytes)
	}
}

// The second gate refuses a credential whatever the scheme spelling, a bare JWT
// or a key= query parameter, but not a value merely holding a marker's word.
func TestScrubRefusesCredentialShapedTextRegardlessOfSpelling(t *testing.T) {
	jwt := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c"
	for name, row := range map[string]struct{ key, value string }{
		"password=":                   {"reason", "password=hunter2"},
		"passwd=":                     {"path", "passwd=hunter2"},
		"token=":                      {"argv", "token=abc123"},
		"secret=":                     {"reason", "secret=abc123"},
		"api_key=":                    {"path", "api_key=abc123"},
		"apikey=":                     {"argv", "apikey=abc123"},
		"api-key":                     {"reason", "the api-key rotated last night"},
		"cookie:":                     {"path", "cookie: sessionid=abc123"},
		"set-cookie":                  {"argv", "set-cookie: sessionid=abc123"},
		"x-api-key":                   {"reason", "x-api-key: abc123"},
		"jwt shape":                   {"path", jwt},
		"leading ?key=":               {"path", "https://www.googleapis.com/books/v1/volumes?q=x&key=AIzaPLANTEDKEY"},
		"case-insensitive Key=":       {"path", "https://example.test/?Key=PLANTEDKEY"},
		"x-subscription-token header": {"path", "X-Subscription-Token: brave-planted-token"},
	} {
		if got := Scrub(nil, slog.String(row.key, row.value)).Value.String(); got != redactedValue {
			t.Errorf("%s: Scrub(%s=%q) = %q, want refused", name, row.key, row.value, got)
		}
	}
	for name, row := range map[string]struct{ key, value string }{
		"tokenizer word":      {"reason", "the tokenizer split the input"},
		"secretary word":      {"path", "ask the secretary for the file"},
		"cookies filename":    {"path", "/var/lib/pfm/cache/cookies.txt"},
		"plain file path":     {"path", "/var/lib/pfm/internal/obs/scrub.go"},
		"normal argv":         {"argv", "git status --short"},
		"monkey= is not key=": {"path", "https://zoo.example/animals?monkey=1&turkey=roast"},
	} {
		if got := Scrub(nil, slog.String(row.key, row.value)).Value.String(); got != row.value {
			t.Errorf("%s: Scrub(%s=%q) = %q, want kept whole", name, row.key, row.value, got)
		}
	}
}

// Nested values are walked: a secret inside a slice, a wrapped error or a map
// keyed by a secret-shaped name (the whole field refused) never survives.
func TestScrubWalksNestedAnyValues(t *testing.T) {
	for _, row := range []struct {
		name  string
		value any
		want  string // what argv holds
	}{
		{"slice of strings", []string{"ok", "Bearer sk-PLANTEDSLICE"}, redactedValue},
		{
			"map keyed by a secret-shaped name",
			map[string]string{"password": "PLANTEDMAPVALUE", "region": "us-east"},
			redactedValue,
		},
		{"a map with nothing secret-shaped", map[string]string{"region": "us-east"}, "map[region:us-east]"},
		{"wrapped error", fmt.Errorf("document search failed: %w", errors.New("token=PLANTEDWRAPPED")), redactedValue},
		{"plain slice", []string{"one", "two"}, "[one two]"},
	} {
		t.Run(row.name, func(t *testing.T) {
			ctx, recorder := Test(t)
			Logger(ctx).Info("probe", "argv", row.value)
			noSecrets(t, recorder.Raw(), "PLANTED")
			if got, _ := onlyRecord(t, recorder).Field("argv"); got != row.want {
				t.Fatalf("argv = %v, want %s", got, row.want)
			}
		})
	}
}

func TestScrubRenamesTimeToTS(t *testing.T) {
	ctx, recorder := Test(t)
	Logger(ctx).Info("probe")
	wantFields(t, onlyRecord(t, recorder), fields{FieldTime: logged, slog.TimeKey: nil})
}

// The same law at DEBUG with every shape field a middleware reports, each declared.
func TestScrubAtDebugWithTheShapeFields(t *testing.T) {
	ctx, recorder := Test(t)
	shape := []string{
		"argc", "host", "path", "status", "bytes", "rows", "table", "kind", "op", "tool", "route", "method", "hook",
		"decision", "reason", "prior", "next", "cause", "subcmd", "target", "retries", "pid", FieldComp,
	}
	for _, key := range shape {
		if !Declared(key) {
			t.Fatalf("shape field %q is not declared", key)
		}
	}
	const (
		key    = "sk-ant-api03-PLANTEDKEY"
		bearer = "Bearer PLANTEDTOKEN.SIG"
		header = "Authorization: Basic UExBTlRFRA=="
		prompt = "You are a helpful assistant; the user's planted prompt body"
	)
	Logger(Component(ctx, "http.out")).Debug("http.out.request",
		"path", "/v1/messages?key="+key,
		"reason", bearer,
		"target", header,
		"authorization", header,
		"prompt", prompt,
		"body", prompt,
		"argc", 3,
	)
	noSecrets(t, recorder.Raw(), "PLANTEDKEY", "PLANTEDTOKEN", "UExBTlRFRA", "planted prompt body")
	wantRecord(t, onlyRecord(t, recorder), "http.out.request", slog.LevelDebug, fields{
		"authorization": redactedValue, "prompt": redactedValue, "body": redactedValue,
		"argc": float64(3), FieldComp: "http.out",
	})
}
