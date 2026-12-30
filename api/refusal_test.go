package api_test

import (
	"encoding/json"
	"testing"

	"github.com/noonat/ratchet/api"
)

func TestErrorDocumentJSON(t *testing.T) {
	t.Parallel()

	zero := 0
	tests := []struct {
		name    string
		refusal api.Refusal
		want    string
	}{
		{
			name:    "no optional field",
			refusal: api.Refusal{Code: api.CodeUsage, Message: "m"},
			want:    `{"error":{"code":"usage","message":"m"}}`,
		},
		{
			name: "every field",
			refusal: api.Refusal{
				Code:    "open-todos",
				Message: "m",
				Fix:     []string{"one", "two"},
				Items: []api.Item{{
					ID:    "i",
					Title: "t",
					Path:  "p",
					Count: &zero,
				}, {}},
				Path:   "plan.md",
				Line:   12,
				Change: "c",
			},
			want: `{"error":{"code":"open-todos","message":"m","fix":["one","two"],` +
				`"items":[{"id":"i","title":"t","path":"p","count":0},{}],` +
				`"path":"plan.md","line":12,"change":"c"}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := json.Marshal(api.ErrorDocument{Error: &tt.refusal})
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

func TestRefusalIsAnErrorWhoseTextIsTheMessage(t *testing.T) {
	t.Parallel()

	var err error = &api.Refusal{Code: api.CodeUsage, Message: "unknown command", Fix: []string{"ratchet --help"}}
	if got := err.Error(); got != "unknown command" {
		t.Errorf("Error() = %q, want the message alone", got)
	}
}
