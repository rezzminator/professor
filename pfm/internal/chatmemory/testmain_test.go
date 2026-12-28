package chatmemory

import (
	"fmt"
	"os"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// seatHome is this install's home: a directory of the test's own, for what the product reads under it.
var seatHome string

func TestMain(m *testing.M) { os.Exit(runInOwnHome(m)) }

func runInOwnHome(m *testing.M) int {
	home, err := testjail.CreateShortRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, "chatmemory tests: make their home:", err)
		return 1
	}
	defer func() {
		if err := os.RemoveAll(home); err != nil {
			fmt.Fprintln(os.Stderr, "chatmemory tests: remove their home:", err)
		}
	}()
	seatHome = home
	return testjail.Run(m)
}
