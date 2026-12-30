package gate

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/plan"
)

const (
	// logCommandCapBytes is how many bytes of one command's lines the log takes as
	// they come, and logCommandKeptBytes how many of the last ones are added when the
	// command ends (GATE-16).
	logCommandCapBytes  = 8 * 1024 * 1024
	logCommandKeptBytes = 2 * 1024 * 1024
	// defaultLogDays is how long a log is kept when "log_days" says nothing.
	defaultLogDays = 30
	// logTimeFormat is the time in a log's name, in UTC.
	logTimeFormat = "20060102T150405Z"
	// gateLogsFolder is the folder of gate logs below the logs folder.
	gateLogsFolder = "gates"
	// A gate's process holds its log's lock for its whole life. A reader holds
	// one for as long as it takes to try, so a writer tries again.
	lockTries    = 100
	lockInterval = 10 * time.Millisecond
)

var (
	// gateLogName matches the names that Ratchet gives gate logs. Pruning
	// removes no other file.
	gateLogName = regexp.MustCompile(`^([0-9]{8}T[0-9]{6}Z)-s-[0-9a-f]{6}-[0-9a-f]{4}\.log$`)
	stepID      = regexp.MustCompile(`^s-[0-9a-f]{6}$`)
)

// Log says where a gate's log goes, and what its first line holds (GATE-16).
type Log struct {
	// Folder is the absolute path of the workspace's logs folder.
	Folder string
	// Days is "log_days" of the workspace, and nil when it gives none. Zero
	// keeps every log.
	Days *int
	// PlanID identifies the plan whose gate is running.
	PlanID string
	// PlanPath is the path to that plan.
	PlanPath string
	// StepID identifies the step whose gate is running.
	StepID string
	// StepTitle is the title of that step.
	StepTitle string
	// By is the role that ran the gate (STA-3).
	By string
	// Via is the name of the tool that ran the gate, when provided.
	Via string
	// PID is the process that runs the gate.
	PID int

	// wrap and suffix are replaced by tests, for a write that fails and for
	// two names that would collide.
	wrap   func(io.Writer) io.Writer
	suffix func() string
}

// logHeader is the first line of a gate log.
type logHeader struct {
	Plan     string       `json:"plan"`
	Path     string       `json:"path"`
	Step     string       `json:"step"`
	Title    string       `json:"title"`
	Commands []logCommand `json:"commands"`
	By       string       `json:"by"`
	Via      string       `json:"via,omitempty"`
	PID      int          `json:"pid"`
	Started  string       `json:"started"`
}

type logCommand struct {
	Command string `json:"command"`
	Repo    string `json:"repo"`
	Dir     string `json:"dir"`
}

// logFooter is the last line of a gate log that was not interrupted.
type logFooter struct {
	Gates []api.GateRun `json:"gates"`
}

// logWriter writes one gate log. Its first failure ends the writing and changes
// nothing else.
type logWriter struct {
	mu       sync.Mutex
	file     *os.File
	to       io.Writer
	path     string
	started  time.Time
	err      error
	commands []logged
	// cut is set once lines of a command have been left out of the log.
	cut bool
}

// logged is what the log holds of one command.
type logged struct {
	written int
	// over is set when the command passed the cap. kept then holds its last
	// lines, and dropped counts those before them.
	over     bool
	kept     []string
	keptSize int
	dropped  int
}

// openLog creates the log, locks it and writes its first line. It returns a
// writer also when that fails, which holds the error.
func openLog(l Log, commands []Command, started time.Time) *logWriter {
	w := &logWriter{started: started, commands: make([]logged, len(commands))}
	w.err = w.open(l, commands)
	return w
}

