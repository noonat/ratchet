package p

import (
	o "os"
	"os/exec"
	"os/user"
	"path/filepath"
)

func f(dir string) {
	exec.LookPath("git")
	user.Current()
	o.NewFile(1, "")
	o.CreateTemp("", "x")
	o.MkdirTemp("", "x")
	o.Chmod("a", 0)
	o.Chown("b", 0, 0)
	o.Chtimes("c", t, t)
	o.CopyFS("d", nil)
	o.Create("e")
	o.DirFS(".")
	o.Lchown("f", 0, 0)
	o.Link("g", "/h")
	o.Link("/i", "j")
	o.Lstat("k")
	o.Mkdir("l", 0)
	o.MkdirAll("m", 0)
	o.Open("n")
	o.OpenFile("o", 0, 0)
	o.OpenInRoot("p", "/q")
	o.OpenRoot("r")
	o.ReadDir("s")
	o.ReadFile(`t/u`)
	o.Readlink("v")
	o.Remove("w")
	o.RemoveAll("x")
	o.Rename("y", "/z")
	o.Rename("/y", "z")
	o.Stat("..")
	o.Symlink("/target", "aa")
	o.Truncate("bb", 0)
	o.WriteFile("cc", nil, 0)
	filepath.EvalSymlinks("dd")
	filepath.Glob("*.ee")
	filepath.Walk("ff", nil)
	filepath.WalkDir("gg", nil)

	// What the syntax does not show to be relative passes.
	o.ReadFile(dir)
	o.ReadFile(dir + "/a")
	o.ReadFile("/absolute")
	o.CreateTemp(dir, "x")
	o.MkdirTemp("/absolute", "")
	o.WriteFile(dir, []byte("text"), 0)
	o.OpenInRoot(dir, "name")
	o.Symlink("relative/target", dir)
	exec.Command("git")
	o.ReadFile()
}
