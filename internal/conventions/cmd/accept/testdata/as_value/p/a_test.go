package p

import (
	"testing"

	"example.com/m/internal/testutil"
)

func TestA(t *testing.T) { f := testutil.Covers; f(t, "AA-1/1") }
