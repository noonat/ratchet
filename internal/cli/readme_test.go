package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

func TestReadmeWorkflow(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	root := tree(t, nil)
	bin := filepath.Join(root, "ratchet")
	module, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	build := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", bin, ".")
	build.Dir, build.Env = module, os.Environ()
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building ratchet: %v\n%s", err, output)
	}
	readme := readFile(t, filepath.Join(module, "README.md"))
	fences := regexp.MustCompile("(?ms)^```sh\n(.*?)^```$").FindAllStringSubmatch(readme, -1)
	if len(fences) != 2 {
		t.Fatalf("README has %d workflow blocks", len(fences))
	}
	for _, fence := range fences {
		script := exec.CommandContext(t.Context(), "bash", "-eu", "-o", "pipefail", "-c", fence[1])
		script.Dir = root
		script.Env = append(os.Environ(), "PATH="+root+string(os.PathListSeparator)+os.Getenv("PATH"))
		if out, err := script.CombinedOutput(); err != nil {
			t.Fatalf("running README workflow: %v\n%s", err, out)
		}
	}
	if notes := readFile(t, root+"/project-notes.md"); notes != "The project uses Bash.\n" {
		t.Fatal(notes)
	}
	content := readFile(t, root+"/plans/example.md")
	if !strings.Contains(content, "- [x] Write down") || !strings.Contains(content, `"event":"close"`) {
		t.Fatal(content)
	}
}
