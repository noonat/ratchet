package gate

import (
	"github.com/noonat/ratchet/scope"
	"github.com/noonat/ratchet/status"
)

// Resolve gives each command of a step's gate the folder it runs in and the
// timeout of its repository, as the workspace says. An error means that the
// gate is unknown, and none of its commands is to be run (DIS-6). The workspace
// may be nil.
func Resolve(w *scope.Workspace, commands []status.Command) ([]Command, error) {
	var resolved []Command
	for _, c := range commands {
		folder, err := w.GateDir(c.Repo, c.Dir)
		if err != nil {
			return nil, err
		}
		repository, err := w.Repository(c.Repo)
		if err != nil {
			return nil, err
		}
		resolved = append(resolved, Command{
			Run: c.Run, Repo: c.Repo, Dir: c.Dir, Folder: folder,
			Timeout: c.Timeout, RepoTimeout: repository.Timeout,
		})
	}
	return resolved, nil
}
