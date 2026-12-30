package files

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/noonat/ratchet/internal/errors"
)

// DefaultLockWait is how long a write waits for the lock on a folder (CON-1).
const DefaultLockWait = 5 * time.Second

// attempts is how many times a write starts over when it finds that the file or
// its folder changed under it, which only a program that takes no lock can do.
const attempts = 3

// ChangeFunc returns the new content of a file from its content. It gets a copy,
// which it may edit in place, and nil for a file that does not exist. A write
// can call it more than once, and only the result of the last call is written.
//
// A ChangeFunc that returns no content, nil or empty, is refused, unless the file
// is there and empty already, because a plan is never empty and a forgotten
// return looks the same.
// It runs under the lock of the file's folder, so it must not write a file of
// that folder through a Writer, which would wait for its own lock.
type ChangeFunc func(content []byte) ([]byte, error)

// Step is a point of a write that a Writer reports.
type Step int

const (
	// StepWaiting is after a try that found the folder's lock held.
	StepWaiting Step = iota
	// StepLocked is after the lock was taken.
	StepLocked
	// StepWritten is after the temporary file was written and flushed.
	StepWritten
	// StepRenamed is after the rename, before the folder is flushed.
	StepRenamed
)

// Writer writes files as CON-1 says. The zero value is ready to use.
type Writer struct {
	// LockWait is how long to wait for a folder's lock. Zero means
	// DefaultLockWait.
	LockWait time.Duration
	// Guard checks the resolved target of each write attempt when set and
	// returns a release function to call when that attempt ends.
	Guard func(context.Context, string) (func(), error)
	// Hook is called at each Step when set.
	Hook func(Step)
	// Sync flushes a file or folder in place of its Sync method when set.
	Sync func(*os.File) error
	// after, when set by a test, is time.After between the tries of a lock.
	after func(time.Duration) <-chan time.Time
}

// UnflushedError is returned by a write that changed the file and then could
// not flush its folder. The new content is in place, and a power loss may still
// bring back the old one.
type UnflushedError struct {
	// Path is the file whose new content has already been installed.
	Path string
	// Err is the error from flushing the containing directory.
	Err error
}

func (e *UnflushedError) Error() string {
	return e.Path + ": the file was changed, but its folder could not be flushed, so a power loss may undo the change: " + e.Err.Error()
}

// Unwrap returns the error of the flush.
func (e *UnflushedError) Unwrap() error { return e.Err }

// errMoved is an attempt that found another program changing the file.
var errMoved = errors.New("another program changed the file or its folder during the write, and nothing was written")

// Write replaces the content of the file at path, which must be absolute, with
// what change returns for it. Every error but an UnflushedError means that
// nothing was written. A missing file is an error that matches fs.ErrNotExist
// (CON-5). A change that returns the content unchanged writes nothing.
func (w Writer) Write(ctx context.Context, path string, change ChangeFunc) error {
	return w.write(ctx, path, change, false)
}

// Create is Write for the commands made to create a file: a missing one is
// created from what change returns for nil. Its folder must exist.
func (w Writer) Create(ctx context.Context, path string, change ChangeFunc) error {
	return w.write(ctx, path, change, true)
}

func (w Writer) write(ctx context.Context, path string, change ChangeFunc, create bool) error {
	if !filepath.IsAbs(path) {
		return errors.New(path + ": the path of a file to write must be absolute")
	}
	wait := w.LockWait
	if wait == 0 {
		wait = DefaultLockWait
	}
	start := time.Now()
	deadline := start.Add(wait)
	var err error
	for range attempts {
		if err = w.attempt(ctx, path, change, create, start, deadline); !errors.Is(err, errMoved) {
			return err
		}
	}
	return errors.WithMessage(err, path)
}

func (w Writer) step(s Step) {
	if w.Hook != nil {
		w.Hook(s)
	}
}

func (w Writer) sync(f *os.File) error {
	if w.Sync != nil {
		return w.Sync(f)
	}
	return f.Sync()
}