func (w *logWriter) open(l Log, commands []Command) error {
	switch {
	case !filepath.IsAbs(l.Folder):
		return errors.New("the logs folder is not an absolute path: " + l.Folder)
	case !plan.IsID(l.PlanID) || !stepID.MatchString(l.StepID):
		return errors.New(fmt.Sprintf("a log cannot be named for the plan %q and the step %q", l.PlanID, l.StepID))
	}
	// A log holds what a command printed, secrets included, so only the user
	// can read it. The logs folder can be a link, which the user made. Below
	// it, a link could take the log outside the folder.
	if err := os.MkdirAll(l.Folder, 0o700); err != nil {
		return errors.Wrap(err, "making the logs folder")
	}
	root, err := os.OpenRoot(l.Folder)
	if err != nil {
		return errors.Wrap(err, "opening the logs folder")
	}
	defer func() { _ = root.Close() }()
	gates, err := makeFolder(root, gateLogsFolder)
	if err != nil {
		return err
	}
	defer func() { _ = gates.Close() }()
	folder, err := makeFolder(gates, l.PlanID)
	if err != nil {
		return err
	}
	defer func() { _ = folder.Close() }()
	suffix := l.suffix
	if suffix == nil {
		suffix = randomSuffix
	}
	for range 16 {
		name := fmt.Sprintf("%s-%s-%s.log", w.started.UTC().Format(logTimeFormat), l.StepID, suffix())
		w.file, err = folder.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			w.path = filepath.Join(l.Folder, gateLogsFolder, l.PlanID, name)
		}
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	if err != nil {
		return errors.Wrap(err, "creating the gate log")
	}
	if err := lock(w.file); err != nil {
		return err
	}
	w.to = w.file
	if l.wrap != nil {
		w.to = l.wrap(w.file)
	}
	header := logHeader{
		Plan: l.PlanID, Path: l.PlanPath, Step: l.StepID, Title: l.StepTitle,
		By: l.By, Via: l.Via, PID: l.PID, Started: stamp(w.started),
	}
	for _, c := range commands {
		header.Commands = append(header.Commands, logCommand{Command: c.Run, Repo: c.Repo, Dir: c.Dir})
	}
	return w.writeJSON(header)
}

// randomSuffix tells apart the logs of two gates that start in one second.
func randomSuffix() string {
	// Read fails only when the system has no random source, and then it panics.
	b := make([]byte, 2)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func lock(file *os.File) error {
	var err error
	for range lockTries {
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			break
		}
		time.Sleep(lockInterval)
	}
	return errors.Wrap(err, "locking the gate log")
}

// writeJSON writes a value as one line. A terminal can follow the log, so what
// the encoder leaves raw and could control one is escaped.
func (w *logWriter) writeJSON(v any) error {
	encoded, err := json.Marshal(v)
	if err != nil {
		return errors.Wrap(err, "encoding a line of the gate log")
	}
	var b strings.Builder
	for _, r := range string(encoded) {
		if unsafeRune(r) {
			fmt.Fprintf(&b, `\u%04x`, r)
			continue
		}
		b.WriteRune(r)
	}
	b.WriteString("\n")
	_, err = io.WriteString(w.to, b.String())
	return errors.Wrap(err, "writing the gate log")
}

// write writes one line, unless an earlier write failed. The caller holds the
// lock.
func (w *logWriter) write(line string) {
	if w.err != nil {
		return
	}
	// The line goes to the file in one call, so that a follower gets it whole
	// and at once.
	_, err := io.WriteString(w.to, line)
	w.err = errors.Wrap(err, "writing the gate log")
}

func (w *logWriter) format(command int, stream Stream, text string) string {
	return fmt.Sprintf("%.3f %d %s %s\n", time.Since(w.started).Seconds(), command, stream, text)
}

// line writes a line, or keeps it for the end when its command is past the cap.
func (w *logWriter) line(l Line) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err != nil {
		return
	}
	text := w.format(l.Command, l.Stream, l.Text)
	if l.Command == 0 {
		w.write(text)
		return
	}
	c := &w.commands[l.Command-1]
	if !c.over && c.written+len(text) <= logCommandCapBytes {
		c.written += len(text)
		w.write(text)
		return
	}
	c.over = true
	c.kept = append(c.kept, text)
	c.keptSize += len(text)
	for c.keptSize > logCommandKeptBytes && len(c.kept) > 1 {
		c.keptSize -= len(c.kept[0])
		c.kept = shift(c.kept)
		c.dropped++
	}
}

