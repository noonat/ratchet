package gate_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/gate"
	"github.com/noonat/ratchet/internal/proc"
	"github.com/noonat/ratchet/internal/testutil"
)

const (
	planID = "p-0123abcd"
	stepID = "s-4567ef"
)

func logTo(folder string) *gate.Log {
	return &gate.Log{
		Folder: folder, PlanID: planID, PlanPath: "/plans/p.md",
		StepID: stepID, StepTitle: "Step 1", By: "agent", PID: os.Getpid(),
	}
}

func logs(t *testing.T, folder string) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(folder, "gates", planID, "*.log"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func logFile(t *testing.T, folder string) string {
	t.Helper()
	found := logs(t, folder)
	if len(found) != 1 {
		t.Fatalf("logs %q", found)
	}
	return found[0]
}

// finished waits for the folder's one log to have its last line.
func finished(t *testing.T, folder string) {
	t.Helper()
	testutil.Wait(t, func() (string, bool) {
		if found := logs(t, folder); len(found) == 1 {
			state, _, err := gate.ReadLog(found[0])
			return string(state), err == nil && state == gate.LogStateFinished
		}
		return "no log", false
	})
}

// logged runs the commands with a log, and returns the results and the log's
// lines.
func logged(t *testing.T, log *gate.Log, starter gate.Starter, commands ...gate.Command) ([]gate.Result, []string) {
	t.Helper()
	for i := range commands {
		if commands[i].Timeout == 0 {
			commands[i].Timeout = time.Minute
		}
	}
	results := gate.Run(t.Context(), gate.Gate{Commands: commands, Starter: starter, Log: log})
	return results, strings.Split(strings.TrimSuffix(read(t, results[0].Log), "\n"), "\n")
}

var outputLine = regexp.MustCompile(`^[0-9]+\.[0-9]{3} ([0-9]+) (out|err|ratchet) (.*)$`)

// written returns "<command> <tag> <text>" for each line between the first and
// the last.
func between(t *testing.T, all []string) []string {
	t.Helper()
	var found []string
	for _, line := range all[1 : len(all)-1] {
		match := outputLine.FindStringSubmatch(line)
		if match == nil {
			t.Fatalf("a line %.80q", line)
		}
		found = append(found, strings.Join(match[1:], " "))
	}
	return found
}

func footer(t *testing.T, line string) []api.GateRun {
	t.Helper()
	var last struct {
		Gates []api.GateRun `json:"gates"`
	}
	if err := json.Unmarshal([]byte(line), &last); err != nil {
		t.Fatalf("the last line %q: %v", line, err)
	}
	return last.Gates
}

func TestAGateLog(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "GATE-16/1")

	// The logs folder is not there yet.
	folder := filepath.Join(t.TempDir(), "logs")
	log := logTo(folder)
	log.Via = "boss"
	a := folders(t, "a", "b")
	second := in(a[1], "echo two >&2; exit 3")
	second.Repo = "web"
	results, all := logged(t, log, host(), in(a[0], "echo one"), second)

	path := logFile(t, folder)
	name := regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-` + stepID + `-[0-9a-f]{4}\.log$`)
	if !name.MatchString(filepath.Base(path)) || filepath.Base(filepath.Dir(path)) != planID || results[0].Log != path || results[1].Log != path {
		t.Errorf("the log %s, results %+v", path, results)
	}
	var header map[string]any
	if err := json.Unmarshal([]byte(all[0]), &header); err != nil {
		t.Fatal(err)
	}
	started, err := time.Parse(time.RFC3339, header["started"].(string))
	if err != nil || time.Since(started) > time.Hour || started.UTC().Format("20060102T150405Z") != filepath.Base(path)[:16] {
		t.Errorf("started %v: %v", header["started"], err)
	}
	delete(header, "started")
	got, err := json.Marshal(header)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"by":"agent","commands":[{"command":"echo one","dir":"a","repo":"app"},` +
		`{"command":"echo two \u003e\u00262; exit 3","dir":"b","repo":"web"}],"path":"/plans/p.md",` +
		`"pid":` + strconv.Itoa(os.Getpid()) + `,"plan":"` + planID + `","step":"` + stepID + `","title":"Step 1","via":"boss"}`
	if string(got) != want {
		t.Errorf("the first line %s\nwant %s", got, want)
	}
	lines := between(t, all)
	slices.Sort(lines)
	if !slices.Equal(lines, []string{"1 out one", "2 err two"}) {
		t.Errorf("lines %q", lines)
	}
	runs := footer(t, all[len(all)-1])
	if len(runs) != 2 || runs[0].Outcome != api.OutcomePassed || runs[1].Outcome != api.OutcomeFailed ||
		*runs[1].Exit != 3 || runs[1].Command != second.Run || runs[1].Repo != "web" || runs[0].At == "" {
		t.Errorf("the last line %+v", runs)
	}
	// A log can hold secrets.
	for path, mode := range map[string]fs.FileMode{path: 0o600, filepath.Dir(path): 0o700, folder: 0o700} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != mode {
			t.Errorf("%s has mode %v, want %v: %v", path, info.Mode().Perm(), mode, err)
		}
	}
}

