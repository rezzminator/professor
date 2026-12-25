package statusline

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/cachedline"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/filelock"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// pulseNow is a render time on the pulse's five-second grid.
var pulseNow = time.Unix(1_790_000_000, 0)

// pulseTraceReadings is a trace that holds every kind of step over fifteen
// cells: no growth, both growth levels, a compaction, and a recount that sheds
// a few tokens; the newest six, the pulse's width, hold no step of 5,000.
func pulseTraceReadings() []pulseReading {
	at := func(seconds int) int64 { return pulseNow.Add(time.Duration(seconds) * time.Second).UnixMilli() }
	return []pulseReading{
		{At: at(-80), Tokens: 9_000},
		{At: at(-72), Tokens: 10_000},
		{At: at(-62), Tokens: 10_300},
		{At: at(-41), Tokens: 13_500},
		{At: at(-33), Tokens: 63_500},
		{At: at(-22), Tokens: 12_000},
		{At: at(-11), Tokens: 11_990},
		{At: at(-3), Tokens: 12_240},
		{At: at(0), Tokens: 12_241},
	}
}

// The agent row's scale, row for row (plugins/professor/tests/pulse.test.ts):
// a chat's trace and its agents' must mean the same growth by the same glyph.
func TestPulseLevelIsTheAgentRowsScale(t *testing.T) {
	cases := []struct {
		grown int64
		level int
	}{
		{-90_000, pulseLevelDrop},
		{-1_001, pulseLevelDrop},
		{-1_000, pulseLevelDrop},
		{-999, 0},
		{-1, 0},
		{0, 0},
		{1, 1},
		{4_999, 1},
		{5_000, 2},
		{1_000_000, 2},
	}
	for _, tc := range cases {
		if got := pulseLevel(tc.grown); got != tc.level {
			t.Errorf("pulseLevel(%d) = %d, want %d", tc.grown, got, tc.level)
		}
	}
}

func TestGaugeLitIsTheAgentRowsFill(t *testing.T) {
	cases := []struct {
		used, window int64
		lit          int
	}{
		{0, 1_000, 0},
		{1, 1_000, 1},
		{187, 1_000, 1},
		{188, 1_000, 2},
		{500, 1_000, 4},
		{937, 1_000, 7},
		{999, 1_000, 7},
		{1_000, 1_000, 8},
		{1_500, 1_000, 8},
		{10, 0, 0},
	}
	for _, tc := range cases {
		if got := gaugeLit(tc.used, tc.window, gaugeCells); got != tc.lit {
			t.Errorf("gaugeLit(%d, %d, %d) = %d, want %d", tc.used, tc.window, gaugeCells, got, tc.lit)
		}
	}
}

func TestPulseStripDrawsEachStepsGrowth(t *testing.T) {
	first := []pulseReading{{At: pulseNow.Add(-12 * time.Second).UnixMilli(), Tokens: 700}}
	for _, tc := range []struct {
		name     string
		readings []pulseReading
		cells    int
		want     string
		grown    int64
	}{
		{
			name: "every kind of step", readings: pulseTraceReadings(), cells: 15, grown: 1,
			want: "\x1b[38;5;245m·\x1b[0m\x1b[38;5;117m•\x1b[0m\x1b[38;5;245m···\x1b[0m\x1b[38;5;117m•\x1b[0m" +
				"\x1b[38;5;245m·\x1b[0m\x1b[38;5;117m●\x1b[0m\x1b[38;5;245m·\x1b[0m\x1b[38;5;117m↓\x1b[0m" +
				"\x1b[38;5;245m···\x1b[0m\x1b[38;5;117m••\x1b[0m",
		},
		{
			name: "the pulse keeps the newest steps", readings: pulseTraceReadings(), cells: pulseCells, grown: 1,
			want: "\x1b[38;5;117m↓\x1b[0m\x1b[38;5;245m···\x1b[0m\x1b[38;5;117m••\x1b[0m",
		},
		{
			name: "steps before the first reading are unborn, drawn as quiet ones", readings: first, cells: pulseCells,
			want: "\x1b[38;5;245m······\x1b[0m",
		},
		{
			name: "no reading at all", cells: pulseCells,
			want: "\x1b[38;5;245m······\x1b[0m",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			strip, grown := pulseTrace(tc.readings, pulseNow, tc.cells)
			if got := pulseStrip(strip); got != tc.want {
				t.Errorf("strip = %q, want %q", got, tc.want)
			}
			if grown != tc.grown {
				t.Errorf("grown = %d, want %d", grown, tc.grown)
			}
		})
	}
}