// end writes what was kept of a command that has ended.
func (w *logWriter) end(command int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	c := &w.commands[command-1]
	if c.dropped > 0 {
		w.cut = true
		w.write(w.format(0, StreamRatchet, fmt.Sprintf("%d lines of command %d were dropped from this log", c.dropped, command)))
	}
	for _, line := range c.kept {
		w.write(line)
	}
	c.kept, c.keptSize, c.dropped = nil, 0, 0
}

// failure returns why the log is incomplete, or nil.
func (w *logWriter) failure() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}

// close writes the last line, when there is one to write, and gives up the lock.
func (w *logWriter) close(footer *logFooter) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return
	}
	if footer != nil && w.err == nil {
		w.err = w.writeJSON(footer)
	}
	// What was written to a file that was removed cannot be read, so its path
	// is not given. This is looked at while the file is open, because its inode
	// can be given to another once it is closed.
	if w.path != "" && !leadsTo(w.path, w.file) {
		w.path = ""
		if w.err == nil {
			w.err = errors.New("the gate log was removed or replaced while the gate ran")
		}
	}
	// Closing releases the lock only once every descriptor of the file is
	// closed, and a process that another goroutine is starting holds them all
	// until its exec. Without this, a reader could find the gate still running.
	_ = syscall.Flock(int(w.file.Fd()), syscall.LOCK_UN)
	if err := w.file.Close(); err != nil && w.err == nil {
		w.err = errors.Wrap(err, "closing the gate log")
	}
	w.file = nil
}

// leadsTo reports that the path is still that of the open file.
func leadsTo(path string, file *os.File) bool {
	at, err := os.Lstat(path)
	if err != nil {
		return false
	}
	open, err := file.Stat()
	return err == nil && os.SameFile(at, open)
}

// errNoFolder is a name that should be a folder and is a link or a file.
var errNoFolder = errors.New("Ratchet does not go through it")

// openFolder opens the folder of that name in parent. A link is refused, also
// one that stays inside parent, which os.Root would follow. What is returned
// is the folder that was at the name, whatever takes its place afterwards.
func openFolder(parent *os.Root, name string) (*os.Root, error) {
	path := filepath.Join(parent.Name(), name)
	at, err := parent.Lstat(name)
	switch {
	case err != nil:
		return nil, errors.Wrap(err, "reading "+path)
	case at.Mode()&fs.ModeSymlink != 0:
		return nil, errors.Wrap(errNoFolder, path+" is a link")
	case !at.IsDir():
		return nil, errors.Wrap(errNoFolder, path+" is not a folder")
	}
	folder, err := parent.OpenRoot(name)
	if err != nil {
		return nil, errors.Wrap(err, "opening "+path)
	}
	open, err := folder.Stat(".")
	if err != nil || !os.SameFile(at, open) {
		_ = folder.Close()
		return nil, errors.Wrap(errNoFolder, path+" changed while it was opened")
	}
	return folder, nil
}

// makeFolder makes the folder of that name in parent, unless it is there, and
// opens it.
func makeFolder(parent *os.Root, name string) (*os.Root, error) {
	if err := parent.Mkdir(name, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, errors.Wrap(err, "making "+filepath.Join(parent.Name(), name))
	}
	return openFolder(parent, name)
}

// LogState says whether the gate that wrote a log has ended.
type LogState string

const (
	// LogStateUnstarted is a log with no first line, which says nothing of a
	// gate.
	LogStateUnstarted LogState = "unstarted"
	// LogStateFinished is a log with its last line.
	LogStateFinished LogState = "finished"
	// LogStateRunning is a log without a footer whose gate still holds the lock.
	LogStateRunning LogState = "running"
	// LogStateInterrupted is a log without a footer or a gate holding its lock.
	LogStateInterrupted LogState = "interrupted"
)

// ReadLog returns the state of the gate log at the path, and when its gate
// started.
func ReadLog(path string) (LogState, time.Time, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", time.Time{}, errors.Wrap(err, "opening the gate log")
	}
	defer func() { _ = file.Close() }()
	return readLog(file)
}

