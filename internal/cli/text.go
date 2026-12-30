package cli

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/noonat/ratchet/scope"
)

// safe writes text that came from outside, such as a plan's or a file's name,
// so that it stays on its line and reaches a terminal as text.
func safe(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case scope.Unsafe(r) && r < utf8.RuneSelf:
			fmt.Fprintf(&b, `\x%02x`, r)
		case scope.Unsafe(r):
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
		i += size
	}
	return b.String()
}

// safeLines is safe for a message that has lines and indented ones of its own,
// such as an error's stack.
func safeLines(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		parts := strings.Split(line, "\t")
		for j, part := range parts {
			parts[j] = safe(part)
		}
		lines[i] = strings.Join(parts, "\t")
	}
	return strings.Join(lines, "\n")
}

// safeJSON escapes what the encoder leaves raw in a document's strings, such as
// a delete or a C1 control character. The one line feed ends the document.
func safeJSON(document string) string {
	var b strings.Builder
	for _, r := range document {
		if r != '\n' && scope.Unsafe(r) {
			fmt.Fprintf(&b, `\u%04x`, r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// style is what a terminal adds to a cell.
type style string

const (
	styleNone   style = ""
	styleBold   style = "1"
	styleDim    style = "2"
	styleRed    style = "31"
	styleGreen  style = "32"
	styleYellow style = "33"
)

// cell is one field of a line.
type cell struct {
	text  string
	style style
}

func plain(text string) cell { return cell{text: text} }

// line is one line of text output. Lines of one table have their cells in
// columns at a terminal.
type line struct {
	indent string
	table  string
	cells  []cell
}

// page is the text output of a command, which is the same at a terminal and in
// a pipe but for alignment and color.
type page []line

func (p *page) add(indent string, cells ...cell) { *p = append(*p, line{indent: indent, cells: cells}) }

func (p *page) row(table, indent string, cells ...cell) {
	*p = append(*p, line{indent: indent, table: table, cells: cells})
}

func (p *page) blank() { *p = append(*p, line{}) }

// render writes the page. Every cell goes through safe here, so no view can
// leave it out. In a pipe a line's cells that are not empty are two spaces
// apart.
func (p page) render(terminal, color bool) string {
	widths := map[string][]int{}
	for _, l := range p {
		if !terminal || l.table == "" {
			continue
		}
		for i, c := range l.cells {
			if i == len(widths[l.table]) {
				widths[l.table] = append(widths[l.table], 0)
			}
			widths[l.table][i] = max(widths[l.table][i], utf8.RuneCountInString(safe(c.text)))
		}
	}
	var b strings.Builder
	for _, l := range p {
		cells := l.cells
		for len(cells) > 0 && cells[len(cells)-1].text == "" {
			cells = cells[:len(cells)-1]
		}
		if l.table == "" || !terminal {
			cells = slices.DeleteFunc(slices.Clone(cells), func(c cell) bool { return c.text == "" })
		}
		b.WriteString(l.indent)
		for i, c := range cells {
			if i > 0 {
				b.WriteString("  ")
			}
			text := safe(c.text)
			width := utf8.RuneCountInString(text)
			if color && c.style != styleNone && text != "" {
				text = "\x1b[" + string(c.style) + "m" + text + "\x1b[0m"
			}
			b.WriteString(text)
			if terminal && l.table != "" && i < len(cells)-1 {
				b.WriteString(strings.Repeat(" ", widths[l.table][i]-width))
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}
