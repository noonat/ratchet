package p

import (
	a "example.com/m/internal/testutil"
	b "example.com/m/internal/testutil"
)

func TestA(t *testing.T) { a.Covers(t, "AA-1/98"); b.Covers(t, "AA-1/99") }