// attempt is CON-1's sequence, once.
func (w Writer) attempt(ctx context.Context, path string, change ChangeFunc, create bool, start, deadline time.Time) error {
	dir, _, err := resolve(path, create)
	if err != nil {
		return err
	}
	held, err := w.lockFolder(ctx, dir, start, deadline)
	if err != nil {
		return err
	}
	// Deferred first, so it runs after the temporary file is removed.
	defer held.release()
	w.step(StepLocked)

	// A link can be retargeted, and a folder renamed or replaced, while the
	// lock is waited for.
	dir, name, err := resolve(path, create)
	if err != nil {
		return err
	}
	if !held.is(dir) {
		return errMoved
	}
	if IsTemporary(name) {
		return errors.New(path + ": the name is one of Ratchet's temporary files, which the next write removes")
	}

	if w.Guard != nil {
		release, err := w.Guard(ctx, filepath.Join(dir, name))
		defer release()
		if err != nil {
			return err
		}
	}

	before, err := held.read(name)
	if err != nil {
		return errors.WithMessage(err, path)
	}
	if before.info == nil && !create {
		return missing(path)
	}
	after, err := change(bytes.Clone(before.content))
	if err != nil {
		return err
	}
	if before.info != nil && bytes.Equal(after, before.content) {
		return nil
	}
	if len(after) == 0 {
		return errors.New(path + ": the change returned no content, and nothing was written")
	}
	if before.info != nil {
		if err := held.checkReplaceable(name, before.info); errors.Is(err, errMoved) {
			return err
		} else if err != nil {
			return errors.WithMessage(err, path)
		}
	}

	held.removeLeftovers()
	temporary := temporaryName(name)
	renamed := false
	defer func() {
		if !renamed {
			// The next write in the folder removes it if this fails.
			_ = held.root.Remove(temporary)
		}
	}()
	if err := w.writeTemporary(held.root, temporary, after, before); err != nil {
		return errors.WithMessage(err, path+": nothing was written")
	}
	w.step(StepWritten)
	if err := ctx.Err(); err != nil {
		return errors.Wrap(err, path+": nothing was written")
	}
	if err := held.unchanged(path, dir, name, before, create); err != nil {
		return err
	}
	if err := held.root.Rename(temporary, name); err != nil {
		return errors.Wrap(err, path+": nothing was written")
	}
	renamed = true
	w.step(StepRenamed)
	if err := flushFolder(held.handle, w.sync); err != nil {
		return errors.Wrap(&UnflushedError{Path: path, Err: err}, "writing")
	}
	return nil
}

// writeTemporary writes content to a new file of the folder, with the mode,
// owner, group and access list of the file it is to replace, and flushes it. A
// file that replaces none gets what the umask and the folder give a new file.
func (w Writer) writeTemporary(root *os.Root, name string, content []byte, old version) (err error) {
	replaces := old.info
	mode := fs.FileMode(0o666)
	if replaces != nil {
		// Nobody else can read it before it gets the mode of the original.
		mode = 0o600
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return errors.Wrap(err, "creating the temporary file")
	}
	defer func() {
		if closed := f.Close(); err == nil {
			err = errors.Wrap(closed, "closing the temporary file")
		}
	}()
	if _, err := f.Write(content); err != nil {
		return errors.Wrap(err, "writing the temporary file")
	}
	if replaces != nil {
		if err := keepOwner(f, replaces); err != nil {
			return err
		}
		if err := keepAccessList(f, old.accessList); err != nil {
			return err
		}
		// Chmod is not narrowed by the umask. It comes after the change of
		// owner, which clears the setuid and setgid bits.
		if err := f.Chmod(replaces.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)); err != nil {
			return errors.Wrap(err, "setting the mode of the temporary file")
		}
	}
	return errors.Wrap(w.sync(f), "flushing the temporary file")
}

// keepOwner gives f the owner and group of the file it is to replace. A rename
// would otherwise hand the file to the writer, or to the folder's group, and
// the group's permissions would apply to other users.
func keepOwner(f *os.File, replaces fs.FileInfo) error {
	uid, gid, _, known := ownership(replaces)
	if !known {
		return nil
	}
	info, err := f.Stat()
	if err != nil {
		return errors.Wrap(err, "reading the temporary file's owner")
	}
	if newUID, newGID, _, _ := ownership(info); newUID == uid && newGID == gid {
		return nil
	}
	return errors.Wrap(f.Chown(uid, gid), "keeping the file's owner and group")
}

// resolve returns the folder and the name of the file that path leads to
// through any symbolic links. For a file that does not exist, which only create
// allows, they are those of the path itself.
func resolve(path string, create bool) (dir, name string, err error) {
	real, err := filepath.EvalSymlinks(path)
	if err == nil {
		return filepath.Dir(real), filepath.Base(real), nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", "", errors.Wrap(err, "resolving "+path)
	}
	// Creating the target of a link would be a guess at what the link is for.
	if info, err := os.Lstat(path); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		return "", "", errors.Wrap(fs.ErrNotExist, path+": the symbolic link leads to no file")
	}
	// Split, and not Dir, which would remove "link/.." before the link is
	// resolved.
	parent, name := filepath.Split(path)
	if !create {
		return "", "", missing(path)
	}
	if name == "" || name == "." || name == ".." {
		return "", "", errors.New(path + ": the path does not name a file, so none can be created")
	}
	dir, err = filepath.EvalSymlinks(parent)
	if err != nil {
		return "", "", errors.Wrap(err, "resolving the folder of "+path)
	}
	return dir, name, nil
}

func missing(path string) error {
	return errors.Wrap(fs.ErrNotExist, path+": the file is missing, and this write does not create one")
}

// folder is a locked folder. Every operation on its files goes through root,
// which stays with the locked folder if it is renamed.
type folder struct {
	root *os.Root
	// handle holds the lock.
	handle *os.File
}

