package p

import (
	"testing"

	"example.com/m/internal/testutil"
)

func TestA(t *testing.T) { t.Run("a", func(t *testing.T) { testutil.Covers(t, "AA-1/1") }) }

func TestLiveCommandX(t *testing.T) {}
