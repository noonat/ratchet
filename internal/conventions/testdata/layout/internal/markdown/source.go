package markdown

// Kind identifies a block.
type Kind int

// The kinds of block.
const (
	KindText Kind = iota
	KindHeading
)

type Block struct {
	// Start and End describe a byte range.
	Start int
	End int
	Range
}

type Range struct{}

type Parser interface {
	Parse() Block
}

func wrap() {
	var items []int
	_ = append(items,
		1)
	_ = append(
		items,
		2,
	)
	_ = append([]func(){}, func() {
		wrap()
	})
}
