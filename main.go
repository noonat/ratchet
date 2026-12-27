// Command ratchet drives plans: ordered lists of commit-sized steps that close
// only when their checks pass.
package main

import (
	"os"

	"github.com/noonat/ratchet/internal/cli"
)

func main() {
	// Dir is empty when the working directory cannot be read, such as after it
	// was removed. --version does not need it.
	dir, _ := os.Getwd()
	os.Exit(cli.Run(cli.Process{
		Args:   os.Args[1:],
		Stdout: os.Stdout,
		Stderr: os.Stderr,
		Dir:    dir,
		Env:    os.Environ(),
	}))
}
