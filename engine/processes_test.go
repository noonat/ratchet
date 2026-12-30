package engine_test

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

// writers is how many processes write one plan at once (CON-1).
const writers = 40

// readers is how many goroutines parse the plan while they do.
const readers = 4

// wrapped returns a plan with a todo for each writer. Its fenced block makes it
// some tens of kilobytes, so that a write in place would be seen half done, and
// is one block to parse where paragraphs would be hundreds. Every writer parses
// under the lock.
func wrapped() string {
	var body strings.Builder
	body.WriteString("# Many writers\n\n## Step\n\n```\n")
	body.WriteString(strings.Repeat("Some text about the step, which every write has to keep.\n\n", 500))
	body.WriteString("```\n\n")
	for i := range writers {
		fmt.Fprintf(&body, "- [ ] Todo %d\n", i)
	}
	return text("9", "", body.String())
}

// inProgress returns how many todos of the content are, and an error when it is
// not a whole plan of all the todos.
func inProgress(content []byte) (int, error) {
	p := plan.Parse(content)
	if len(p.Errors) > 0 || len(p.Steps()) != 1 || len(p.Steps()[0].Todos) != writers {
		return 0, fmt.Errorf("%d bytes that are not the whole plan: %v", len(content), p.Errors)
	}
	marked := 0
	for _, todo := range p.Steps()[0].Todos {
		if todo.State == plan.StateInProgress {
			marked++
		}
	}
	return marked, nil
}

func TestManyProcessesEachMarkTheirTodo(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "CON-1/1")
	testutil.Covers(t, "CON-1/2")
	testutil.Covers(t, "ENG-14/4")
	q := folder(t, map[string]string{"a.md": wrapped()})
	path := q.Dir + "/a.md"

	var helpers []*exec.Cmd
	var inputs []io.Closer
	var outputs []*bufio.Reader
	for _, todo := range plan.Parse([]byte(wrapped())).Steps()[0].Todos {
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), helperPathVariable+"="+path, helperTodoVariable+"="+todo.ID)
		cmd.Stderr = os.Stderr
		input, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		output, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		})
		helpers, inputs = append(helpers, cmd), append(inputs, input)
		outputs = append(outputs, bufio.NewReader(output))
	}
	for _, output := range outputs {
		if line, err := output.ReadString('\n'); err != nil || line != ready+"\n" {
			t.Fatalf("a helper printed %q: %v", line, err)
		}
	}

	// Several readers, because one spends most of its time parsing.
	stop, read := make(chan struct{}), make(chan int)
	for range readers {
		go func() {
			reads := 0
			// Bytes that equal the last ones have been parsed, which leaves the
			// loop free to read more often.
			var parsed []byte
			for {
				content, err := os.ReadFile(path)
				if err == nil && !bytes.Equal(content, parsed) {
					_, err = inProgress(content)
					parsed = content
				}
				if err != nil {
					t.Error("a reader:", err)
					read <- reads
					return
				}
				reads++
				select {
				case <-stop:
					read <- reads
					return
				default:
				}
			}
		}()
	}
	for _, input := range inputs {
		if err := input.Close(); err != nil {
			t.Fatal(err)
		}
	}

	var longest time.Duration
	failed := 0
	for i, cmd := range helpers {
		took, err := outputs[i].ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if d, err := time.ParseDuration(strings.TrimSpace(took)); err == nil {
			longest = max(longest, d)
		}
		if err := cmd.Wait(); err != nil {
			failed++
		}
	}
	close(stop)
	reads := 0
	for range readers {
		reads += <-read
	}

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	marked, err := inProgress(content)
	if err != nil || marked != writers || failed > 0 {
		t.Errorf("%d of %d processes failed, and %d marks are in the file: %v", failed, writers, marked, err)
	}
	t.Logf("the file was read %d times, and the longest write took %v", reads, longest)
}
