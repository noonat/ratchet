package git

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// BenchmarkFingerprint times the first and the second fingerprint of a
// repository of 10,000 files. Run it with -benchtime=1x.
func BenchmarkFingerprint(b *testing.B) {
	const count = 10_000
	name := func(i int) string { return fmt.Sprintf("d%02d/f%05d", i%100, i) }
	content := strings.Repeat("a line of a source file, of an ordinary length\n", 100)
	r := emptyRepo(b)
	for i := range count {
		r.write(name(i), fmt.Sprintf("%d\n%s", i, content))
		if err := os.Chtimes(r.path(name(i)), old, old); err != nil {
			b.Fatal(err)
		}
	}
	r.run("add", "-A")
	r.run("commit", "-q", "-m", "first")

	twice := func(state string) {
		for _, run := range []string{"first", "second"} {
			start := time.Now()
			r.fingerprint(FingerprintOptions{})
			b.Logf("%s, %s run: %v", state, run, time.Since(start))
		}
	}
	twice("unchanged")
	// The index's entries are out of date, and it is never written here.
	for i := range count {
		if err := os.Chtimes(r.path(name(i)), old.Add(time.Hour), old.Add(time.Hour)); err != nil {
			b.Fatal(err)
		}
	}
	twice("every file's time changed")
	r.run("update-index", "--refresh", "-q")
	for i := range 1000 {
		r.write("new/"+name(i), fmt.Sprintf("%d\n%s", i, content))
	}
	twice("1000 untracked files")
	start := time.Now()
	r.run("--no-optional-locks", "status", "--porcelain")
	b.Logf("git status, for scale: %v", time.Since(start))
}
