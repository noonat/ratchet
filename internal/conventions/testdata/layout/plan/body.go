package plan

const stepName = "step"

const stepInfo = "ratchet"

type rule struct {
	name string
	read func() bool
}

var _ = []rule{
	{name: "multiline function", read: func() bool {
		return true
	}},
	{name: "compact sibling"},
}

var _ = []rule{
	{
		name: "multiline function",
		read: func() bool {
			return true
		},
	},
	{
		name: "expanded sibling",
	},
}

var _ = []int{
	1, 2,
	3,
}

var _ = []int{1, 2, 3}

var _ = []int{
	1,
	2,
	3,
}
