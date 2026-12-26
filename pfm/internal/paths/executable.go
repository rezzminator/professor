package paths

import (
	"errors"
	"fmt"
	"os"
)

// ExecutableFile reports why path is not an executable regular file; a link is followed, so a stable
// link to an installed version qualifies.
func ExecutableFile(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("not a regular file (%s)", info.Mode().Type())
	}
	if info.Mode().Perm()&0o111 == 0 {
		return errors.New("not executable")
	}
	return nil
}