// lockFolder locks the folder, not the file, because the rename gives the file
// a new inode (CON-2). Go opens every file closed on exec, so no child process
// inherits the lock (CON-8).
func (w Writer) lockFolder(ctx context.Context, dir string, start, deadline time.Time) (*folder, error) {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errMoved
	}
	if err != nil {
		return nil, errors.Wrap(err, "opening the folder "+dir)
	}
	handle, err := root.Open(".")
	if err == nil {
		after := w.after
		if after == nil {
			after = time.After
		}
		err = lock(ctx, handle, start, deadline, after, func() { w.step(StepWaiting) })
		if err == nil {
			return &folder{root: root, handle: handle}, nil
		}
		_ = handle.Close()
	}
	_ = root.Close()
	return nil, errors.Wrap(err, "locking the folder "+dir)
}

// release closes what was only read, so the errors say nothing.
func (f *folder) release() {
	unlock(f.handle)
	_ = f.handle.Close()
	_ = f.root.Close()
}

// is reports whether dir still names the locked folder.
func (f *folder) is(dir string) bool {
	locked, err := f.handle.Stat()
	if err != nil {
		return false
	}
	now, err := os.Stat(dir)
	return err == nil && os.SameFile(locked, now)
}

// version is a file as it was read. info is nil, and the rest too, when there
// is no file.
type version struct {
	content    []byte
	info       fs.FileInfo
	accessList []byte
}

// same reports whether two reads found one content with the metadata that a
// write keeps or refuses a file for.
func (v version) same(other version) bool {
	if (v.info == nil) != (other.info == nil) || !bytes.Equal(v.content, other.content) ||
		!bytes.Equal(v.accessList, other.accessList) {
		return false
	}
	if v.info == nil {
		return true
	}
	uid, gid, names, _ := ownership(v.info)
	otherUID, otherGID, otherNames, _ := ownership(other.info)
	return v.info.Mode() == other.info.Mode() && uid == otherUID && gid == otherGID && names == otherNames
}

func (f *folder) read(name string) (version, error) {
	// A link or a device that has taken the name is refused without being
	// opened. openFlags keep the open from blocking if a FIFO replaces the file
	// after this check.
	info, err := f.root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return version{}, nil
	}
	if err != nil {
		return version{}, errors.Wrap(err, "reading")
	}
	if !info.Mode().IsRegular() {
		return version{}, errors.New("not a regular file")
	}
	file, err := f.root.OpenFile(name, openFlags, 0)
	if err != nil {
		return version{}, errors.Wrap(err, "reading")
	}
	defer func() { _ = file.Close() }()
	// The mode, owner and links that the write keeps are those of the file it
	// read, and another file can have taken the name since the check.
	if info, err = file.Stat(); err != nil {
		return version{}, errors.Wrap(err, "reading")
	}
	if !info.Mode().IsRegular() {
		return version{}, errors.New("not a regular file")
	}
	content, err := io.ReadAll(file)
	if err != nil {
		return version{}, errors.Wrap(err, "reading")
	}
	list, err := readAccessList(file)
	if err != nil {
		return version{}, err
	}
	return version{content: content, info: info, accessList: list}, nil
}

// checkReplaceable refuses a file that a rename would change in a way its owner
// did not ask for.
func (f *folder) checkReplaceable(name string, info fs.FileInfo) error {
	if _, _, names, known := ownership(info); known && names > 1 {
		return errors.New("the file has several hard links, and a write would leave the other names with the old content")
	}
	// The rename needs only a writable folder, so it would replace a file that
	// is marked read-only.
	if info.Mode().Perm()&0o222 == 0 {
		return errors.Wrap(fs.ErrPermission, "the file is marked read-only")
	}
	// The mode does not show an access list or a read-only mount.
	file, err := f.root.OpenFile(name, probeFlags, 0)
	if err != nil {
		// A replacement can reuse the inode of the regular file that was read.
		now, statErr := f.root.Lstat(name)
		if errors.Is(statErr, fs.ErrNotExist) || statErr == nil && (!now.Mode().IsRegular() || !os.SameFile(now, info)) {
			return errMoved
		}
		return errors.Wrap(err, "the file cannot be written")
	}
	return errors.Wrap(file.Close(), "closing")
}

// unchanged checks, just before the rename, that path still leads to the file
// that was read. A program that takes no lock, such as an editor or git, can
// have saved or removed it since, and the rename would undo that.
func (f *folder) unchanged(path, folder, name string, before version, create bool) error {
	dir, now, err := resolve(path, create)
	// A file that is gone is a change like any other, and the next attempt says
	// that it is missing.
	if errors.Is(err, fs.ErrNotExist) {
		return errMoved
	}
	if err != nil {
		return err
	}
	if dir != folder || !f.is(dir) || now != name {
		return errMoved
	}
	current, err := f.read(name)
	if err != nil {
		return errors.WithMessage(err, path)
	}
	if !current.same(before) {
		return errMoved
	}
	return nil
}

// removeLeftovers removes the temporary files of writers that died. Every
// writer holds the folder's lock while its temporary file exists, so under the
// lock none has a live writer (CON-7). One that cannot be removed, such as
// another user's in a sticky folder, does not block the write.
func (f *folder) removeLeftovers() {
	if !canLock {
		return
	}
	entries, err := fs.ReadDir(f.root.FS(), ".")
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() && IsTemporary(entry.Name()) {
			_ = f.root.Remove(entry.Name())
		}
	}
}