func TestALogCanBeFollowed(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "GATE-16/2")

	dir, folder := t.TempDir(), t.TempDir()
	c := in(dir, "echo one; while [ ! -e go ]; do sleep 0.01; done; echo two")
	c.Timeout = time.Minute
	done := start(t.Context(), gate.Gate{Commands: []gate.Command{c}, Starter: host(), Log: logTo(folder)})
	testutil.Wait(t, func() (string, bool) {
		found := logs(t, folder)
		if len(found) != 1 {
			return "no log", false
		}
		content := read(t, found[0])
		return content, strings.HasSuffix(content, " 1 out one\n")
	})
	if state, _, err := gate.ReadLog(logFile(t, folder)); err != nil || state != gate.LogStateRunning {
		t.Errorf("state %q: %v", state, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wantOutcomes(t, returns(t, done), gate.OutcomePassed)
}

func TestALogHoldsAllTheLinesOfAFailure(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "GATE-4/4")

	results, all := logged(
		t,
		logTo(t.TempDir()),
		host(),
		in(t.TempDir(), "i=0; while [ $i -lt 10000 ]; do echo line$i; i=$((i+1)); done; exit 1"),
	)
	wantOutcomes(t, results, gate.OutcomeFailed)
	var last strings.Builder
	last.WriteString("[9800 earlier lines cut]\n")
	for i := 9800; i < 10000; i++ {
		last.WriteString("line" + strconv.Itoa(i) + "\n")
	}
	if results[0].Tail != last.String() {
		t.Errorf("the tail %.200q", results[0].Tail)
	}
	lines := between(t, all)
	if len(lines) != 10000 || lines[0] != "1 out line0" || lines[9999] != "1 out line9999" {
		t.Errorf("%d lines", len(lines))
	}
}

func TestALogOfMuchOutputKeepsItsEnd(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "GATE-16/4")

	// Numbered lines of 1000 bytes, 20 MiB of them. The commands share a folder,
	// so the second runs after the first has passed its cap.
	dir := t.TempDir()
	results, all := logged(
		t,
		logTo(t.TempDir()),
		host(),
		in(dir, `awk 'BEGIN { for (i = 0; i < 20972; i++) printf "%0999d\n", i }'; echo the end`),
		in(dir, "echo another"),
	)
	wantOutcomes(t, results, gate.OutcomePassed, gate.OutcomePassed)
	info, err := os.Stat(results[0].Log)
	if err != nil || info.Size() >= 11*1024*1024 || info.Size() < 9*1024*1024 {
		t.Fatalf("the log has %d bytes: %v", info.Size(), err)
	}
	lines := between(t, all)
	var said, dropped, kept int
	for i, line := range lines {
		if n, ok := strings.CutSuffix(line, " lines of command 1 were dropped from this log"); ok {
			said, dropped = i, atoi(t, strings.TrimPrefix(n, "0 ratchet "))
		}
	}
	for _, line := range lines {
		if strings.HasPrefix(line, "1 out ") {
			kept++
		}
	}
	if said == 0 || kept+dropped != 20973 || lines[len(lines)-1] != "2 out another" || lines[len(lines)-2] != "1 out the end" {
		t.Fatalf("%d kept, %d dropped, the last %.40q", kept, dropped, lines[len(lines)-2:])
	}
	// What follows the gap is the end of the output, with nothing left out.
	rest := lines[said+1 : len(lines)-2]
	if len(rest) < 1900 {
		t.Fatalf("%d lines after the gap", len(rest))
	}
	for i, line := range rest {
		if want := fmt.Sprintf("1 out %0999d", 20972-len(rest)+i); line != want {
			t.Fatalf("line %d after the gap ends %q", i, line[len(line)-10:])
		}
	}
}

