package markdown_test

import (
	"reflect"
	"testing"

	"github.com/noonat/ratchet/internal/markdown"
)

func yamlTree(content string) (any, *markdown.Problem) {
	value, _ := markdown.ParseYAML(content, 1, "the block")
	return value.Tree()
}

func TestTree(t *testing.T) {
	t.Parallel()

	for content, want := range map[string]any{
		"":            nil,
		"# a comment": nil,
		"~":           nil,
		"[]":          []any{},
		"{}":          map[string]any{},
		"[a, ~, '~', 1, -1, '1', true, TRUE, yes, 1.0]": []any{
			"a", nil, "~", int64(1), int64(-1), "1", true, "TRUE", "yes", "1.0",
		},
		"a: {b: [c]}\nd: e":    map[string]any{"a": map[string]any{"b": []any{"c"}}, "d": "e"},
		"99999999999999999999": "99999999999999999999",
	} {
		t.Run(content, func(t *testing.T) {
			t.Parallel()
			got, problem := yamlTree(content)
			if problem != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%#v, %v, want %#v", got, problem, want)
			}
		})
	}
}

// A value that cannot be returned as it is written is a problem and never an
// empty value.
func TestTreeRefuses(t *testing.T) {
	t.Parallel()

	for name, content := range map[string]string{
		"broken YAML":      "a: [",
		"a second one":     "a\n---\nb",
		"an alias":         "[&a x, *a]",
		"an anchor":        "a: &b c",
		"a tag":            "a: ! b",
		"a tag in a list":  "[!!str 1]",
		"a tag on a key":   "! a: b",
		"a key twice":      "a: 1\na: 2",
		"a key not text":   "1: a",
		"a key that lists": "? [a]\n: b",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got, problem := yamlTree(content); problem == nil || got != nil {
				t.Errorf("%#v, %v", got, problem)
			}
		})
	}
}
