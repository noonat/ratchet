package scope

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
)

// SettingsTarget selects the file a settings command writes.
func SettingsTarget(q Request, init, global bool) (string, error) {
	if global {
		if path := userFile(q.Env); path != "" {
			return path, nil
		}
		return "", &api.Refusal{Code: api.CodeIO, Message: "set XDG_CONFIG_HOME or HOME to an absolute directory"}
	}
	if init {
		dir, err := workingDir(q.Dir)
		if err != nil {
			return "", err
		}
		path := q.Workspace
		if path == "" {
			path = FileName
		}
		return atFolder(dir, path), nil
	}
	// Locate a workspace even when a mapping points below a work tree. The
	// mapping command can replace that entry with a valid one.
	w, broken, err := locate(q, false)
	if err != nil {
		return "", err
	}
	if w != nil {
		return w.Path, nil
	}
	if len(broken) > 0 {
		b := broken[0]
		refusal := badSettings(b.path, b.problems)
		refusal.Fix = []string{b.command()}
		return "", refusal
	}
	return "", &api.Refusal{Code: api.CodeNoScope, Message: "no workspace file was found", Fix: []string{"ratchet workspace init"}}
}

// EditSettings applies one setting to the bytes read under the file lock.
func EditSettings(path string, content []byte, init, global bool, key, name, value string) ([]byte, []string, error) {
	object := "workspace"
	role := RoleShared
	if global {
		object, role = "defaults", RoleUser
	}
	raw := map[string]json.RawMessage{"version": json.RawMessage("1")}
	values := map[string]json.RawMessage{}
	if content != nil {
		_, problems, err := parse(content, role)
		if err != nil {
			return nil, nil, err
		}
		if len(problems) != 0 {
			return nil, nil, settingsEditRefusal(path, problems, global)
		}
		if err := json.Unmarshal(content, &raw); err != nil {
			return nil, nil, errors.Wrap(err, "reading settings")
		}
		if part, found := raw[object]; found {
			if init {
				return nil, nil, &api.Refusal{Code: api.CodeBadSettings, Path: path, Message: "the file already has a workspace"}
			}
			if err := json.Unmarshal(part, &values); err != nil {
				return nil, nil, errors.Wrap(err, "reading "+object)
			}
		}
	}
	w := Workspace{Path: path, Dir: filepath.Dir(path)}
	switch key {
	case "repos", "plans":
		if err := w.editPath(key, name, value, values); err != nil {
			return nil, nil, err
		}
	case "commits", "approval":
		values[key] = jsonString(value)
	}
	encoded, err := json.Marshal(values)
	if err != nil {
		return nil, nil, errors.Wrap(err, "encoding "+object)
	}
	raw[object] = encoded
	next, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return nil, nil, errors.Wrap(err, "encoding settings")
	}
	file, problems, err := parse(next, role)
	if err != nil {
		return nil, nil, err
	}
	if len(problems) != 0 {
		return nil, nil, settingsEditRefusal(path, problems, global)
	}
	w.File = file
	problems, err = w.readMappings()
	if err != nil {
		return nil, nil, err
	}
	problems = append(problems, w.pathProblems()...)
	if len(problems) > 0 {
		sortByLine(problems)
		return nil, nil, settingsEditRefusal(path, problems, global)
	}
	var notices []string
	for _, mapping := range w.Mappings {
		if WorkTreeRoot(mapping.Dir) == "" {
			notices = append(notices, fmt.Sprintf("%q maps outside git, so gate passes will not be reused and a run will be refused", mapping.Name))
		}
	}
	return append(next, '\n'), notices, nil
}

func settingsEditRefusal(path string, problems []Problem, global bool) *api.Refusal {
	refusal := badSettings(path, problems)
	if !global && filepath.Base(path) != FileName {
		refusal.Fix = []string{"ratchet check --workspace " + Quote(path)}
	}
	return refusal
}

func (w Workspace) editPath(key, name, path string, values map[string]json.RawMessage) error {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return &api.Refusal{Code: api.CodeNoSuchPath, Path: path, Message: path + ": expected an existing directory"}
	}
	relative, err := filepath.Rel(w.Dir, path)
	if err != nil {
		return errors.Wrap(err, "finding the path relative to "+w.Dir)
	}
	if key == "repos" {
		repos := map[string]string{}
		if raw, ok := values[key]; ok {
			if err := json.Unmarshal(raw, &repos); err != nil {
				return errors.Wrap(err, "reading repository mappings")
			}
		}
		repos[name] = relative
		return putSetting(values, key, repos)
	}
	var plans []string
	if raw, ok := values[key]; ok {
		if err := json.Unmarshal(raw, &plans); err != nil {
			return errors.Wrap(err, "reading plans folders")
		}
	}
	if !slices.ContainsFunc(plans, func(p string) bool { return realPath(atFolder(w.Dir, p)) == realPath(path) }) {
		plans = append(plans, relative)
	}
	return putSetting(values, key, plans)
}

func putSetting(values map[string]json.RawMessage, key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return errors.Wrap(err, "encoding "+key)
	}
	values[key] = raw
	return nil
}

func jsonString(value string) json.RawMessage {
	raw, _ := json.Marshal(value)
	return raw
}