func atoi(t *testing.T, s string) int {
	t.Helper()
	n, err := strconv.Atoi(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCommandsSideBySideWriteUnderTheirOwnNumbers(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "GATE-16/5")

	a := folders(t, "a", "b")
	each := func(name, other string) string {
		return "echo " + name + "1; touch here; while [ ! -e ../" + other + "/here ]; do sleep 0.01; done; echo " + name + "2"
	}
	results, all := logged(t, logTo(t.TempDir()), host(), in(a[0], each("a", "b")), in(a[1], each("b", "a")))
	wantOutcomes(t, results, gate.OutcomePassed, gate.OutcomePassed)
	lines := between(t, all)
	slices.Sort(lines)
	if !slices.Equal(lines, []string{"1 out a1", "1 out a2", "2 out b1", "2 out b2"}) {
		t.Errorf("lines %q", lines)
	}
}

// runLogged runs one passing command with the log, and returns its result and what
// Ratchet said.
func runLogged(t *testing.T, log *gate.Log) (gate.Result, []string) {
	t.Helper()
	var said []string
	results := gate.Run(t.Context(), gate.Gate{
		Commands: []gate.Command{in(t.TempDir(), "echo one; echo two")},
		Starter:  host(),
		Log:      log,
		Output: func(l gate.Line) {
			if l.Stream == gate.StreamRatchet {
				said = append(said, l.Text)
			}
		},
	})
	wantOutcomes(t, results, gate.OutcomePassed)
	return results[0], said
}

func TestAGatePassesThoughItsLogCannotBeWritten(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "GATE-16/6")

	if os.Getuid() == 0 {
		t.Skip("root can write to a folder that is read-only")
	}
	folder := t.TempDir()
	if err := os.Chmod(folder, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(folder, 0o700) })
	r, said := runLogged(t, logTo(folder))
	if r.Log != "" || !strings.Contains(r.LogError, "permission denied") {
		t.Errorf("result %+v", r)
	}
	if len(said) != 1 || !strings.HasPrefix(said[0], "the gate log is incomplete: ") || !strings.Contains(said[0], "permission denied") {
		t.Errorf("said %q", said)
	}
}

func TestOtherLogsThatCannotBeWritten(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wrongPlan, wrongStep := logTo(t.TempDir()), logTo(t.TempDir())
	wrongPlan.PlanID = "../p"
	wrongStep.StepID = "s-/../x"
	// The first line is written, and the next write fails.
	full := logTo(t.TempDir())
	gate.FailLogWrites(full, 1)
	// Every line is written, and the last one is not.
	atTheEnd := logTo(t.TempDir())
	gate.FailLogWrites(atTheEnd, 3)
	for name, tt := range map[string]struct {
		log  *gate.Log
		want string
		file bool
	}{
		"the logs folder is a file": {
			log:  logTo(file),
			want: "not a directory",
			file: false,
		},
		"the logs folder is not set": {
			log:  logTo("logs"),
			want: "not an absolute path",
			file: false,
		},
		"a plan ID that is none": {
			log:  wrongPlan,
			want: "cannot be named",
			file: false,
		},
		"a step ID that is none": {
			log:  wrongStep,
			want: "cannot be named",
			file: false,
		},
		"a full disk": {
			log:  full,
			want: "no space left",
			file: true,
		},
		"a full disk at the end": {
			log:  atTheEnd,
			want: "no space left",
			file: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Slow(t)
			t.Parallel()
			r, said := runLogged(t, tt.log)
			if (r.Log != "") != tt.file || !strings.Contains(r.LogError, tt.want) || len(said) != 1 || !strings.Contains(said[0], tt.want) {
				t.Errorf("result %+v, said %q", r, said)
			}
			// Nothing follows the write that failed, so a log has no gap.
			if tt.log == full {
				if content := read(t, r.Log); strings.Count(content, "\n") != 1 {
					t.Errorf("the log %q", content)
				}
			}
		})
	}
}

