package term_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/term"
)

// The command line's tests run a command at a pseudo-terminal.
func TestNeitherABufferNorAFileIsATerminal(t *testing.T) {
	t.Parallel()

	file, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	if term.IsTerminal(file) || term.IsTerminal(&strings.Builder{}) {
		t.Error("got a terminal")
	}
}
