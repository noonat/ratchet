package testutil

import (
	"os"
	"strings"
)

// MakeEnv returns the environment for a test that starts make, with the extra
// variables added. It drops what an outer make passes down, such as the
// variables set on its command line, and every GIT_ variable, which could point
// git at another repository (ENG-8).
func MakeEnv(extra ...string) []string {
	var env []string
	for _, v := range os.Environ() {
		name, _, _ := strings.Cut(v, "=")
		switch {
		case name == "MAKEFLAGS", name == "MFLAGS", name == "MAKELEVEL", strings.HasPrefix(name, "GIT_"):
		default:
			env = append(env, v)
		}
	}
	return append(env, extra...)
}
