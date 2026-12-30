package main

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"

	"github.com/noonat/ratchet/internal/errors"
)

func TestReport(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   []string
		want string
	}{
		{
			name: "a passing package prints its result line only",
			in: []string{
				`{"Action":"output","Package":"p","Test":"TestA","Output":"    a_test.go:1: a log line\n"}`,
				`{"Action":"pass","Package":"p","Test":"TestA","Elapsed":1}`,
				`{"Action":"output","Package":"p","Output":"PASS\n"}`,
				`{"Action":"output","Package":"p","Output":"ok  \tp\t1.0s\n"}`,
				`{"Action":"pass","Package":"p"}`,
			},
			want: "ok  \tp\t1.0s\n",
		},
		{
			name: "a subtest of a marked test is not listed",
			in: []string{
				`{"Action":"output","Package":"p","Test":"TestA","Output":"    a_test.go:1: testutil.Slow: marked slow\n"}`,
				`{"Action":"pass","Package":"p","Test":"TestA/b/c","Elapsed":3}`,
				`{"Action":"pass","Package":"p","Test":"TestA","Elapsed":3}`,
				`{"Action":"pass","Package":"p","Test":"TestB/c","Elapsed":1.5}`,
				`{"Action":"pass","Package":"p","Test":"TestB","Elapsed":0}`,
				`{"Action":"pass","Package":"p"}`,
			},
			want: "tests over 1s that did not call testutil.Slow:\n  p.TestB/c 1.50s\n",
		},
		{
			name: "a failed package prints the tests that did not pass",
			in: []string{
				`{"Action":"output","Package":"p","Test":"TestPass","Output":"passed\n"}`,
				`{"Action":"pass","Package":"p","Test":"TestPass"}`,
				`{"Action":"output","Package":"p","Test":"TestFail","Output":"failed\n"}`,
				`{"Action":"fail","Package":"p","Test":"TestFail"}`,
				`{"Action":"output","Package":"p","Test":"TestHung","Output":"was running\n"}`,
				`{"Action":"output","Package":"p","Output":"FAIL\tp\n"}`,
				`{"Action":"fail","Package":"p"}`,
			},
			want: "failed\nwas running\nFAIL\tp\n",
		},
		{
			name: "what follows a passed test's result is printed for a failed package",
			in: []string{
				`{"Action":"output","Package":"p","Test":"TestA","Output":"passed\n"}`,
				`{"Action":"pass","Package":"p","Test":"TestA"}`,
				`{"Action":"output","Package":"p","Test":"TestA","Output":"later\n"}`,
				`{"Action":"output","Package":"p","Test":"TestC/d","Output":"    --- SKIP: TestC/d (0.00s)\n"}`,
				`{"Action":"output","Package":"p","Test":"TestC/d","Output":"after the skip\n"}`,
				`{"Action":"skip","Package":"p","Test":"TestC/d"}`,
				`{"Action":"fail","Package":"p"}`,
			},
			want: "later\nafter the skip\n",
		},
		{
			name: "a panic is printed though its test passed, with all that follows it",
			in: []string{
				`{"Action":"output","Package":"p","Test":"TestA","Output":"before\n"}`,
				`{"Action":"output","Package":"p","Test":"TestA","Output":"panic: broken\n"}`,
				`{"Action":"pass","Package":"p","Test":"TestA"}`,
				`{"Action":"output","Package":"p","Test":"TestB","Output":"goroutine 1\n"}`,
				`{"Action":"pass","Package":"p","Test":"TestB"}`,
				`{"Action":"fail","Package":"p"}`,
			},
			want: "panic: broken\ngoroutine 1\n",
		},
		{
			name: "a fatal error is printed though its test passed",
			in: []string{
				`{"Action":"output","Package":"p","Test":"TestA","Output":"fatal error: all goroutines are asleep\n"}`,
				`{"Action":"pass","Package":"p","Test":"TestA"}`,
				`{"Action":"fail","Package":"p"}`,
			},
			want: "fatal error: all goroutines are asleep\n",
		},
		{
			name: "a passing package prints nothing that follows a result",
			in: []string{
				`{"Action":"pass","Package":"p","Test":"TestA"}`,
				`{"Action":"output","Package":"p","Test":"TestA","Output":"panic: recovered and printed\n"}`,
				`{"Action":"pass","Package":"p"}`,
			},
			want: "",
		},
		{
			name: "compiler errors and other lines pass through",
			in: []string{
				`{"Action":"build-output","ImportPath":"p","Output":"a.go:1: broken\n"}`,
				`not JSON`,
			},
			want: "a.go:1: broken\nnot JSON\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out strings.Builder
			if err := report(strings.NewReader(strings.Join(tt.in, "\n")+"\n"), &out); err != nil {
				t.Fatal(err)
			}
			if out.String() != tt.want {
				t.Errorf("report printed %q, want %q", out.String(), tt.want)
			}
		})
	}
}

// The samples are what go test -json wrote for packages that failed where the
// report had only the tests that passed to show for it, with the paths of the
// machine replaced.
func TestReportShowsWhatIsCreditedToAPassedTest(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"timeout", "goroutine-panic", "exit", "data-race"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			in, err := os.Open(filepath.Join("testdata", name+".json"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = in.Close() })
			want, err := os.ReadFile(filepath.Join("testdata", name+".txt"))
			if err != nil {
				t.Fatal(err)
			}
			var out strings.Builder
			if err := report(in, &out); err != nil {
				t.Fatal(err)
			}
			if out.String() != string(want) {
				t.Errorf("report printed %q, want %q", out.String(), want)
			}
		})
	}
}

// fullDisk fails every write, as /dev/full does.
type fullDisk struct{}

func (fullDisk) Write([]byte) (int, error) { return 0, syscall.ENOSPC }

func TestReportFailsWhenItCannotWrite(t *testing.T) {
	t.Parallel()

	err := report(strings.NewReader("not JSON\n"), fullDisk{})
	const want = "writing the results: no space left on device"
	if !errors.Is(err, syscall.ENOSPC) || err.Error() != want {
		t.Errorf("report returned %v, want %q", err, want)
	}
}

func TestReportFailsWhenItCannotRead(t *testing.T) {
	t.Parallel()

	err := report(iotest.ErrReader(syscall.EIO), io.Discard)
	const want = "reading the test results: input/output error"
	if !errors.Is(err, syscall.EIO) || err.Error() != want {
		t.Errorf("report returned %v, want %q", err, want)
	}
}

func TestRunFailsWhenTheResultsCannotBeOpened(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "missing")
	err := run(path, io.Discard)
	want := "opening the test results: open " + path + ": no such file or directory"
	if !errors.Is(err, fs.ErrNotExist) || err.Error() != want {
		t.Errorf("run returned %v, want %q", err, want)
	}
}
