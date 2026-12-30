package status

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/noonat/ratchet/internal/markdown"
	"github.com/noonat/ratchet/internal/nfc"
	"github.com/noonat/ratchet/plan"
)

// The names that the canonical form of the text gives an alignment.
var alignments = map[markdown.Align]string{
	markdown.AlignNone: "none", markdown.AlignLeft: "left",
	markdown.AlignCenter: "center", markdown.AlignRight: "right",
}

// lineBreak is a line ending with the blanks around it, which in an inline HTML
// tag is where rewrapping a paragraph puts one.
var lineBreak = regexp.MustCompile(`[ \t]*\n[ \t]*`)

// textForm is the canonical form of a plan's text: a flat list of its blocks
// in the order they start, each the parsed tree and not the source.
func textForm(h *plan.Hashed) map[string]any {
	blocks := []any{}
	var add func(b *markdown.Block)
	add = func(b *markdown.Block) {
		entry := map[string]any{"depth": int64(b.Depth)}
		emit := func(kind string) {
			entry["kind"] = kind
			blocks = append(blocks, entry)
		}
		// A definition renders as nothing, so one before an item's first
		// paragraph leaves that paragraph the item's own text.
		children := slices.DeleteFunc(slices.Clone(b.Children), func(c *markdown.Block) bool {
			return c.Kind == markdown.KindLinkDefinition
		})
		switch b.Kind {
		case markdown.KindHeading:
			entry["level"], entry["inline"] = int64(b.Level), inline(b.Inline)
			emit("heading")
		case markdown.KindParagraph:
			entry["inline"] = inline(b.Inline)
			emit("paragraph")
		case markdown.KindList:
			entry["ordered"] = b.Ordered
			if b.Ordered {
				entry["start"] = int64(b.First)
			}
			emit("list")
		case markdown.KindItem:
			text, todo := h.Todos[b]
			// The first paragraph is the item's own text, and has no entry.
			if len(children) > 0 && children[0].Kind == markdown.KindParagraph {
				if !todo {
					text = children[0].Inline
				}
				children = children[1:]
			}
			entry["todo"], entry["inline"] = todo, inline(text)
			emit("item")
		case markdown.KindQuote:
			emit("quote")
		case markdown.KindBreak:
			emit("break")
		case markdown.KindHTML:
			entry["source"] = b.Content()
			emit("html")
		case markdown.KindTable:
			entry["align"], entry["rows"] = table(b)
			emit("table")
		case markdown.KindFencedCode, markdown.KindIndentedCode:
			// A fence meant as a step block and spelled otherwise is code here.
			if step, found := h.StepBlocks[b]; found && b.Info == "ratchet" {
				entry["value"] = step.Value
				if step.Unreadable {
					entry["value"] = unreadable(step.Lines())
				}
				emit("step")
			} else {
				entry["info"], entry["text"] = strings.Join(strings.Fields(b.Info), " "), plan.CodeLines(b)
				emit("code")
			}
		// A definition is no child that gets here, and a row and a cell are
		// read with their table.
		case markdown.KindLinkDefinition, markdown.KindRow, markdown.KindCell:
		}
		for _, child := range children {
			add(child)
		}
	}
	for _, b := range h.Body {
		add(b)
	}
	return map[string]any{"blocks": blocks}
}

func table(b *markdown.Block) (align, rows []any) {
	align, rows = []any{}, []any{}
	for _, a := range b.Align {
		align = append(align, alignments[a])
	}
	for _, row := range b.Children {
		cells := []any{}
		for _, cell := range row.Children {
			cells = append(cells, inline(cell.Inline))
		}
		if rest := excess(row.Excess); rest != "" {
			cells = append(cells, rest)
		}
		rows = append(rows, cells)
	}
	return align, rows
}

// excess is the entry for the cells of a row that the table has no column for.
// It is their source text, so that no edit of it goes unseen, with the blanks
// that realigning a table adds and removes taken out, and the empty cells at
// the end, of which a formatter can add one.
func excess(cells []string) string {
	trimmed := make([]string, len(cells))
	for i, cell := range cells {
		trimmed[i] = strings.TrimSpace(clean(cell))
	}
	for len(trimmed) > 0 && trimmed[len(trimmed)-1] == "" {
		trimmed = trimmed[:len(trimmed)-1]
	}
	return strings.Join(trimmed, "|")
}

// inline is the list of nodes of a block's text, with no space at either end.
func inline(nodes []markdown.Inline) []any {
	list := nodeList(nodes)
	// trim drops a space of the text node at index i, and the node with it when
	// nothing is left.
	trim := func(i int, cut func(string, string) string) {
		if i < 0 || i >= len(list) {
			return
		}
		node, ok := list[i].(map[string]any)
		if !ok || node["kind"] != "text" {
			return
		}
		text, _ := node["text"].(string)
		if text = cut(text, " "); text != "" {
			node["text"] = text
			return
		}
		list = append(list[:i], list[i+1:]...)
	}
	trim(0, strings.TrimPrefix)
	trim(len(list)-1, strings.TrimSuffix)
	return list
}

// nodeList converts nodes. Neighboring text and line breaks are one text node.
func nodeList(nodes []markdown.Inline) []any {
	out := []any{}
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			out = append(out, map[string]any{"kind": "text", "text": clean(text.String())})
			text.Reset()
		}
	}
	add := func(node map[string]any) {
		flush()
		out = append(out, node)
	}
	for _, n := range nodes {
		switch n.Kind {
		case markdown.InlineKindText:
			text.WriteString(n.Text)
		case markdown.InlineKindSoftBreak, markdown.InlineKindHardBreak:
			text.WriteByte(' ')
		case markdown.InlineKindEmphasis:
			add(map[string]any{"kind": "emphasis", "children": nodeList(n.Children)})
		case markdown.InlineKindStrong:
			add(map[string]any{"kind": "strong", "children": nodeList(n.Children)})
		case markdown.InlineKindStrikethrough:
			add(map[string]any{"kind": "strikethrough", "children": nodeList(n.Children)})
		case markdown.InlineKindCodeSpan:
			add(map[string]any{"kind": "code", "text": clean(n.Text)})
		case markdown.InlineKindLink:
			add(map[string]any{"kind": "link", "target": n.Target, "title": clean(n.Title), "children": nodeList(n.Children)})
		case markdown.InlineKindImage:
			add(map[string]any{"kind": "image", "target": n.Target, "title": clean(n.Title), "alt": clean(plan.Render(n.Children))})
		case markdown.InlineKindHTML:
			add(map[string]any{"kind": "html", "source": lineBreak.ReplaceAllString(n.Text, " ")})
		}
	}
	flush()
	return out
}

// clean puts a string in NFC, with each run of white space as one space.
func clean(s string) string {
	s = nfc.String(s)
	var out strings.Builder
	space := false
	for _, r := range s {
		if !unicode.Is(unicode.White_Space, r) {
			out.WriteRune(r)
			space = false
		} else if !space {
			out.WriteByte(' ')
			space = true
		}
	}
	return out.String()
}
