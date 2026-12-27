//go:build live

package fix

import "os"

// Leave ignores an error, which only the linter reports.
func Leave() { os.Chdir(".") }