func TestPulseReadingsKeepOneReadingAStepAndOnlyWhatTheStripNeeds(t *testing.T) {
	var warn bytes.Buffer
	runtime := Runtime{CacheDir: t.TempDir(), Warn: &warn}
	path := filepath.Join(runtime.CacheDir, "cc-sl-pulse-session-1")
	for _, step := range []struct {
		name   string
		after  time.Duration
		tokens int64
		known  bool
		want   []pulseReading
		file   string
	}{
		{
			name: "the first reading", tokens: 1_000, known: true,
			want: []pulseReading{{At: 1_790_000_000_000, Tokens: 1_000}},
			file: `[{"at":1790000000000,"tokens":1000}]`,
		},
		{
			name: "a second render in the same step replaces it", after: 2 * time.Second, tokens: 1_200, known: true,
			want: []pulseReading{{At: 1_790_000_002_000, Tokens: 1_200}},
			file: `[{"at":1790000002000,"tokens":1200}]`,
		},
		{
			name: "a later step that reads the only reading's size adds none", after: 5 * time.Second, tokens: 1_200,
			known: true,
			want:  []pulseReading{{At: 1_790_000_002_000, Tokens: 1_200}},
			file:  `[{"at":1790000002000,"tokens":1200}]`,
		},
		{
			name: "the next step adds one", after: 5 * time.Second, tokens: 1_500, known: true,
			want: []pulseReading{{At: 1_790_000_002_000, Tokens: 1_200}, {At: 1_790_000_005_000, Tokens: 1_500}},
			file: `[{"at":1790000002000,"tokens":1200},{"at":1790000005000,"tokens":1500}]`,
		},
		{
			name: "a render that knows no size adds none", after: 10 * time.Second,
			want: []pulseReading{{At: 1_790_000_002_000, Tokens: 1_200}, {At: 1_790_000_005_000, Tokens: 1_500}},
			file: `[{"at":1790000002000,"tokens":1200},{"at":1790000005000,"tokens":1500}]`,
		},
		{
			name: "a later step that reads the same size adds none", after: 12 * time.Second, tokens: 1_500, known: true,
			want: []pulseReading{{At: 1_790_000_002_000, Tokens: 1_200}, {At: 1_790_000_005_000, Tokens: 1_500}},
			file: `[{"at":1790000002000,"tokens":1200},{"at":1790000005000,"tokens":1500}]`,
		},
		{
			name: "the reading one step before the strip stays, the one before it goes", after: 130 * time.Second,
			tokens: 1_800, known: true,
			want: []pulseReading{{At: 1_790_000_005_000, Tokens: 1_500}, {At: 1_790_000_130_000, Tokens: 1_800}},
			file: `[{"at":1790000005000,"tokens":1500},{"at":1790000130000,"tokens":1800}]`,
		},
		{
			name: "past the strip only the newest older reading stays", after: 300 * time.Second, tokens: 2_000,
			known: true,
			want:  []pulseReading{{At: 1_790_000_130_000, Tokens: 1_800}, {At: 1_790_000_300_000, Tokens: 2_000}},
			file:  `[{"at":1790000130000,"tokens":1800},{"at":1790000300000,"tokens":2000}]`,
		},
	} {
		got := pulseReadings(runtime, "session-1", pulseNow.Add(step.after), step.tokens, step.known)
		if !reflect.DeepEqual(got, step.want) {
			t.Fatalf("%s: readings = %v, want %v", step.name, got, step.want)
		}
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(body) != step.file {
			t.Fatalf("%s: %s holds %s, want %s", step.name, path, body, step.file)
		}
	}
	if warn.String() != "" {
		t.Fatalf("warned %q, want nothing", warn.String())
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("%s has mode %o, want 600", path, got)
	}
}

func TestPulseReadingsNameAFileTheyCannotUse(t *testing.T) {
	locks := "cc-sl-paced-" + strconv.Itoa(os.Getuid()) // the private directory the session's lock is in
	for _, tc := range []struct {
		name    string
		session string
		plant   func(t *testing.T, path string)
		want    []pulseReading
		warn    string
		entries []string
	}{
		{name: "no session id", session: ""},
		{name: "a session id that is no file name", session: "../escape"},
		{
			name: "a file that does not parse starts again", session: "session-1",
			plant: func(t *testing.T, path string) {
				t.Helper()
				if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			want:    []pulseReading{{At: 1_790_000_000_000, Tokens: 500}},
			warn:    "statusline: parse pulse readings {path}: unexpected end of JSON input\n",
			entries: []string{locks, "cc-sl-pulse-session-1"},
		},
		{
			name: "a path that cannot be read has no trace", session: "session-1",
			plant: func(t *testing.T, path string) {
				t.Helper()
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			},
			warn:    "statusline: read pulse readings {path}: read {path}: is a directory\n",
			entries: []string{locks, "cc-sl-pulse-session-1"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var warn bytes.Buffer
			runtime := Runtime{CacheDir: t.TempDir(), Warn: &warn}
			path := filepath.Join(runtime.CacheDir, "cc-sl-pulse-"+tc.session)
			if tc.plant != nil {
				tc.plant(t, path)
			}
			got := pulseReadings(runtime, tc.session, pulseNow, 500, true)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("readings = %v, want %v", got, tc.want)
			}
			wantWarn := bytes.ReplaceAll([]byte(tc.warn), []byte("{path}"), []byte(path))
			if warn.String() != string(wantWarn) {
				t.Errorf("warned %q, want %q", warn.String(), wantWarn)
			}
			var entries []string
			listed, err := os.ReadDir(runtime.CacheDir)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range listed {
				entries = append(entries, entry.Name())
			}
			if !reflect.DeepEqual(entries, tc.entries) {
				t.Errorf("%s holds %v, want %v", runtime.CacheDir, entries, tc.entries)
			}
		})
	}
}

