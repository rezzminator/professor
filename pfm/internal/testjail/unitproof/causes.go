package main

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	refused  = regexp.MustCompile(`UNIT-NET REFUSED (start|lookup): (\S+)`)
	tripped  = regexp.MustCompile(`UNIT-PROOF TRIPWIRE (\S+)`)
	netDir   = regexp.MustCompile(`/u\d+/([A-Z_][A-Z0-9_]*)(?:/|\b)`)
	frame    = regexp.MustCompile(`^\s*(=== (RUN|PAUSE|CONT|NAME)|--- (PASS|FAIL|SKIP)|PASS\s*$|FAIL\s*$|ok\s|FAIL\s)`)
	noTool   = regexp.MustCompile(`(?i)is not installed|not on PATH|executable file not found|not found in \$PATH`)
	location = regexp.MustCompile(`^\S+\.go:\d+: `)
)

// told is a test's own output lines, trimmed: go test's framing and the empty ones left out.
func told(output []string) []string {
	var lines []string
	for _, line := range output {
		if trimmed := strings.TrimSpace(line); trimmed != "" && !frame.MatchString(line) {
			lines = append(lines, trimmed)
		}
	}
	return lines
}

// causeOf names why a test failed or skipped and the output line that says so.
func causeOf(output []string, action string) (cause, evidence string) {
	lines := told(output)
	for _, sign := range []struct {
		seen *regexp.Regexp
		name func(match []string) string
	}{
		{refused, func(m []string) string { return m[1] + ":" + path.Base(m[2]) }},
		{tripped, func(m []string) string { return "tripwire:" + m[1] }},
		{netDir, func(m []string) string { return "net-dir:" + m[1] }},
	} {
		for _, line := range lines {
			if match := sign.seen.FindStringSubmatch(line); match != nil {
				return sign.name(match), line
			}
		}
	}
	first := ""
	if len(lines) > 0 {
		first = lines[0]
	}
	if action == skipped {
		return "skip:" + location.ReplaceAllString(first, ""), first
	}
	return "unclassified", first
}

type causeRow struct {
	cause    string
	key      testKey
	evidence string
}

func (v *verdict) writeCauses() error {
	for _, action := range v.status {
		v.counts[action]++
	}
	for _, key := range slices.SortedFunc(maps.Keys(v.status), compareTests) {
		if v.status[key] == passed {
			continue
		}
		cause, evidence := causeOf(v.outputs[key], v.status[key])
		if v.status[key] == skipped && noTool.MatchString(cause) {
			v.missingTool++
		}
		v.causes = append(v.causes, causeRow{cause, key, evidence})
	}
	for _, key := range v.failing() {
		if key.test == wholeBinary {
			cause, evidence := causeOf(v.outputs[key], failed)
			v.causes = append(v.causes, causeRow{cause, key, evidence})
			v.counts[failed]++
		}
	}
	var body strings.Builder
	totals := map[string]int{}
	for _, row := range v.causes {
		fmt.Fprintf(
			&body,
			"%s\t%s\t%s\t%s\n",
			row.cause,
			row.key.pkg,
			row.key.test,
			firstRunes(oneCell.Replace(row.evidence), 300),
		)
		totals[row.cause]++
	}
	causes := slices.SortedFunc(maps.Keys(totals), func(a, b string) int {
		return cmp.Or(cmp.Compare(totals[b], totals[a]), cmp.Compare(a, b))
	})
	for _, cause := range causes {
		fmt.Fprintf(&body, "%s\t%d\n", cause, totals[cause])
	}
	if err := os.WriteFile(filepath.Join(v.out, "causes.tsv"), []byte(body.String()), 0o644); err != nil {
		return fmt.Errorf("write the causes: %w", err)
	}
	return nil
}
