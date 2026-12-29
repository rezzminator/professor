package main

import (
	"cmp"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// request is one call stopped before the kernel runs it.
type request struct {
	name  string
	paths []asked
	argv  []string // an exec's words
	peer  string   // a socket call's address as text, a unix path bare
	unix  bool     // peer is a unix path
	// alive reports whether the call is still waiting for its answer: a task killed meanwhile never ran it,
	// and what was read of it may be another task's.
	alive func() bool
}

type reachKey struct{ kind, target string }

type reachRow struct {
	reachKey
	count  int
	sample string
}

// call judges one path call and adds a row for each path outside the zones.
func (j *judge) call(r *request) {
	if r.name == "chdir" && r.paths[0].path != "" && r.paths[0].path[0] != '/' {
		return // a relative step is no path: every later relative one is named by the directory it led to
	}
	for i := range r.paths {
		a := &r.paths[i]
		p := a.target(r.name)
		if p == "" {
			continue
		}
		switch {
		case r.name == "mkdir" || r.name == "mkdirat":
			if path.Dir(p) == j.systmp && ownedName.MatchString(path.Base(p)) && nothingAt(p) && r.alive() {
				j.owned[p] = struct{}{}
			}
		case a.path == terminalMaster && strings.HasPrefix(r.name, "open") && !nothingAt(p) && r.alive():
			j.ownTerminals = true
		}
		if j.allows(p, a.mode) {
			continue
		}
		kind := "read"
		if a.mode == writes {
			kind = "write"
		}
		j.add(r, kind, j.show(p))
	}
}

// exec judges a program start: the test binary's own is the first, any other a row.
func (j *judge) exec(r *request) (own bool) {
	target := r.paths[0].target(r.name)
	if !j.started && target == j.binary {
		j.started = true
		return true
	}
	if len(r.argv) == 0 {
		j.add(r, "exec", r.paths[0].path)
		return false
	}
	words := append([]string{path.Base(r.argv[0])}, r.argv[1:]...)
	j.add(r, "exec", firstRunes(strings.Join(words, " "), 200))
	return false
}

// socket judges a connect or a bind: a loopback address, or a unix path in a run-made directory, is allowed.
func (j *judge) socket(r *request) {
	switch {
	case r.peer == "":
	case !r.unix:
		j.add(r, "socket", r.peer)
	default:
		if p := r.paths[0].target(r.name); !j.isOwned(p) {
			j.add(r, "socket", j.show(p))
		}
	}
}

func (j *judge) add(r *request, kind, target string) {
	if !r.alive() {
		return
	}
	key := reachKey{kind, target}
	row := j.reach[key]
	if row == nil {
		row = &reachRow{reachKey: key, sample: r.text()}
		j.reach[key] = row
	}
	row.count++
}

// fail records a call that could not be judged: the run ends in ERROR, never in a pass.
func (j *judge) fail(format string, args ...any) {
	j.blind++
	if j.blind == 1 {
		j.firstBlind = fmt.Sprintf(format, args...)
	}
}

// err is what fail collected, nil when every call was judged.
func (j *judge) err() error {
	if j.blind == 0 {
		return nil
	}
	return fmt.Errorf("%d calls could not be judged, first %s", j.blind, j.firstBlind)
}

// text is the row's sample: the call as it was made, before the kernel answered it.
func (r *request) text() string {
	var words []string
	for _, a := range r.paths {
		switch {
		case a.void:
			words = append(words, "<"+a.dir+">", "NULL")
		case a.path == "" || a.path[0] != '/':
			words = append(words, "<"+a.dir+">", fmt.Sprintf("%q", a.path))
		default:
			words = append(words, fmt.Sprintf("%q", a.path))
		}
		if r.argv == nil && r.peer == "" {
			words = append(words, map[access]string{reads: "read", writes: "write"}[a.mode])
		}
	}
	if r.argv != nil {
		words = append(words, fmt.Sprintf("%q", r.argv))
	}
	if r.peer != "" && !r.unix {
		words = append(words, r.peer)
	}
	return firstRunes(r.name+"("+strings.Join(words, ", ")+")", 300)
}

// firstRunes is the first n characters of text.
func firstRunes(text string, n int) string {
	if characters := []rune(text); len(characters) > n {
		return string(characters[:n])
	}
	return text
}

var oneCell = strings.NewReplacer("\t", " ", "\n", " ")

// write stores the reach rows and the checkout paths asked for as out/{reach,reads}/{slug}.tsv.
func (j *judge) write(slug string) error {
	rows := make([]*reachRow, 0, len(j.reach))
	for _, row := range j.reach {
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(a, b *reachRow) int {
		return cmp.Or(cmp.Compare(a.kind, b.kind), cmp.Compare(a.target, b.target))
	})
	var reach, looked strings.Builder
	for _, row := range rows {
		fmt.Fprintf(
			&reach,
			"%s\t%s\t%d\t%s\n",
			row.kind,
			oneCell.Replace(row.target),
			row.count,
			oneCell.Replace(row.sample),
		)
	}
	names := make([]string, 0, len(j.looked))
	for name := range j.looked {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		looked.WriteString(name + "\n")
	}
	for dir, body := range map[string]string{"reach": reach.String(), "reads": looked.String()} {
		file := filepath.Join(j.out, dir, slug+".tsv")
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return fmt.Errorf("write %s: %w", file, err)
		}
		if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", file, err)
		}
	}
	return nil
}
