package markdown

import (
	"bytes"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/util"
)

// InlineKind is the kind of an inline node.
type InlineKind int

const (
	InlineKindText InlineKind = iota + 1
	InlineKindSoftBreak
	InlineKindHardBreak
	InlineKindEmphasis
	InlineKindStrong
	InlineKindStrikethrough
	InlineKindCodeSpan
	InlineKindLink
	InlineKindImage
	InlineKindHTML
)

// Inline is a node of a block's text, with its escapes and entities resolved.
type Inline struct {
	// Kind identifies the Markdown construct represented by the node.
	Kind InlineKind
	// Start is where the node starts, which for a text node is its first byte
	// and for any other its opening marker.
	Start int
	// Text is the text of a text node or a code span, and the source of inline
	// HTML.
	Text string
	// Target is the destination of a link or image. A reference link uses the
	// destination from its definition.
	Target string
	// Title is the optional title of a link or image. A reference link uses
	// the title from its definition.
	Title string
	// Children are the nodes inside emphasis, strong, strikethrough and a
	// link, and an image's description.
	Children []Inline
}

// inline returns the nodes of a block's text. Neighboring text is one node.
func (c converter) inline(parent ast.Node) []Inline {
	var out []Inline
	add := func(n Inline) {
		if n.Kind != InlineKindText {
			out = append(out, n)
			return
		}
		if n.Text == "" {
			return
		}
		if last := len(out) - 1; last >= 0 && out[last].Kind == InlineKindText {
			out[last].Text += n.Text
			return
		}
		out = append(out, n)
	}
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		switch v := n.(type) {
		case *ast.Text:
			// The raw text of a code span is read below.
			add(Inline{Kind: InlineKindText, Start: c.offset(v.Segment.Start), Text: resolve(c.value(v.Segment))})
			// goldmark marks the text before a break.
			switch {
			case v.HardLineBreak() && c.hardBreak(v.Segment.Stop):
				add(Inline{Kind: InlineKindHardBreak, Start: c.offset(v.Segment.Stop)})
			case v.SoftLineBreak() || v.HardLineBreak():
				add(Inline{Kind: InlineKindSoftBreak, Start: c.offset(v.Segment.Stop)})
			}
		case *ast.CodeSpan:
			var code strings.Builder
			for part := v.FirstChild(); part != nil; part = part.NextSibling() {
				if t, ok := part.(*ast.Text); ok {
					code.WriteString(c.value(t.Segment))
				}
			}
			add(Inline{Kind: InlineKindCodeSpan, Start: c.offset(v.Pos()), Text: strings.ReplaceAll(code.String(), "\n", " ")})
		case *ast.Emphasis:
			kind := InlineKindEmphasis
			if v.Level == 2 {
				kind = InlineKindStrong
			}
			add(Inline{Kind: kind, Start: c.offset(v.Pos()), Children: c.inline(v)})
		case *extast.Strikethrough:
			add(Inline{Kind: InlineKindStrikethrough, Start: c.offset(v.Pos()), Children: c.inline(v)})
		case *ast.Link:
			add(Inline{
				Kind: InlineKindLink, Start: c.offset(v.Pos()), Children: c.inline(v),
				Target: resolve(string(v.Destination)), Title: resolve(string(v.Title)),
			})
		case *ast.Image:
			add(Inline{
				Kind: InlineKindImage, Start: c.offset(v.Pos()), Children: c.inline(v),
				Target: resolve(string(v.Destination)), Title: resolve(string(v.Title)),
			})
		case *ast.AutoLink:
			// An autolink holds no escapes or entities.
			label := string(v.Label(c.body))
			target := label
			if v.AutoLinkType == ast.AutoLinkEmail {
				target = "mailto:" + label
			}
			start := c.offset(v.Pos())
			add(Inline{
				Kind: InlineKindLink, Start: start, Target: target,
				Children: []Inline{{Kind: InlineKindText, Start: start + 1, Text: label}},
			})
		case *ast.RawHTML:
			var source strings.Builder
			for i := range v.Segments.Len() {
				source.WriteString(c.value(v.Segments.At(i)))
			}
			add(Inline{Kind: InlineKindHTML, Start: c.offset(v.Pos()), Text: source.String()})
		}
	}
	return out
}

// hardBreak reports whether the line that holds the offset ends in a hard
// break as written. A tab at the end of a line that is only markers is two
// spaces in the expanded body, which goldmark reads as one.
func (c converter) hardBreak(offset int) bool {
	end, _ := c.tabs.before(c.lineEnd(offset))
	line := c.plain[:end]
	return bytes.HasSuffix(line, []byte("  ")) || bytes.HasSuffix(line, []byte(`\`))
}

// resolve replaces the backslash escapes and entity references of CommonMark in
// one pass, so that an escaped & does not start a reference.
func resolve(s string) string {
	if !strings.ContainsAny(s, `\&`) {
		return s
	}
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && i+1 < len(s) && util.IsPunct(s[i+1]):
			i++
			out.WriteByte(s[i])
		case s[i] == '&':
			if value, length := reference(s[i:]); length > 0 {
				out.WriteString(value)
				i += length - 1
				continue
			}
			out.WriteByte('&')
		default:
			out.WriteByte(s[i])
		}
	}
	return out.String()
}

// reference returns the text of the entity or character reference that starts
// s, and the reference's length, which is 0 when s starts with none.
func reference(s string) (string, int) {
	end := strings.IndexByte(s, ';')
	if end < 0 {
		return "", 0
	}
	name := s[1:end]
	digits, number := strings.CutPrefix(name, "#")
	if !number {
		entity, ok := util.LookUpHTML5EntityByName(name)
		if !ok {
			return "", 0
		}
		return string(entity.Characters), end + 1
	}
	base, most := 10, 7
	if digits != "" && (digits[0] == 'x' || digits[0] == 'X') {
		digits, base, most = digits[1:], 16, 6
	}
	code, err := strconv.ParseUint(digits, base, 32)
	if err != nil || len(digits) > most {
		return "", 0
	}
	// CommonMark gives the replacement character for zero and for a number
	// that is no code point.
	if code == 0 || code > utf8.MaxRune {
		return string(utf8.RuneError), end + 1
	}
	return string(rune(code)), end + 1
}
