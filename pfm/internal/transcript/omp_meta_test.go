package transcript

import (
	"context"
	"os"
	"strings"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

func TestOMPMetaAndIncrementalReader(t *testing.T) {
	path := writeOMP(t, ompRewound()...)
	engine := string(pfmengine.OMP)
	reader := new(Reader)
	reading, err := reader.Read(context.Background(), path, engine, 0)
	if err != nil {
		t.Fatal(err)
	}
	meta := reading.Meta
	if meta.Model != "m2" || meta.ContextTokens != 42 || meta.HumanPrompts != 2 || meta.TurnClosed ||
		reading.Last.Tool != "bash" {
		t.Errorf("reading = %+v, last %+v; want m2, 42 context tokens, 2 prompts, an open turn on bash", meta,
			reading.Last)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	closing := ompLineOf("a4", "a3", "09",
		`"role":"assistant","content":[],"model":"m2","stopReason":"error","errorMessage":"overloaded"`)
	if _, err := file.WriteString("\n" + closing + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	reading, err = reader.Read(context.Background(), path, engine, 0)
	if err != nil || !reading.Meta.TurnClosed || Condensed(reading.Last) != "E unknown: overloaded" {
		t.Errorf("after the error: %+v, last %q, %v; want a closed turn ending on it", reading.Meta,
			Condensed(reading.Last), err)
	}
	whole, err := ReadNewest(context.Background(), path, engine, 0)
	if err != nil || whole != reading {
		t.Errorf("ReadNewest = %+v, %v; want the incremental reading %+v", whole, err, reading)
	}
}

func TestOMPTierIsWhatOMPRestores(t *testing.T) {
	change := func(id, parent, members string) string {
		return `{"id":"` + id + `","parentId":"` + parent + `","timestamp":"2026-10-04T08:00:20.000Z",` + members + `}`
	}
	answered := ompRewound()
	chosen := append(ompRewound(),
		change("c1", "a3", `"type":"model_change","model":"p/chosen"`),
		change("c2", "c1", `"type":"model_change","model":"p/spare","role":"fallback"`),
		change("c3", "c2", `"type":"thinking_level_change","thinkingLevel":"high","configured":"auto"`))
	answered[5] = strings.Replace(answered[5], `"model":"m2"`, `"model":"m2","provider":"p"`, 1)
	for _, row := range []struct {
		lines         []string
		model, effort string
	}{{answered, "p/m2", ""}, {chosen, "p/chosen", "auto"}} {
		model, effort, err := OMPTier(writeOMP(t, row.lines...))
		if err != nil || model != row.model || effort != row.effort {
			t.Errorf("OMPTier = %q, %q, %v; want %q, %q", model, effort, err, row.model, row.effort)
		}
	}
}
