package proc

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/noonat/ratchet/internal/errors"
)

// gitRepositoryVariables are what git uses to choose a repository, as
// git rev-parse --local-env-vars lists them. Git sets some for its hooks, and
// ratchet check can run as one (STA-15). A test compares this list with the
// installed git's.
var gitRepositoryVariables = []string{
	"GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_COMMON_DIR",
	"GIT_CONFIG",
	"GIT_CONFIG_COUNT",
	"GIT_CONFIG_PARAMETERS",
	"GIT_DIR",
	"GIT_GRAFT_FILE",
	"GIT_IMPLICIT_WORK_TREE",
	"GIT_INDEX_FILE",
	"GIT_NO_REPLACE_OBJECTS",
	"GIT_OBJECT_DIRECTORY",
	"GIT_PREFIX",
	"GIT_REPLACE_REF_BASE",
	"GIT_SHALLOW_FILE",
	"GIT_WORK_TREE",
}

// withoutGitRepository returns a copy of env without those variables. The copy
// is never nil.
func withoutGitRepository(env []string) []string {
	kept := []string{}
	for _, v := range env {
		name, _, _ := strings.Cut(v, "=")
		if !slices.Contains(gitRepositoryVariables, name) {
			kept = append(kept, v)
		}
	}
	return kept
}

// LookPath returns the absolute path of the program with that name on the PATH
// of env, the environment the caller passes to the child. It skips relative and
// empty entries, which would be read from a working directory.
func LookPath(name string, env []string) (string, error) {
	if name == "" || strings.ContainsRune(name, filepath.Separator) {
		return "", errors.New("a program is looked up by its name, not \"" + name + "\"")
	}
	path := ""
	for _, v := range env {
		// The child gets the last value of a name that is given twice.
		if value, ok := strings.CutPrefix(v, "PATH="); ok {
			path = value
		}
	}
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			continue
		}
		candidate := filepath.Join(dir, name)
		info, err := os.Stat(candidate)
		if err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return candidate, nil
		}
	}
	return "", errors.New(name + " is not on the PATH \"" + path + "\"")
}
