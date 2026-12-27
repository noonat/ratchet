package p

import (
	"flag"
	"fmt"
	o "os"
	"log"
	"log/slog"
	"path/filepath"
	"syscall"

	"github.com/noonat/ratchet/internal/cli"
	"github.com/noonat/ratchet/internal/term"
)

func f(run logger) {
	o.Exit(1)
	_ = o.Getenv("A")
	get := o.Getwd
	fmt.Println(o.Stdout, o.Args)
	log.Fatal("x")
	slog.Info("x")
	_, _ = filepath.Abs("x")
	_ = syscall.Environ()
	print("x")
	println("x")

	// What takes its writer, file or folder from the caller is fine.
	fmt.Fprintln(nil, fmt.Sprint(o.ReadFile, filepath.Join, syscall.ENOENT))
	log.New(nil, "", 0).Print("x")
	run.Print("x")
}
