//go:build !linux

// Access lists are kept on Linux alone. docs/concurrency.md says what a write
// loses elsewhere.

package files

import "os"

func readAccessList(*os.File) ([]byte, error) { return nil, nil }

func keepAccessList(*os.File, []byte) error { return nil }