// lastLineReadBytes is how much of a log is read at first to find its last line.
const lastLineReadBytes = 64 * 1024

// readLog reads the first line and the last one. A log can hold many megabytes
// of output between them, and a view reads one for each step.
func readLog(file *os.File) (LogState, time.Time, error) {
	// The lock is tried before the file is read. In the other order, a gate
	// that ended in between would be taken as interrupted.
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	held := errors.Is(err, syscall.EWOULDBLOCK)
	if err != nil && !held {
		return "", time.Time{}, errors.Wrap(err, "trying the lock of the gate log")
	}
	first, err := bufio.NewReader(file).ReadString('\n')
	switch {
	case errors.Is(err, io.EOF):
		return LogStateUnstarted, time.Time{}, nil
	case err != nil:
		return "", time.Time{}, errors.Wrap(err, "reading the gate log")
	}
	var header logHeader
	if json.Unmarshal([]byte(first), &header) != nil {
		return LogStateUnstarted, time.Time{}, nil
	}
	started, err := time.Parse(time.RFC3339, header.Started)
	if err != nil {
		return LogStateUnstarted, time.Time{}, nil //nolint:nilerr // Ratchet wrote no such line.
	}
	last, err := lastLine(file, int64(len(first)))
	if err != nil {
		return "", time.Time{}, errors.Wrap(err, "reading the end of the gate log")
	}
	// Of the lines after the first, only the last one starts with a brace: the
	// others start with their time.
	switch {
	case json.Unmarshal(last, &logFooter{}) == nil:
		return LogStateFinished, started, nil
	case held:
		return LogStateRunning, started, nil
	}
	return LogStateInterrupted, started, nil
}

// lastLine returns the last line of the file after the position, and nil when
// there is none or it has no end yet.
func lastLine(file *os.File, after int64) ([]byte, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, errors.Wrap(err, "reading the size of the file")
	}
	for size := int64(lastLineReadBytes); ; size *= 2 {
		from := max(after, info.Size()-size)
		content := make([]byte, max(0, info.Size()-from))
		if _, err := file.ReadAt(content, from); err != nil && !errors.Is(err, io.EOF) {
			return nil, errors.Wrap(err, "reading the file")
		}
		body, ended := bytes.CutSuffix(content, []byte("\n"))
		if !ended {
			return nil, nil
		}
		if i := bytes.LastIndexByte(body, '\n'); i >= 0 {
			return body[i+1:], nil
		}
		if from == after {
			return body, nil
		}
	}
}

// NewestLog is what the newest gate log of a step says.
type NewestLog struct {
	// Path is the selected log's file path.
	Path string
	// State is the state reported by the selected log.
	State LogState
	// Started is when the gate recorded its start.
	Started time.Time
}

