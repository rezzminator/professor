package obs

import (
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
)

// fields is what a record must carry: each value exactly; nil means the field
// is absent, logged means present with any value.
type fields = map[string]any

var logged = new(struct{ byte })

// records fails unless the recorder holds exactly count records.
func records(t *testing.T, recorder *Recorder, count int) []Record {
	t.Helper()
	held := recorder.Records()
	if len(held) != count {
		t.Fatalf("records = %d, want %d: %s", len(held), count, recorder.Raw())
	}
	return held
}

func onlyRecord(t *testing.T, recorder *Recorder) Record {
	t.Helper()
	return records(t, recorder, 1)[0]
}

// wantFields fails unless record carries want.
func wantFields(t *testing.T, record Record, want fields) {
	t.Helper()
	for key, value := range want {
		got, found := record.Field(key)
		switch {
		case value == nil && found:
			t.Fatalf("%s: %s = %v, want it absent; fields %v", record.Message, key, got, record.Fields)
		case value != nil && !found:
			t.Fatalf("%s: no %q, want %v; fields %v", record.Message, key, value, record.Fields)
		case value != nil && value != any(logged) && got != value:
			t.Fatalf("%s: %s = %v (%T), want %v (%T)", record.Message, key, got, got, value, value)
		}
	}
}

// wantRecord is wantFields on a record of this message and level.
func wantRecord(t *testing.T, record Record, message string, level slog.Level, want fields) {
	t.Helper()
	if record.Message != message || record.Level != level.String() {
		t.Fatalf("record = %s at %s, want %s at %s: %v", record.Message, record.Level, message, level, record.Fields)
	}
	wantFields(t, record, want)
}

// noSecrets fails when the text holds any of the planted values.
func noSecrets(t *testing.T, text string, planted ...string) {
	t.Helper()
	for _, secret := range planted {
		if strings.Contains(text, secret) {
			t.Fatalf("%q reached the activity log: %s", secret, text)
		}
	}
}

func TestTestRecorderCapturesFieldsAndRestoresTheProcessLogger(t *testing.T) {
	before := processScope()
	ctx, recorder := Test(t)
	if processScope() == before {
		t.Fatal("obs.Test did not install its recorder as the process logger")
	}
	Logger(ctx).Warn("probe", FieldChat, "cc-1")
	wantRecord(t, onlyRecord(t, recorder), "probe", slog.LevelWarn,
		fields{FieldChat: "cc-1", "nothing-logged-this": nil})
}

// obs.Test's scope clock is the one every door reads through ctx (obs.Clock),
// so a test can drive a middleware's dur_ms.
func TestTestWithTestClockScopesTheClockEveryDoorReadsThroughObsClock(t *testing.T) {
	fake := clock.NewFake(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	ctx, recorder := Test(t, WithTestClock(fake))
	if got := Clock(ctx); got != clock.Clock(fake) {
		t.Fatalf("Clock(ctx) = %v, want the fake clock obs.Test was given", got)
	}
	end := Span(ctx, "probe")
	fake.Advance(250 * time.Millisecond)
	end(nil)
	wantFields(t, records(t, recorder, 2)[1], fields{FieldDur: float64(250)})
}

func TestRecorderReportsAnUndecodableLineAsEvidence(t *testing.T) {
	recorder := &Recorder{}
	if _, err := recorder.Write([]byte("{not json}\n")); err != nil {
		t.Fatal(err)
	}
	if onlyRecord(t, recorder).Message == "" {
		t.Fatal("an undecodable line was dropped instead of reported")
	}
}

// must ends the test on an error no case expects.
func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// closeAndReport closes what a test opened; a failed close fails it.
func closeAndReport(t testing.TB, closer io.Closer) {
	t.Helper()
	if err := closer.Close(); err != nil {
		t.Error(err)
	}
}
