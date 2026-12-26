package doctor

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// pfmPathWarningsWithEnv checks both precedence and byte identity: a copied
// binary later on PATH can become the active one after a shell or toolchain
// change, so checking command resolution alone is insufficient.
func pfmPathWarningsWithEnv(home, pathEnvironment string, env paths.Env) []string {
	canonical := filepath.Join(home, ".local", "bin", "pfm")
	canonical, _ = filepath.Abs(canonical)
	targetHome, _ := filepath.Abs(home)
	jailed := env.Get(paths.EnvHome) != "" || env.Get("PFM_DEV_FENCE") != ""
	// A canonical binary that cannot be hashed leaves only the byte comparison
	// unknown: which pfm PATH resolves first is still reported.
	var warnings []string
	canonicalInfo, canonicalErr := readableInfo(canonical)
	if canonicalErr != nil {
		warnings = append(warnings, fmt.Sprintf("pfm_canonical=%s error=%v", canonical, canonicalErr))
	}

	seen := make(map[string]bool)
	candidates := make([]string, 0)
	for _, directory := range filepath.SplitList(pathEnvironment) {
		if directory == "" {
			directory = "."
		}
		candidate, err := filepath.Abs(filepath.Join(directory, "pfm"))
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("pfm_path_entry=%s error=%v", directory, err))
			continue
		}
		candidate = filepath.Clean(candidate)
		if seen[candidate] {
			continue
		}
		seen[candidate] = true
		if jailed {
			relative, err := filepath.Rel(targetHome, candidate)
			if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
				continue
			}
		}
		info, err := os.Stat(candidate)
		if err != nil {
			if !os.IsNotExist(err) {
				warnings = append(warnings, fmt.Sprintf("pfm_path_entry=%s error=%v", candidate, err))
			}
			continue
		}
		if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
			continue
		}
		candidates = append(candidates, candidate)
	}
	if len(candidates) == 0 {
		warnings = append(warnings, "pfm_path_resolves=not-found canonical="+canonical)
		return warnings
	}
	if candidates[0] != canonical {
		warnings = append(warnings, fmt.Sprintf(
			"pfm_path_resolves=%s canonical=%s",
			candidates[0],
			canonical,
		))
	}
	if canonicalErr != nil {
		return warnings
	}
	for _, candidate := range candidates {
		same, err := sameExecutable(candidate, canonical, canonicalInfo)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("pfm_hash_read=%s error=%v", candidate, err))
			continue
		}
		if !same {
			warnings = append(warnings, fmt.Sprintf(
				"pfm_hash_mismatch=%s canonical=%s",
				candidate,
				canonical,
			))
		}
	}
	return warnings
}

// sameExecutable reports whether candidate holds canonical's bytes. The same
// file, or one of another size, is answered without reading a 50 MB binary.
func sameExecutable(candidate, canonical string, canonicalInfo os.FileInfo) (bool, error) {
	info, err := readableInfo(candidate)
	if err != nil {
		return false, err
	}
	if os.SameFile(info, canonicalInfo) {
		return true, nil
	}
	if info.Size() != canonicalInfo.Size() {
		return false, nil
	}
	candidateHash, err := executableHash(candidate)
	if err != nil {
		return false, err
	}
	canonicalHash, err := executableHash(canonical)
	return candidateHash == canonicalHash, err
}

// readableInfo stats path through an open file and one read, so a file that
// cannot be read fails here even where its bytes are never compared.
func readableInfo(path string) (info os.FileInfo, err error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if _, err := file.Read(make([]byte, 1)); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return file.Stat()
}

func executableHash(path string) (sum [sha256.Size]byte, err error) {
	file, err := os.Open(path)
	if err != nil {
		return sum, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return sum, err
	}
	digest.Sum(sum[:0])
	return sum, nil
}
