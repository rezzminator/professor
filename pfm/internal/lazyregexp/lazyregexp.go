// Package lazyregexp compiles a package-level regular expression at its first
// use: pfm starts a process per hook and status line, and compiling every
// package's patterns cost each start several milliseconds of CPU.
package lazyregexp

import (
	"regexp"
	"sync"
	"testing"
)

// Regexp is a pattern compiled once, at its first use. Its methods are
// those of regexp.Regexp that pfm calls.
type Regexp struct {
	compile func() *regexp.Regexp
}

// MustCompile declares a pattern. A malformed one panics as regexp.MustCompile does: at
// first use, or at once in a test binary, so no bad pattern ships unseen.
func MustCompile(pattern string) *Regexp {
	return MustCompileFunc(func() string { return pattern })
}

// MustCompileFunc is MustCompile of a pattern itself made at the first use.
func MustCompileFunc(pattern func() string) *Regexp {
	lazy := &Regexp{compile: sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(pattern()) })}
	if testing.Testing() {
		lazy.compile()
	}
	return lazy
}

// Regexp is the compiled pattern, for a caller that passes it on.
func (lazy *Regexp) Regexp() *regexp.Regexp { return lazy.compile() }

func (lazy *Regexp) String() string { return lazy.compile().String() }

func (lazy *Regexp) MatchString(s string) bool { return lazy.compile().MatchString(s) }

func (lazy *Regexp) FindIndex(b []byte) []int { return lazy.compile().FindIndex(b) }

func (lazy *Regexp) FindSubmatch(b []byte) [][]byte { return lazy.compile().FindSubmatch(b) }

func (lazy *Regexp) FindSubmatchIndex(b []byte) []int { return lazy.compile().FindSubmatchIndex(b) }

func (lazy *Regexp) FindStringSubmatch(s string) []string {
	return lazy.compile().FindStringSubmatch(s)
}

func (lazy *Regexp) ReplaceAllString(src, repl string) string {
	return lazy.compile().ReplaceAllString(src, repl)
}

func (lazy *Regexp) FindAllString(s string, n int) []string {
	return lazy.compile().FindAllString(s, n)
}

func (lazy *Regexp) FindAllStringSubmatch(s string, n int) [][]string {
	return lazy.compile().FindAllStringSubmatch(s, n)
}

func (lazy *Regexp) FindAllStringIndex(s string, n int) [][]int {
	return lazy.compile().FindAllStringIndex(s, n)
}

func (lazy *Regexp) Match(b []byte) bool {
	return lazy.compile().Match(b)
}

func (lazy *Regexp) FindStringIndex(s string) []int {
	return lazy.compile().FindStringIndex(s)
}

func (lazy *Regexp) FindAllSubmatch(b []byte, n int) [][][]byte {
	return lazy.compile().FindAllSubmatch(b, n)
}

func (lazy *Regexp) FindString(s string) string {
	return lazy.compile().FindString(s)
}

func (lazy *Regexp) ReplaceAllLiteralString(src, repl string) string {
	return lazy.compile().ReplaceAllLiteralString(src, repl)
}

func (lazy *Regexp) FindAllStringSubmatchIndex(s string, n int) [][]int {
	return lazy.compile().FindAllStringSubmatchIndex(s, n)
}
