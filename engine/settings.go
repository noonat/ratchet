package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
)

// SettingsChange is one workspace or user defaults edit.
type SettingsChange struct {
	// Init requests a new settings file.
	Init bool
	// Global selects the user's defaults file.
	Global bool
	// Key is the setting to change.
	Key string
	// Name identifies a named mapping when Key selects one.
	Name string
	// Value is the new value of the setting.
	Value string
	// Caller identifies who is requesting the change.
	Caller Caller
}

// SettingsResult reports the file written and any warnings.
type SettingsResult struct {
	// Path is the settings file that was written.
	Path string `json:"path"`
	// Notices are warnings to display on standard error.
	Notices []string `json:"-"`
}

// Settings changes a settings file under the same lock as other file writes.
func (e Engine) Settings(ctx context.Context, q scope.Request, c SettingsChange) (*SettingsResult, error) {
	if c.Caller.By == plan.RoleAgent && (c.Key == "commits" && c.Value == "agent" || c.Key == "approval" && c.Value == "none") {
		return nil, &api.Refusal{Code: api.CodeNotAllowed, Message: "a user must make this settings change"}
	}
	switch c.Key {
	case "commits":
		if c.Value != "user" && c.Value != "agent" {
			return nil, usageRefusal("workspace commits needs user or agent")
		}
	case "approval":
		if c.Value != "eyeball" && c.Value != "none" {
			return nil, usageRefusal("workspace approval needs eyeball or none")
		}
	case "plans", "repos":
		if c.Value == "" || c.Key == "repos" && c.Name == "" {
			return nil, usageRefusal("give a repository name and directory for map, or a directory for plans")
		}
		if !filepath.IsAbs(c.Value) {
			c.Value = filepath.Join(q.Dir, c.Value)
		}
	}
	path, err := scope.SettingsTarget(q, c.Init, c.Global)
	if err != nil {
		return nil, err
	}
	if c.Global {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, settingsIO(path, err)
		}
	}
	result := &SettingsResult{Path: path}
	write := e.Write
	if c.Init || c.Global {
		write = e.Create
	}
	err = write(ctx, path, func(content []byte) ([]byte, error) {
		next, notices, err := scope.EditSettings(path, content, c.Init, c.Global, c.Key, c.Name, c.Value)
		if err != nil {
			return nil, err
		}
		if err := e.checkSettingsTracked(ctx, path, next); err != nil {
			return nil, err
		}
		result.Notices = notices
		if root := scope.WorkTreeRoot(filepath.Dir(path)); c.Init && content == nil && root != "" {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return nil, errors.Wrap(err, "finding the exclusion path")
			}
			result.Notices = append(result.Notices, fmt.Sprintf("%s will show as untracked. To hide it, add /%s to .git/info/exclude", path, filepath.ToSlash(rel)))
		}
		return next, nil
	})
	if err != nil {
		var refusal *api.Refusal
		if errors.As(err, &refusal) {
			return nil, refusal
		}
		return nil, settingsIO(path, err)
	}
	return result, nil
}

func (e Engine) checkSettingsTracked(ctx context.Context, path string, next []byte) error {
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil && resolved != path {
		if err := e.checkSettingsTracked(ctx, resolved, next); err != nil {
			return err
		}
	}
	root := scope.WorkTreeRoot(filepath.Dir(path))
	if root == "" {
		return nil
	}
	if e.Git == nil {
		return errors.New("checking whether settings are tracked needs git")
	}
	g, err := e.Git()
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return errors.Wrap(err, "finding the settings path in git")
	}
	tracked, err := g.Tracked(ctx, root, filepath.ToSlash(rel))
	if err != nil {
		return errors.Wrap(err, "checking whether settings are tracked")
	}
	if tracked {
		return &api.Refusal{
			Code: api.CodeSettingsTracked, Path: path, Change: string(next),
			Message: "this settings file is tracked by git. Make the change by hand or put a workspace object in " + filepath.Dir(root),
		}
	}
	return nil
}

func settingsIO(path string, err error) *api.Refusal {
	return &api.Refusal{Code: api.CodeIO, Path: path, Message: fmt.Sprintf("%s: %s", path, err)}
}