func TestALogsFolderThatIsALinkIsFollowed(t *testing.T) {
	t.Parallel()

	folder := t.TempDir()
	link := filepath.Join(t.TempDir(), "logs")
	if err := os.Symlink(folder, link); err != nil {
		t.Fatal(err)
	}
	if r, _ := runLogged(t, logTo(link)); r.LogError != "" || len(logs(t, folder)) != 1 {
		t.Errorf("result %+v", r)
	}
}

func TestTwoLogsOfOneSecondDoNotShareAName(t *testing.T) {
	t.Parallel()

	// The name that the gate draws first is taken, whichever second it starts
	// in.
	folder := t.TempDir()
	plans := filepath.Join(folder, "gates", planID)
	if err := os.MkdirAll(plans, 0o700); err != nil {
		t.Fatal(err)
	}
	for second := range 600 {
		at := time.Now().Add(time.Duration(second-1) * time.Second).UTC().Format("20060102T150405Z")
		if err := os.WriteFile(filepath.Join(plans, at+"-"+stepID+"-aaaa.log"), []byte("another gate's"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	log := logTo(folder)
	gate.NameLogs(log, "aaaa", "bbbb")
	r, _ := runLogged(t, log)
	if r.LogError != "" || !strings.HasSuffix(r.Log, "-bbbb.log") {
		t.Errorf("result %+v", r)
	}
	for _, path := range logs(t, folder) {
		if path != r.Log && read(t, path) != "another gate's" {
			t.Errorf("%s was written over", path)
		}
	}
}

// What a command or a plan holds cannot control a terminal that follows the log.
func TestALogCannotControlATerminal(t *testing.T) {
	t.Parallel()

	log := logTo(t.TempDir())
	log.StepTitle = "a\x7f\u009b\u202eb"
	results, _ := logged(t, log, writes(exitedZero, "\x1b[2J\n"), in(t.TempDir(), "echo \x7f\u009b"))
	content := read(t, results[0].Log)
	for _, r := range content {
		if r != '\n' && (r < ' ' || r == 0x7f || r == 0x9b || r == 0x202e) {
			t.Errorf("the log holds %U: %q", r, content)
		}
	}
}

func running(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	// One that has been killed can stay a zombie until it is waited for.
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	return err != nil || !strings.Contains(string(stat), ") Z ")
}

// The lock is what tells a gate that was killed from one that runs, so no
// command that outlives the gate may hold it.
func TestTheLogOfAKilledGateIsInterrupted(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	binary, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	dir, folder := t.TempDir(), t.TempDir()
	child := exec.CommandContext(context.WithoutCancel(t.Context()), binary, gateToKill, folder, dir)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = child.Process.Kill()
		_, _ = child.Process.Wait()
		content, _ := os.ReadFile(filepath.Join(dir, "group"))
		if group, err := strconv.Atoi(strings.TrimSpace(string(content))); err == nil && group > 1 {
			_ = syscall.Kill(-group, syscall.SIGKILL)
		}
	})
	testutil.Wait(t, func() (string, bool) {
		return "the command has not started", exists(filepath.Join(dir, "up"))
	})
	testutil.Wait(t, func() (string, bool) {
		found := logs(t, folder)
		if len(found) != 1 {
			return "no log", false
		}
		content := read(t, found[0])
		return content, strings.HasSuffix(content, " 1 out one\n")
	})
	state, _, err := gate.ReadLog(logFile(t, folder))
	if err != nil || state != gate.LogStateRunning {
		t.Errorf("state %q: %v", state, err)
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_, _ = child.Process.Wait()
	state, started, err := gate.ReadLog(logFile(t, folder))
	if err != nil || state != gate.LogStateInterrupted || time.Since(started) > time.Hour {
		t.Errorf("state %q, started %v: %v", state, started, err)
	}
}

func TestTheStateOfALog(t *testing.T) {
	t.Parallel()

	const first = `{"plan":"p","started":"2026-03-01T10:00:00Z"}` + "\n"
	for name, tt := range map[string]struct {
		content string
		want    gate.LogState
	}{
		"empty": {
			content: "",
			want:    gate.LogStateUnstarted,
		},
		"a first line in part": {
			content: `{"plan":"p"`,
			want:    gate.LogStateUnstarted,
		},
		"not a log": {
			content: "notes\n",
			want:    gate.LogStateUnstarted,
		},
		"no time": {
			content: "{}\n",
			want:    gate.LogStateUnstarted,
		},
		"a first line alone": {
			content: first,
			want:    gate.LogStateInterrupted,
		},
		"a line of output": {
			content: first + `0.001 1 out {"gates":[]}` + "\n",
			want:    gate.LogStateInterrupted,
		},
		"a last line in part": {
			content: first + `{"gates":[]}`,
			want:    gate.LogStateInterrupted,
		},
		"a last line cut": {
			content: first + `{"gates":[` + "\n",
			want:    gate.LogStateInterrupted,
		},
		"a last line": {
			content: first + `{"gates":[]}` + "\n",
			want:    gate.LogStateFinished,
		},
		"output and a last line": {
			content: first + "0.001 1 out a\n" + `{"gates":[]}` + "\n",
			want:    gate.LogStateFinished,
		},
	} {
		path := filepath.Join(t.TempDir(), "a.log")
		if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
			t.Fatal(err)
		}
		state, _, err := gate.ReadLog(path)
		if err != nil || state != tt.want {
			t.Errorf("%s: %q, want %q: %v", name, state, tt.want, err)
		}
	}
	if _, _, err := gate.ReadLog(filepath.Join(t.TempDir(), "none")); err == nil {
		t.Error("no error for a log that is not there")
	}
}

// aged returns the name of a gate log of that many days ago.
func aged(days int, suffix string) string {
	return time.Now().Add(-time.Duration(days)*24*time.Hour).UTC().Format("20060102T150405Z") + "-" + stepID + "-" + suffix + ".log"
}

// prunable makes a logs folder with files that are old, and ones that only look
// it.
func prunable(t *testing.T) (folder string, old, kept []string) {
	t.Helper()
	folder, elsewhere := t.TempDir(), t.TempDir()
	write := func(path string) string {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	gates := filepath.Join(folder, "gates")
	old = []string{
		write(filepath.Join(gates, planID, aged(31, "0000"))),
		write(filepath.Join(gates, "p-ffffffff", aged(400, "0000"))),
	}
	kept = []string{
		write(filepath.Join(gates, planID, aged(29, "0000"))),
		write(filepath.Join(gates, planID, "notes.txt")),
		write(filepath.Join(gates, planID, aged(31, "0000")+".bak")),
		write(filepath.Join(gates, planID, "copy of "+aged(31, "0000"))),
		write(filepath.Join(gates, planID, "99999999T999999Z-"+stepID+"-0000.log")),
		write(filepath.Join(gates, "mine", aged(31, "0000"))),
		write(filepath.Join(gates, aged(31, "0001"))),
		write(filepath.Join(folder, aged(31, "0002"))),
		write(filepath.Join(folder, "runs", planID, "20000101T000000Z-0000.jsonl")),
		// Links are not followed, and a link is no log of Ratchet's.
		write(filepath.Join(elsewhere, aged(31, "0003"))),
		write(filepath.Join(elsewhere, "p-eeeeeeee", aged(31, "0004"))),
	}
	link := filepath.Join(gates, planID, aged(31, "0005"))
	if err := os.Symlink(kept[0], link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(elsewhere, "p-eeeeeeee"), filepath.Join(gates, "p-eeeeeeee")); err != nil {
		t.Fatal(err)
	}
	return folder, old, append(kept, link)
}

func TestOldLogsAreRemoved(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	days := func(n int) *int { return &n }
	for name, tt := range map[string]struct {
		days *int
		old  bool
		new  bool
	}{
		"30 days unless set": {
			days: nil,
			old:  false,
			new:  true,
		},
		"0 keeps all": {
			days: days(0),
			old:  true,
			new:  true,
		},
		"1 day": {
			days: days(1),
			old:  false,
			new:  false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Slow(t)
			t.Parallel()
			folder, old, kept := prunable(t)
			log := logTo(folder)
			log.Days = tt.days
			if _, said := runLogged(t, log); said != nil {
				t.Errorf("said %q", said)
			}
			for _, path := range old {
				if exists(path) != tt.old {
					t.Errorf("%s: there %v", path, !tt.old)
				}
			}
			// The first is the one of 29 days.
			for i, path := range kept {
				if _, err := os.Lstat(path); (err == nil) != (i > 0 || tt.new) {
					t.Errorf("%s: %v", path, err)
				}
			}
		})
	}
}

func TestTheLogOfARunningGateIsKept(t *testing.T) {
	t.Parallel()

	folder := t.TempDir()
	path := filepath.Join(folder, "gates", planID, aged(31, "0000"))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	runLogged(t, logTo(folder))
	if !exists(path) {
		t.Error("the log was removed")
	}
}

func TestALogThatCannotBeRemovedIsSaid(t *testing.T) {
	t.Parallel()

	if os.Getuid() == 0 {
		t.Skip("root can remove from a folder that is read-only")
	}
	folder := t.TempDir()
	stuck := filepath.Join(folder, "gates", "p-ffffffff")
	if err := os.MkdirAll(stuck, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stuck, aged(31, "0000")), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(stuck, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(stuck, 0o700) })
	r, said := runLogged(t, logTo(folder))
	if r.LogError != "" || len(said) != 1 || !strings.HasPrefix(said[0], "an old log was not removed: ") {
		t.Errorf("result %+v, said %q", r, said)
	}
}

