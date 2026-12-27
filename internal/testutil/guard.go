package testutil

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// watched is a file or folder under the user's real folders that no test may
// change.
type watched struct {
	path string
	// locks says that the folder is Ratchet's state folder. Gates and runs that
	// a test did not start create it and hold lock files in its runs and slots
	// folders while the suite runs (CON-8, GATE-10), so those three folders are
	// left out of a snapshot. Everything else in it is recorded.
	locks bool
}

// watchedPaths returns the paths that no test may change (ENG-8). Other programs
// write to the rest of the user's folders while the suite runs, so nothing else
// is watched.
func watchedPaths(folders map[string]string) []watched {
	home := folders["HOME"]
	// folder returns the variable's value, or the default under HOME. It
	// returns "" when neither is an absolute path.
	folder := func(variable string, underHome ...string) string {
		if v := folders[variable]; filepath.IsAbs(v) {
			return v
		}
		if !filepath.IsAbs(home) {
			return ""
		}
		return filepath.Join(append([]string{home}, underHome...)...)
	}

	var paths []watched
	add := func(dir, name string, locks bool) {
		if dir != "" {
			paths = append(paths, watched{path: filepath.Join(dir, name), locks: locks})
		}
	}
	add(folder("XDG_CONFIG_HOME", ".config"), "ratchet", false)
	add(folder("XDG_STATE_HOME", ".local", "state"), "ratchet", true)
	add(folder("XDG_DATA_HOME", ".local", "share"), "ratchet", false)
	claude := folder("CLAUDE_CONFIG_DIR", ".claude")
	add(claude, "settings.json", false)
	add(claude, filepath.Join("plugins", "installed_plugins.json"), false)
	return paths
}

// snapshot maps each file and folder at or under the paths to a description
// that changes when its content does. It holds no content, because a settings
// file can hold secrets and the differences are printed.
func snapshot(paths []watched) map[string]string {
	found := map[string]string{}
	for _, w := range paths {
		path := w.path
		// A dotfile manager can make the path a symbolic link, which WalkDir
		// does not follow.
		resolved, err := filepath.EvalSymlinks(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			found[path] = "unreadable: " + err.Error()
			continue
		}
		// The callback records each error and returns nil, so WalkDir returns
		// none.
		_ = filepath.WalkDir(resolved, func(p string, d fs.DirEntry, err error) error {
			name := path + p[len(resolved):]
			if w.locks && d != nil && d.IsDir() {
				switch name {
				case path:
					if err == nil {
						return nil
					}
				case filepath.Join(path, "runs"), filepath.Join(path, "slots"):
					return filepath.SkipDir
				}
			}
			if err != nil {
				found[name] = "unreadable: " + err.Error()
				return nil
			}
			found[name] = describe(p, d.Type())
			return nil
		})
	}
	return found
}

func describe(path string, mode fs.FileMode) string {
	switch {
	case mode.IsDir():
		return "folder"
	case mode&fs.ModeSymlink != 0:
		target, err := os.Readlink(path)
		if err != nil {
			return "unreadable: " + err.Error()
		}
		return "link to " + target
	case mode.IsRegular():
		content, err := os.ReadFile(path)
		if err != nil {
			return "unreadable: " + err.Error()
		}
		return fmt.Sprintf("file %x", sha256.Sum256(content))
	default:
		return mode.String()
	}
}

// differences names each path that was created, deleted or changed.
func differences(before, after map[string]string) []string {
	var changed []string
	for _, path := range slices.Sorted(maps.Keys(after)) {
		if was, ok := before[path]; !ok {
			changed = append(changed, "created "+path)
		} else if was != after[path] {
			changed = append(changed, "changed "+path)
		}
	}
	for _, path := range slices.Sorted(maps.Keys(before)) {
		if _, ok := after[path]; !ok {
			changed = append(changed, "deleted "+path)
		}
	}
	return changed
}
