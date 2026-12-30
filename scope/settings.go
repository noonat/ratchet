package scope

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
)

// FileName is the name of every settings file (DIS-4).
const FileName = "ratchet.json"

// maxFileBytes bounds how much of a settings file is read. A real one is a few
// hundred bytes.
const maxFileBytes = 1024 * 1024

// readContent returns the content of the file, and false when nothing is at the
// path. Anything else that stops the read is a refusal: a link to nothing, a
// directory and a folder that cannot be searched are not the same as no file.
func readContent(path string) ([]byte, bool, error) {
	f, _, err := openRegular(path)
	if absent(err) {
		if _, linkErr := os.Lstat(path); absent(linkErr) {
			return nil, false, nil
		}
		return nil, false, unreadable(path, errors.New("it is a link to a file that is not there"))
	}
	if err != nil {
		return nil, false, unreadable(path, err)
	}
	defer func() { _ = f.Close() }()
	content, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return nil, false, unreadable(path, err)
	}
	return content, true, nil
}

var errNotRegular = errors.New("it is not a regular file")

// openRegular opens a file to read, and refuses anything else. It opens first
// and then looks, so that what is at the path cannot change in between, and
// without blocking, which the open of a named pipe would do.
func openRegular(path string) (*os.File, fs.FileInfo, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, errors.Wrap(err, "opening the file")
	}
	info, err := f.Stat()
	switch {
	case err != nil:
		err = errors.Wrap(err, "opening the file")
	case !info.Mode().IsRegular():
		err = errNotRegular
	default:
		return f, info, nil
	}
	_ = f.Close()
	return nil, nil, err
}

// absent reports that nothing is at a path. A path under a file is one.
func absent(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// unreadable refuses a path that cannot be read.
func unreadable(path string, err error) *api.Refusal {
	// A PathError repeats the path.
	var pathError *fs.PathError
	if errors.As(err, &pathError) {
		err = pathError.Err
	}
	return &api.Refusal{Code: api.CodeIO, Message: path + ": cannot be read: " + err.Error(), Path: path}
}

// inspectFile reads one settings file, with everything that is wrong in it. The
// file is nil when nothing is at the path.
func inspectFile(path string, role Role) (*File, []Problem, error) {
	content, found, err := readContent(path)
	if err != nil || !found {
		return nil, nil, err
	}
	if len(content) > maxFileBytes {
		return &File{}, []Problem{{Message: "the file is larger than 1 MiB, the most that a settings file may be"}}, nil
	}
	return parse(content, role)
}

// badSettings refuses a file for its problems, of which there is at least one.
func badSettings(path string, problems []Problem) *api.Refusal {
	first := problems[0]
	message := path
	if first.Line > 0 {
		message += ":" + strconv.Itoa(first.Line)
	}
	message += ": " + first.Message
	if more := len(problems) - 1; more > 0 {
		message += " (and " + strconv.Itoa(more) + " more in this file)"
	}
	return &api.Refusal{
		Code:    api.CodeBadSettings,
		Message: message,
		Fix:     []string{"ratchet check " + Quote(path)},
		Path:    path,
		Line:    first.Line,
	}
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// Unsafe reports a character that changes how a terminal shows what is around
// it: a control character, one that reorders text, and a line or paragraph
// separator.
func Unsafe(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || unicode.In(r, unicode.Zl, unicode.Zp)
}

// Quote writes an argument of a printed command so that a shell passes it on as
// it is (AGC-7). One that a terminal would not show as it is, is written in the
// $'...' form, with its bytes escaped, which bash, zsh and ksh turn back.
func Quote(arg string) string {
	if plainWord.MatchString(arg) {
		return arg
	}
	if !utf8.ValidString(arg) || strings.ContainsFunc(arg, Unsafe) {
		return escaped(arg)
	}
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

// escaped is an argument in the $'...' form.
func escaped(arg string) string {
	var b strings.Builder
	b.WriteString("$'")
	for i := 0; i < len(arg); {
		r, size := utf8.DecodeRuneInString(arg[i:])
		switch {
		case r == utf8.RuneError && size == 1 || Unsafe(r):
			for _, c := range []byte(arg[i : i+size]) {
				fmt.Fprintf(&b, `\x%02x`, c)
			}
		case r == '\'' || r == '\\':
			b.WriteString(`\` + string(r))
		default:
			b.WriteRune(r)
		}
		i += size
	}
	return b.String() + "'"
}

// lookup returns a variable of an environment in the form os.Environ returns.
// The last of two wins, as it does for a process that is started with both.
func lookup(env []string, name string) string {
	value := ""
	for _, v := range env {
		if n, val, found := strings.Cut(v, "="); found && n == name {
			value = val
		}
	}
	return value
}

// userFile returns the path of the user's own file, or "" when the environment
// gives no folder for it. A relative XDG_CONFIG_HOME or HOME is ignored, as
// the XDG base directory specification says.
func userFile(env []string) string {
	folder := lookup(env, "XDG_CONFIG_HOME")
	if !filepath.IsAbs(folder) {
		home := lookup(env, "HOME")
		if !filepath.IsAbs(home) {
			return ""
		}
		folder = filepath.Join(home, ".config")
	}
	return filepath.Join(folder, "ratchet", FileName)
}

// UserDefaults returns the defaults of the user's file, and nil when there is
// no file or it sets none.
func UserDefaults(env []string) (*Defaults, error) {
	path := userFile(env)
	if path == "" {
		return nil, nil
	}
	file, problems, err := inspectFile(path, RoleUser)
	switch {
	case err != nil || file == nil:
		return nil, err
	case len(problems) > 0:
		return nil, badSettings(path, problems)
	}
	return file.Defaults, nil
}

// CommitsFor returns who commits: what the workspace file says, then the user's
// default, then the user (AGC-8). Either argument may be nil.
func CommitsFor(w *WorkspaceObject, d *Defaults) Commits {
	switch {
	case w != nil && w.Commits != "":
		return w.Commits
	case d != nil && d.Commits != "":
		return d.Commits
	}
	return CommitsUser
}

// ApprovalFor returns whether a run confirms approval. Either file can turn the
// check on, and a workspace file cannot turn the user's off (EYE-4). Either
// argument may be nil.
func ApprovalFor(w *WorkspaceObject, d *Defaults) Approval {
	if w != nil && w.Approval == ApprovalEyeball || d != nil && d.Approval == ApprovalEyeball {
		return ApprovalEyeball
	}
	return ApprovalNone
}

// StateDir returns the machine's Ratchet state directory from the caller's
// environment. Relative XDG and home paths are ignored.
func StateDir(env []string) string {
	folder := lookup(env, "XDG_STATE_HOME")
	if !filepath.IsAbs(folder) {
		home := lookup(env, "HOME")
		if !filepath.IsAbs(home) {
			return ""
		}
		folder = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(folder, "ratchet")
}
