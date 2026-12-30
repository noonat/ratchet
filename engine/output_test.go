package engine_test

import (
	"testing"

	"github.com/noonat/ratchet/engine"
)

// This file names only what the engine and api export, so it compiles only
// while a program outside this module can write these functions (ENG-2).
func TestAGatesOutputCanBeTakenFromOutsideTheModule(t *testing.T) {
	t.Parallel()

	var lines []string
	output := func(line engine.GateLine) {
		if line.Command > 0 && line.Stream == "out" {
			lines = append(lines, line.Text)
		}
	}
	command := engine.GateCommand{Output: output}
	request := engine.GateRequest{Output: output}

	command.Output(engine.GateLine{Command: 1, Stream: "out", Text: "one"})
	request.Output(engine.GateLine{Stream: "ratchet", Text: "narration"})
	if len(lines) != 1 || lines[0] != "one" {
		t.Errorf("lines %q", lines)
	}
}
