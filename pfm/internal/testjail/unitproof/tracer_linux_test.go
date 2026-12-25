package main

import (
	"testing"

	"golang.org/x/sys/unix"
)

// Only a hang-up ends the proof of a binary: ending it on a poll a signal cut short would leave the binary's
// next call without a supervisor, and the kernel fails such a call.
func TestWhatAPollOfTheListenerSays(t *testing.T) {
	for _, tc := range []struct {
		events     int16
		call, over bool
	}{
		{0, false, false},
		{unix.POLLIN, true, false},
		{unix.POLLIN | unix.POLLHUP, true, false},
		{unix.POLLHUP, false, true},
		{unix.POLLERR, false, false},
	} {
		if call, over := heard(tc.events); call != tc.call || over != tc.over {
			t.Errorf("poll %#x: call %v, over %v; want %v, %v", tc.events, call, over, tc.call, tc.over)
		}
	}
}

func TestACallCutShortIsMadeAgain(t *testing.T) {
	answers, made := []unix.Errno{unix.EINTR, unix.EINTR, unix.ENOENT, 0}, 0
	errno := uninterrupted(func() unix.Errno {
		made++
		return answers[made-1]
	})
	if errno != unix.ENOENT || made != 3 {
		t.Errorf("answer %v after %d calls, want %v after 3", errno, made, unix.ENOENT)
	}
}

func TestKernelsWhoseReceiveEnds(t *testing.T) {
	for release, want := range map[string]bool{
		"5.15.0-1053-azure": false, "6.10.14-linuxkit": false, "6.11.0": true, "6.12.3-arch1-1": true, "7.0.0-42-generic": true,
		"": false, "unknown": false,
	} {
		if got := receiveEndsItself(release); got != want {
			t.Errorf("release %q: %v, want %v", release, got, want)
		}
	}
}
