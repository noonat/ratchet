package plan_test

import (
	"testing"

	"github.com/noonat/ratchet/plan"
)

// What the ready hashes read is asked of a plan only when all of it could be
// read.
func TestAFileThatCannotBeReadHasNothingToHash(t *testing.T) {
	t.Parallel()

	for name, content := range map[string]string{
		"a document": "# Notes\n",
		"an error":   "---\nratchet: 1\nplan: nope\n---\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got, err := plan.Parse([]byte(content)).Hashed(); err == nil || got != nil {
				t.Errorf("%+v, %v", got, err)
			}
		})
	}
}
