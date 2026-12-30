package markdown

import "github.com/noonat/ratchet/helper"

func sample() {
	type grouped struct{ a, b int }
	_ = []helper.Case{
		{1,
			2},
		{A: 3, B: 4},
		{
			A: 5,
			B: 6,
		},
	}
	_ = []int{1, 2}
	_ = []grouped{}
	_ = map[helper.Case]bool{{1, 2}: true}
	_ = map[string]bool{"required": true, "optional": false}
}
