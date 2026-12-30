package errors_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/errors"
)

// topFrame returns the function of the first frame of the first stack that %+v
// prints.
func topFrame(t *testing.T, err error) string {
	t.Helper()
	printed := fmt.Sprintf("%+v", err)
	_, after, found := strings.Cut(printed, "-- stack trace:\n  | ")
	if !found {
		t.Fatalf("no stack in:\n%s", printed)
	}
	frame, _, _ := strings.Cut(after, "\n")
	return frame
}

const herePrefix = "github.com/noonat/ratchet/internal/errors_test."

func readMissing(t *testing.T) error {
	t.Helper()
	_, err := os.ReadFile(filepath.Join(t.TempDir(), "missing"))
	return err
}

func wrapIt(err error) error { return errors.Wrap(err, "reading the plan") }

func wrapfIt(err error) error { return errors.Wrapf(err, "reading plan %d", 7) }

func newOne() error { return errors.New("no plan") }

func addContext(err error) error { return errors.WithMessage(err, "listing") }

func TestEachStackStartsInTheCaller(t *testing.T) {
	t.Parallel()

	cause := readMissing(t)
	tests := []struct {
		name    string
		err     error
		top     string
		message string
	}{
		{
			name:    "Wrap",
			err:     wrapIt(cause),
			top:     "wrapIt",
			message: "reading the plan: " + cause.Error(),
		},
		{
			name:    "Wrapf",
			err:     wrapfIt(cause),
			top:     "wrapfIt",
			message: "reading plan 7: " + cause.Error(),
		},
		{
			name:    "New",
			err:     newOne(),
			top:     "newOne",
			message: "no plan",
		},
		// Context added later moves neither the stack nor its top.
		{
			name:    "WithMessage",
			err:     addContext(wrapIt(cause)),
			top:     "wrapIt",
			message: "listing: reading the plan: " + cause.Error(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := topFrame(t, tt.err); got != herePrefix+tt.top {
				t.Errorf("the stack starts at %s, want %s", got, herePrefix+tt.top)
			}
			if got := tt.err.Error(); got != tt.message {
				t.Errorf("message %q, want %q", got, tt.message)
			}
			if stacks := strings.Count(fmt.Sprintf("%+v", tt.err), "-- stack trace:"); stacks != 1 {
				t.Errorf("%d stacks, want 1", stacks)
			}
		})
	}
}

// A plan's title or path can hold the characters that the module uses to mark
// redactions.
func TestTextComesThroughUnchanged(t *testing.T) {
	t.Parallel()

	const text = "plans/‹draft›.md"
	cause := &fs.PathError{Op: "open", Path: text, Err: fs.ErrNotExist}
	for _, tt := range []struct {
		name string
		err  error
		want string
	}{
		{
			name: "New",
			err:  errors.New(text),
			want: text,
		},
		{
			name: "Wrap",
			err:  errors.Wrap(cause, text),
			want: text + ": open " + text + ": file does not exist",
		},
		{
			name: "Wrapf",
			err:  errors.Wrapf(cause, "%s", text),
			want: text + ": open " + text + ": file does not exist",
		},
		{
			name: "WithMessage",
			err:  errors.WithMessage(errors.New(text), text),
			want: text + ": " + text,
		},
	} {
		if got := tt.err.Error(); got != tt.want {
			t.Errorf("%s: message %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestWrappingNilGivesNil(t *testing.T) {
	t.Parallel()

	for name, err := range map[string]error{
		"Wrap":        errors.Wrap(nil, "context"),
		"Wrapf":       errors.Wrapf(nil, "context %d", 1),
		"WithMessage": errors.WithMessage(nil, "context"),
	} {
		if err != nil {
			t.Errorf("%s(nil) = %v, want nil", name, err)
		}
	}
}

func TestIsAndAs(t *testing.T) {
	t.Parallel()

	wrapped := errors.WithMessage(errors.Wrap(readMissing(t), "reading"), "listing")
	if !errors.Is(wrapped, fs.ErrNotExist) {
		t.Errorf("Is did not find fs.ErrNotExist in %v", wrapped)
	}
	var pathErr *fs.PathError
	if !errors.As(wrapped, &pathErr) || pathErr.Op != "open" {
		t.Errorf("As did not find the path error in %v", wrapped)
	}
	// Two errors made apart are not one error, whatever their text says.
	if errors.Is(errors.New("same"), errors.New("same")) {
		t.Error("Is matched two distinct errors")
	}
}
