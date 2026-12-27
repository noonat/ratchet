package p

import (
	"testing"

	"example.com/m/internal/testutil"
)

const id = "AA-1/1"

func TestA(t *testing.T) { testutil.Covers(t, id) }
