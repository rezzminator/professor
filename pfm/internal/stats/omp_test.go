package stats

import "testing"

// An omp chat's tokens are its assistant messages' and its side calls', whole.
func TestOMPUsageCounts(t *testing.T) {
	entry := &tokenCacheEntry{}
	for _, line := range []string{
		`{"type":"title","v":1,"title":"Prune","updatedAt":"x","pad":""}`,
		`{"type":"message","id":"a","message":{"role":"user","content":"hi"}}`,
		`{"type":"message","id":"b","message":{"role":"assistant","usage":{"input":1,"output":20,"cacheRead":300,"cacheWrite":4000}}}`,
		`{"type":"model_usage","id":"c","usage":{"input":50000,"output":0}}`,
	} {
		if err := applyTokenRecord(entry, []byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	if entry.ompTokens != 54321 || !entry.known {
		t.Errorf("omp tokens = %d, known %v; want 54321, true", entry.ompTokens, entry.known)
	}
	if applyTokenRecord(entry, []byte(`{"type":"model_usage","usage":{"input":-1}}`)) == nil {
		t.Error("a negative count was taken")
	}
}

// omp's three letters are part of other programs' names.
func TestEngineCommandReadsOMPAsAWholeWord(t *testing.T) {
	for command, want := range map[string]bool{
		"/opt/bin/omp": true, "omp": true, "docker-compose": false, "composer": false, "claude.exe": true,
	} {
		if got := engineCommand(command); got != want {
			t.Errorf("engineCommand(%q) = %v, want %v", command, got, want)
		}
	}
}
