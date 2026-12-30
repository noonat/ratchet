package proc

import (
	"testing"
)

func TestAMarkMatchesOneWholeVariable(t *testing.T) {
	t.Parallel()

	const mark = "_RATCHET_CHILD_ab=1"
	for content, want := range map[string]bool{
		mark + "\x00":                    true,
		"A=1\x00" + mark + "\x00B=2\x00": true,
		"":                               false,
		"_RATCHET_CHILD_cd=1\x00":        false,
		"_RATCHET_CHILD_ab=10\x00":       false,
		"X_RATCHET_CHILD_ab=1\x00":       false,
		"A=" + mark + "\x00":             false,
		"_RATCHET_CHILD_ab=\x001\x00":    false,
	} {
		if got := environHasMark([]byte(content), mark); got != want {
			t.Errorf("environHasMark(%q) = %v", content, got)
		}
	}
	if environHasMark([]byte("A=1\x00\x00"), "") {
		t.Error("an empty mark matched")
	}
}

func TestEveryMarkIsNew(t *testing.T) {
	t.Parallel()

	if a, b := newMark(), newMark(); a == b {
		t.Errorf("two marks are %q", a)
	}
}

func TestParseStat(t *testing.T) {
	t.Parallel()

	// A program can have a name that looks like the fields that follow it. The
	// state is field 3 of the file, the group 5 and the number of threads 20.
	const rest = " 0 -1 4194304 1 0 0 0 0 0 0 0 20 0 7 0 1\n"
	got, ok := parseStat("12 (a) Z 1 7 (b) S 3 45 45" + rest)
	if want := (stat{state: "S", pgrp: 45, threads: 7}); !ok || got != want {
		t.Errorf("%+v, %v", got, ok)
	}
	const short = "12 (a) S 3 45 45 0 -1 4194304 1 0 0 0 0 0 0 0 20 0"
	for _, bad := range []string{"", "12 (a", "12 (a) S 3", short, "12 (a) S 3 x 45" + rest, "12 (a) S 3 45 45 0 -1 4194304 1 0 0 0 0 0 0 0 20 0 x 0 1"} {
		if _, ok := parseStat(bad); ok {
			t.Errorf("parsed %q", bad)
		}
	}
}

// A process whose first thread has exited shows Z while the others run.
func TestAProcessRunsWhileItHasThreads(t *testing.T) {
	t.Parallel()

	for s, want := range map[stat]bool{
		{state: "S", threads: 1}: true,
		{state: "Z", threads: 1}: false,
		{state: "X", threads: 1}: false,
		{state: "Z", threads: 2}: true,
	} {
		if got := s.running(); got != want {
			t.Errorf("%+v running %v", s, got)
		}
	}
}
