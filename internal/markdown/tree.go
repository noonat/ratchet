package markdown

import (
	"strconv"

	"go.yaml.in/yaml/v3"
)

// MaxInt is the largest whole number that Tree returns as a number, and
// -MaxInt the smallest. A float64, which is what a JSON number is under RFC
// 8785, holds every whole number between them, and each of them stands for no
// other number (RFC 8785, appendix B).
const MaxInt = 1<<53 - 1

// Tree returns the value as map[string]any, []any, string, int64, bool and nil,
// so that an absent key, an empty list, a text and a mapping stay apart.
//
// A scalar is a bool only when it is written true or false, and an int64 only
// when it is written in plain decimal digits and is within MaxInt. Every other
// scalar is its text. YAML reads 0127 as 87 and True as true, while a command
// written that way runs as it is written (ENG-5).
func (v Value) Tree() (any, *Problem) {
	if v.broken != nil {
		return nil, v.broken
	}
	if v.node == nil {
		return nil, nil
	}
	if p := v.refused(); p != nil {
		return nil, p
	}
	child := func(n *yaml.Node) (any, *Problem) {
		return Value{source: v.source, node: n, name: "an item of " + v.name}.Tree()
	}
	switch v.node.Kind {
	case yaml.MappingNode:
		out := map[string]any{}
		for i := 0; i+1 < len(v.node.Content); i += 2 {
			key, problem := child(v.node.Content[i])
			if problem != nil {
				return nil, problem
			}
			name, ok := key.(string)
			if _, twice := out[name]; !ok || twice {
				return nil, v.problem("has a key that is not text, or a key twice")
			}
			if out[name], problem = child(v.node.Content[i+1]); problem != nil {
				return nil, problem
			}
		}
		return out, nil
	case yaml.SequenceNode:
		out := []any{}
		for _, n := range v.node.Content {
			item, problem := child(n)
			if problem != nil {
				return nil, problem
			}
			out = append(out, item)
		}
		return out, nil
	case yaml.ScalarNode:
		return scalar(v.node), nil
	case yaml.DocumentNode, yaml.AliasNode:
	}
	return nil, v.problem("is not text, a list or a mapping")
}

func scalar(n *yaml.Node) any {
	switch text := n.Value; n.ShortTag() {
	case "!!null":
		return nil
	case "!!bool":
		if text == "true" || text == "false" {
			return text == "true"
		}
	case "!!int":
		i, err := strconv.ParseInt(text, 10, 64)
		if err == nil && strconv.FormatInt(i, 10) == text && i >= -MaxInt && i <= MaxInt {
			return i
		}
	}
	return n.Value
}
