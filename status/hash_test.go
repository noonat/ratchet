package status_test

import (
	"os"
	"testing"

	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/status"
)

func read(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// The files of testdata are the canonical JSON of plan.md, written by hand from
// STA-9. The pinned hashes are those of the two files, as this prints them:
//
//	sha256sum status/testdata/contract.json status/testdata/text.json
func TestTheHashesOfAFixedPlan(t *testing.T) {
	t.Parallel()
	const (
		contractHash = "h1-a142a1de5fb591f51b82ce868d9ad0fb981685ceee1af5ac961f56fcbdd38891"
		textHash     = "h1-2c28ed8f19cb64370bf434fbb237c89a3919c3062e8e847e5fe5ce948e90dda6"
	)

	p := plan.Parse([]byte(read(t, "plan.md")))
	contract, text, err := status.Forms(p)
	if err != nil {
		t.Fatal(err)
	}
	if want := read(t, "contract.json"); string(contract) != want {
		t.Errorf("the contract is\n%s\nwant\n%s", contract, want)
	}
	if want := read(t, "text.json"); string(text) != want {
		t.Errorf("the text is\n%s\nwant\n%s", text, want)
	}
	hashes, err := status.Hash(p)
	if err != nil || hashes != (status.Hashes{Contract: contractHash, Text: textHash}) {
		t.Errorf("%+v, %v", hashes, err)
	}
}