func TestResultsAsGateRuns(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 3, 1, 11, 0, 0, 0, time.FixedZone("", 3600))
	command := gate.Command{Run: "make", Repo: "app", Dir: "."}
	tried := func(r gate.Result) gate.Result {
		r.Command, r.Started, r.Finished = command, at, at.Add(1500*time.Millisecond)
		return r
	}
	runs := gate.Runs([]gate.Result{
		tried(gate.Result{Outcome: gate.OutcomePassed, End: proc.EndExited, Log: "/l", LogError: "full"}),
		tried(gate.Result{Outcome: gate.OutcomeFailed, End: proc.EndSignaled, Signal: syscall.SIGKILL}),
		tried(gate.Result{Outcome: gate.OutcomeFailed, End: proc.EndSignaled, Signal: 64}),
		tried(gate.Result{Outcome: gate.OutcomeTimedOut, End: proc.EndTimedOut}),
		tried(gate.Result{Outcome: gate.OutcomeFailed, Err: os.ErrPermission}),
		{
			Command: command,
			Outcome: gate.OutcomeNotRun,
		},
	})
	got, err := json.Marshal(runs)
	if err != nil {
		t.Fatal(err)
	}
	run := func(outcome, rest string) string {
		return `{"command":"make","repo":"app","dir":".","outcome":"` + outcome + `",` + rest + `}`
	}
	const tail = `"seconds":1.5,"at":"2026-03-01T10:00:00Z"`
	want := "[" + strings.Join([]string{
		run("passed", `"exit":0,`+tail+`,"log":"/l","log_error":"full"`),
		run("failed", `"signal":"SIGKILL",`+tail),
		run("failed", `"signal":"signal 64",`+tail),
		run("timed-out", tail),
		run("failed", `"error":"permission denied",`+tail),
		run("not-run", `"seconds":0`),
	}, ",") + "]"
	if string(got) != want {
		t.Errorf("%s\nwant %s", got, want)
	}
}

