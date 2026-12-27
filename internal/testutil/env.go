package testutil

import (
	"os"
	"strings"
)

// MakeEnv returns the environment for a test that starts make, with the extra
// variables added. It drops what an outer make passes down: its flags, and the
// ONLY and LIVE of its command line, which it also exports as variables of the
// environment. Other variables of the command line are passed on.
func MakeEnv(extra ...string) []string {
	var env []string
	for _, v := range os.Environ() {
		switch name, _, _ := strings.Cut(v, "="); name {
		case "MAKEFLAGS", "MFLAGS", "MAKELEVEL", "ONLY", "LIVE":
		default:
			env = append(env, v)
		}
	}
	return append(env, extra...)
}