// Newest reads the newest gate log of the step in the logs folder, and returns
// a zero value when the step has none. Logs of one second are read together,
// and one whose gate is running counts over one that was interrupted, which
// counts over one that finished. It does not go through a link, as a gate does
// not write through one.
func Newest(folder, planID, step string) (NewestLog, error) {
	var none NewestLog
	if !filepath.IsAbs(folder) || !plan.IsID(planID) {
		return none, nil
	}
	// Nothing is wrong with a folder that is not there yet, and a link or a
	// file where a folder belongs is reported by the gate that cannot write.
	absent := func(err error) error {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errNoFolder) || errors.Is(err, syscall.ENOTDIR) {
			return nil
		}
		return err
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return none, absent(errors.Wrap(err, "opening the logs folder"))
	}
	defer func() { _ = root.Close() }()
	gates, err := openFolder(root, gateLogsFolder)
	if err != nil {
		return none, absent(err)
	}
	defer func() { _ = gates.Close() }()
	logs, err := openFolder(gates, planID)
	if err != nil {
		return none, absent(err)
	}
	defer func() { _ = logs.Close() }()
	dir, err := logs.Open(".")
	if err != nil {
		return none, errors.Wrap(err, "opening "+logs.Name())
	}
	defer func() { _ = dir.Close() }()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return none, errors.Wrap(err, "reading "+logs.Name())
	}

	var names []string
	for _, entry := range entries {
		match := gateLogName.FindStringSubmatch(entry.Name())
		if match != nil && entry.Type().IsRegular() && strings.HasPrefix(entry.Name(), match[1]+"-"+step+"-") {
			names = append(names, entry.Name())
		}
	}
	// A name starts with its time, so this is from the newest.
	slices.SortFunc(names, func(a, b string) int { return strings.Compare(b, a) })
	counts := map[LogState]int{LogStateFinished: 1, LogStateInterrupted: 2, LogStateRunning: 3}
	newest, second := none, ""
	for _, name := range names {
		at := name[:len(logTimeFormat)]
		if newest.State != "" && at != second {
			break
		}
		path := filepath.Join(folder, gateLogsFolder, planID, name)
		file, err := logs.Open(name)
		// A gate that prunes can have removed it since it was listed.
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return none, errors.Wrap(err, "opening "+path)
		}
		state, started, err := readLog(file)
		_ = file.Close()
		if err != nil {
			return none, errors.WithMessage(err, path)
		}
		if counts[state] > counts[newest.State] {
			newest, second = NewestLog{Path: path, State: state, Started: started}, at
		}
	}
	return newest, nil
}

// prune removes the gate logs below the folder whose names give a time older
// than the days allow. It removes nothing else, and no log whose gate is running.
// What it cannot remove is given to warn.
func prune(folder string, days *int, now time.Time, warn func(string)) {
	kept := defaultLogDays
	if days != nil {
		kept = *days
	}
	if kept == 0 || !filepath.IsAbs(folder) {
		return
	}
	before := now.Add(-time.Duration(kept) * 24 * time.Hour)
	failed := func(err error) {
		// A link and a file where a folder belongs are reported when a log is
		// opened there, and a folder that is not there holds nothing.
		if err != nil && !errors.Is(err, errNoFolder) && !errors.Is(err, fs.ErrNotExist) {
			warn("old logs were not removed: " + err.Error())
		}
	}
	list := func(folder *os.Root) []os.DirEntry {
		dir, err := folder.Open(".")
		if err != nil {
			failed(err)
			return nil
		}
		defer func() { _ = dir.Close() }()
		entries, err := dir.ReadDir(-1)
		failed(err)
		return entries
	}
	// A logs folder that is a file is reported when the log is opened.
	if info, err := os.Stat(folder); err == nil && !info.IsDir() {
		return
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		failed(err)
		return
	}
	defer func() { _ = root.Close() }()
	gates, err := openFolder(root, gateLogsFolder)
	if err != nil {
		failed(err)
		return
	}
	defer func() { _ = gates.Close() }()

	for _, p := range list(gates) {
		if !plan.IsID(p.Name()) {
			continue
		}
		logs, err := openFolder(gates, p.Name())
		if err != nil {
			failed(err)
			continue
		}
		for _, entry := range list(logs) {
			match := gateLogName.FindStringSubmatch(entry.Name())
			if match == nil || !entry.Type().IsRegular() {
				continue
			}
			at, err := time.Parse(logTimeFormat, match[1])
			if err != nil || !at.Before(before) {
				continue
			}
			if err := removeUnlocked(logs, entry.Name()); err != nil {
				warn("an old log was not removed: " + err.Error())
			}
		}
		_ = logs.Close()
	}
}

// removeUnlocked removes a log, unless its gate holds it.
func removeUnlocked(folder *os.Root, name string) error {
	path := filepath.Join(folder.Name(), name)
	file, err := folder.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return errors.Wrap(err, "opening "+path)
	}
	defer func() { _ = file.Close() }()
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil
	}
	if err != nil {
		return errors.Wrap(err, "trying the lock of "+path)
	}
	// Another gate can have removed it since.
	if err := folder.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errors.Wrap(err, "removing "+path)
	}
	return nil
}