// A caller that reports a failure as the command ends names the log (GATE-4).
func TestAResultNamesTheLogWhenItIsReported(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	var reported []string
	dir := t.TempDir()
	results := gate.Run(t.Context(), gate.Gate{
		Commands: []gate.Command{in(dir, "exit 1"), in(dir, "true")}, Starter: host(), Log: logTo(t.TempDir()),
		Done: func(_ int, r gate.Result) { reported = append(reported, r.Log) },
	})
	wantOutcomes(t, results, gate.OutcomeFailed, gate.OutcomeNotRun)
	if path := results[0].Log; path == "" || !slices.Equal(reported, []string{path, path}) {
		t.Errorf("reported %q, the log %q", reported, path)
	}
}

// linked makes a logs folder in which the folder at name is a link to one
// elsewhere, and returns both.
func linked(t *testing.T, name string) (folder, target string) {
	t.Helper()
	folder, target = t.TempDir(), t.TempDir()
	link := filepath.Join(folder, name)
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	return folder, target
}

// relink makes the link at name lead to another folder of the logs folder, and
// returns that folder.
func relink(t *testing.T, folder, name string) string {
	t.Helper()
	target, link := filepath.Join(folder, "other"), filepath.Join(folder, name)
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(filepath.Dir(link), target)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(relative, link); err != nil {
		t.Fatal(err)
	}
	return target
}