// A second render of one session waits for the first's write: neither reading is lost.
func TestPulseReadingsOfTwoRendersAreBothKept(t *testing.T) {
	testwait.ExactBounds(t)
	fake := clock.NewFake(pulseNow)
	testwait.ProcessClock(t, fake)
	var warn bytes.Buffer
	runtime := Runtime{CacheDir: t.TempDir(), Warn: &warn}
	dir, err := cachedline.Dir(runtime.CacheDir)
	if err != nil {
		t.Fatal(err)
	}
	lock, held, err := filelock.Take("pulse lock", filepath.Join(dir, "pulse-session-1.lock"))
	if err != nil || !held {
		t.Fatalf("take lock held=%v err=%v", held, err)
	}
	done := make(chan []pulseReading, 1)
	go func() { done <- pulseReadings(runtime, "session-1", pulseNow.Add(5*time.Second), 1_500, true) }()
	testwait.Until(t, "the second render to return or wait for the first", func() (bool, string) {
		if len(done) > 0 {
			return true, "returned"
		}
		return testwait.Blocked("clock.(*Fake).Sleep", "filelock.Wait")
	})
	// The first render writes while it holds the session.
	path := filepath.Join(runtime.CacheDir, "cc-sl-pulse-session-1")
	if err := os.WriteFile(path, []byte(`[{"at":1790000000000,"tokens":1000}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	testwait.Drive(t, "the second render", fake, func() { <-done })
	body, err := os.ReadFile(path)
	if want := `[{"at":1790000000000,"tokens":1000},{"at":1790000005000,"tokens":1500}]`; err != nil ||
		string(body) != want || warn.Len() != 0 {
		t.Fatalf("%s holds %s (%v, warnings %q), want %s", path, body, err, warn.String(), want)
	}
}

// TestPulseReadingsNeverStallAStatusLine: a holder that never lets go costs a
// render with a new reading pulseLockWait and the reading, and a render with
// none does not wait at all.
func TestPulseReadingsNeverStallAStatusLine(t *testing.T) {
	testwait.ExactBounds(t)
	fake := clock.NewFake(pulseNow)
	testwait.ProcessClock(t, fake)
	var warn bytes.Buffer
	runtime := Runtime{CacheDir: t.TempDir(), Warn: &warn}
	dir, err := cachedline.Dir(runtime.CacheDir)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(runtime.CacheDir, "cc-sl-pulse-session-1")
	const kept = `[{"at":1790000000000,"tokens":1000}]`
	if err := os.WriteFile(path, []byte(kept), 0o600); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(dir, "pulse-session-1.lock")
	lock, held, err := filelock.Take("pulse lock", lockPath)
	if err != nil || !held {
		t.Fatalf("take lock held=%v err=%v", held, err)
	}
	defer func() {
		if err := lock.Close(); err != nil {
			t.Error(err)
		}
	}()
	want := []pulseReading{{At: 1_790_000_000_000, Tokens: 1_000}}
	for _, row := range []struct {
		name   string
		tokens int64
		waited time.Duration
		warned string
	}{
		{name: "nothing to add", tokens: 1_000},
		{
			name: "a new reading", tokens: 1_500, waited: pulseLockWait,
			warned: "statusline: pulse readings " + path + " (adding none): lock session lock " + lockPath +
				": still held after 500ms\n",
		},
	} {
		warn.Reset()
		start := fake.Now()
		var got []pulseReading
		testwait.Drive(t, row.name, fake, func() {
			got = pulseReadings(runtime, "session-1", pulseNow.Add(5*time.Second), row.tokens, true)
		})
		body, err := os.ReadFile(path)
		if waited := fake.Now().Sub(start); err != nil || string(body) != kept || !slices.Equal(got, want) ||
			waited != row.waited || warn.String() != row.warned {
			t.Fatalf("%s: got %v in %v, file %s (%v), warnings %q", row.name, got, waited, body, err, warn.String())
		}
	}
}
