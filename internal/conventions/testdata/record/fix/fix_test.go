package fix

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestRecord(t *testing.T) {
	t.Parallel()
	names, err := filepath.Glob("../.build/check.*")
	if err != nil {
		t.Fatal(err)
	}
	names = slices.DeleteFunc(names, func(n string) bool { return filepath.Base(n) == "check.json" })
	f, err := os.OpenFile("../names", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := fmt.Fprintln(f, names); err != nil {
		t.Fatal(err)
	}
}