// files returns every regular file below the folder.
func files(t *testing.T, folder string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(folder, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			found = append(found, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestALinkInTheLogsFolderIsNotWrittenThrough(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	for _, name := range []string{"gates", filepath.Join("gates", planID)} {
		// The link leads elsewhere, or to another folder of the logs folder.
		for _, inside := range []bool{false, true} {
			folder, target := linked(t, name)
			if inside {
				target = relink(t, folder, name)
			}
			r, _ := runLogged(t, logTo(folder))
			if r.Log != "" || !strings.Contains(r.LogError, "is a link") || len(files(t, target)) != 0 {
				t.Errorf("%s, inside %v: %+v, written %q", name, inside, r, files(t, target))
			}
		}
	}
}

func TestPruningDoesNotGoThroughALink(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	for name, below := range map[string]string{"gates": planID, filepath.Join("gates", planID): "."} {
		// The link leads elsewhere, or to another folder of the logs folder.
		for _, inside := range []bool{false, true} {
			folder, target := linked(t, name)
			if inside {
				target = relink(t, folder, name)
			}
			old := filepath.Join(target, below, aged(31, "0000"))
			if err := os.MkdirAll(filepath.Dir(old), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(old, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			_, said := runLogged(t, logTo(folder))
			if !exists(old) {
				t.Errorf("%s is a link, and %s behind it was removed", name, old)
			}
			// The link is reported once, by the log that cannot be written.
			if len(said) != 1 || !strings.Contains(said[0], "is a link") {
				t.Errorf("%s, inside %v: said %q", name, inside, said)
			}
		}
	}
}

// behind runs a command whose lines are partly left out, and returns what
// Ratchet said.
func behind(t *testing.T, log *gate.Log, output string) []string {
	t.Helper()
	release := make(chan struct{})
	starter := starterFunc(func(_ context.Context, p gate.Process) (proc.Result, error) {
		_, err := p.Stdout.Write([]byte(output))
		close(release)
		return exitedZero, err
	})
	var said []string
	results := gate.Run(t.Context(), gate.Gate{
		Commands:     []gate.Command{in(t.TempDir(), "true")},
		Starter:      starter,
		Log:          log,
		BacklogBytes: 1,
		Output: func(l gate.Line) {
			<-release
			if l.Stream == gate.StreamRatchet {
				said = append(said, l.Text)
			}
		},
	})
	if results[0].Undelivered == 0 {
		t.Fatal("no line was left out")
	}
	return said
}

func TestTheLogIsSaidToHaveTheLinesOnlyWhenItDoes(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	const has = "the log has the lines that were not delivered"
	short := strings.Repeat("a\n", 10)
	long := strings.Repeat(strings.Repeat("a", 1000)+"\n", 12_000)
	full, never := logTo(t.TempDir()), logTo("")
	gate.FailLogWrites(full, 3)
	for name, tt := range map[string]struct {
		log    *gate.Log
		output string
		want   bool
	}{
		"a whole log": {
			log:    logTo(t.TempDir()),
			output: short,
			want:   true,
		},
		"a log that failed": {
			log:    full,
			output: short,
			want:   false,
		},
		"a log that never opened": {
			log:    never,
			output: short,
			want:   false,
		},
		"a log that cut lines": {
			log:    logTo(t.TempDir()),
			output: long,
			want:   false,
		},
	} {
		said := behind(t, tt.log, tt.output)
		claims := 0
		for _, line := range said {
			if strings.Contains(line, "log has") {
				claims++
				if line != has {
					t.Errorf("%s: said %q", name, line)
				}
			}
		}
		if want := map[bool]int{true: 1}[tt.want]; claims != want {
			t.Errorf("%s: said %q", name, said)
		}
	}
}

// A log that a panic cut short says nothing of how its gate ended.
func TestAPanicInAReaderLeavesTheLogWithoutALastLine(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	folder := t.TempDir()
	func() {
		defer func() {
			if recover() == nil {
				t.Error("Run did not panic")
			}
		}()
		gate.Run(t.Context(), gate.Gate{
			Commands: []gate.Command{in(t.TempDir(), "echo one; exec sleep 100")}, Starter: host(), Log: logTo(folder),
			Output: func(gate.Line) { panic("the reader broke") },
		})
	}()
	state, _, err := gate.ReadLog(logFile(t, folder))
	if err != nil || state != gate.LogStateInterrupted {
		t.Errorf("state %q: %v", state, err)
	}
}

func TestALogThatIsRemovedWhileItsGateRunsIsReported(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	for name, change := range map[string]string{
		"removed":  "rm -rf \"$1\"/gates",
		"replaced": "f=$(echo \"$1\"/gates/*/*.log); rm \"$f\"; touch \"$f\"",
	} {
		folder := t.TempDir()
		command := "set -- " + folder + "; " + change
		var said []string
		results := gate.Run(t.Context(), gate.Gate{
			Commands: []gate.Command{in(t.TempDir(), command)}, Starter: host(), Log: logTo(folder),
			Output: func(l gate.Line) { said = append(said, l.Text) },
		})
		wantOutcomes(t, results, gate.OutcomePassed)
		if r := results[0]; r.Log != "" || !strings.Contains(r.LogError, "removed or replaced") {
			t.Errorf("%s: %+v", name, r)
		}
		if len(said) != 1 || !strings.Contains(said[0], "removed or replaced") {
			t.Errorf("%s: said %q", name, said)
		}
	}
}

// A command that another goroutine is starting holds a copy of the log's
// descriptor for a moment, and the lock with it.
func TestAClosedLogIsNotLockedThoughItsDescriptorIsStillOpen(t *testing.T) {
	t.Parallel()

	folder := t.TempDir()
	log := logTo(folder)
	release := gate.HoldLog(log)
	defer release()
	func() {
		defer func() { _ = recover() }()
		starter := starterFunc(func(context.Context, gate.Process) (proc.Result, error) { panic("the starter broke") })
		gate.Run(t.Context(), gate.Gate{Commands: []gate.Command{in(t.TempDir(), "true")}, Starter: starter, Log: log})
	}()
	state, _, err := gate.ReadLog(logFile(t, folder))
	if err != nil || state != gate.LogStateInterrupted {
		t.Errorf("state %q: %v", state, err)
	}
}
