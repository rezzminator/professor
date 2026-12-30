package digest

import "sort"

// tally counts labels in the order first seen, Python's Counter.
type tally struct {
	keys   []string
	counts map[string]int
}

func newTally() *tally { return &tally{counts: map[string]int{}} }

func (counter *tally) add(key string) {
	if _, seen := counter.counts[key]; !seen {
		counter.keys = append(counter.keys, key)
	}
	counter.counts[key]++
}

func (counter *tally) total() int {
	sum := 0
	for _, key := range counter.keys {
		sum += counter.counts[key]
	}
	return sum
}

// mostCommon is the tally's keys, the largest count first, ties in the order
// first seen.
func (counter *tally) mostCommon() []string {
	keys := append([]string(nil), counter.keys...)
	sort.SliceStable(
		keys,
		func(left, right int) bool { return counter.counts[keys[left]] > counter.counts[keys[right]] },
	)
	return keys
}
