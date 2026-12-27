package p

func TestParallel(t *testing.T) { t.Parallel() }

func TestAfterAStatement(u *testing.T) {
	if true {
		u.Parallel()
	}
}

// TestAbove needs the process's folder.
//
// Not parallel: it changes the working directory.
func TestAbove(t *testing.T) {}

func TestInside(t *testing.T) {
	// Not parallel: it sets a variable.
}

func TestNeither(t *testing.T) {}

// TestPlainComment runs alone.
func TestPlainComment(t *testing.T) {}

// Not parallel: 
func TestNoReason(t *testing.T) {}

func TestOnlySubtest(t *testing.T) {
	t.Run("a", func(t *testing.T) { t.Parallel() })
}

func TestOtherParallel(t *testing.T) { other.Parallel() }

// Not parallel: this comment belongs to nothing below.

func TestAfterAStrayComment(t *testing.T) {}

func Test_underscore(t *testing.T) {}

func Test(t *testing.T) {}

func TestUnnamed(*testing.T) {}

func Testimony(t *testing.T) {}

func TestMain(m *testing.M) {}

func TestHelper(t *testing.T, name string) {}

func (s suite) TestMethod(t *testing.T) {}
