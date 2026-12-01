package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// canvas is a grid of cells for the Map graph: text, boxes, and wires whose
// crossings and corners join into box-drawing characters.
type canvas struct {
	width  int
	rows   [][]canvasCell
	styles []lipgloss.Style // style ids index this; 0 is unstyled
}

type canvasCell struct {
	r     rune
	wire  uint8 // wireUp|wireDown|wireLeft|wireRight when the cell is a wire
	style int
}

const (
	wireUp = 1 << iota
	wireDown
	wireLeft
	wireRight
)

var wireRunes = map[uint8]rune{
	wireLeft: '─', wireRight: '─', wireLeft | wireRight: '─',
	wireUp: '│', wireDown: '│', wireUp | wireDown: '│',
	wireDown | wireRight: '╭', wireDown | wireLeft: '╮', wireUp | wireRight: '╰', wireUp | wireLeft: '╯',
	wireUp | wireDown | wireRight: '├', wireUp | wireDown | wireLeft: '┤',
	wireLeft | wireRight | wireDown: '┬', wireLeft | wireRight | wireUp: '┴',
	wireUp | wireDown | wireLeft | wireRight: '┼',
}

func newCanvas(width int) *canvas {
	return &canvas{width: width, styles: []lipgloss.Style{lipgloss.NewStyle()}}
}

// style registers st and returns its id for the drawing calls.
func (c *canvas) style(st lipgloss.Style) int {
	c.styles = append(c.styles, st)
	return len(c.styles) - 1
}

func (c *canvas) at(x, y int) *canvasCell {
	if x < 0 || y < 0 || x >= c.width {
		return nil
	}
	for len(c.rows) <= y {
		row := make([]canvasCell, c.width)
		for i := range row {
			row[i].r = ' '
		}
		c.rows = append(c.rows, row)
	}
	return &c.rows[y][x]
}

// text writes s at x, y, cut at max cells when max > 0. s must be plain
// text of one-cell runes.
func (c *canvas) text(x, y int, s string, max, style int) {
	if max > 0 && ansi.StringWidth(s) > max {
		s = ansi.Truncate(s, max, "…")
	}
	for _, r := range s {
		if cell := c.at(x, y); cell != nil {
			*cell = canvasCell{r: r, style: style}
		}
		x++
	}
}

// hline draws a wire from x1 to x2 on row y.
func (c *canvas) hline(x1, x2, y, style int) {
	if x1 > x2 {
		x1, x2 = x2, x1
	}
	for x := x1; x <= x2; x++ {
		var m uint8
		if x > x1 {
			m |= wireLeft
		}
		if x < x2 {
			m |= wireRight
		}
		c.wire(x, y, m, style)
	}
}

// vline draws a wire from y1 to y2 in column x.
func (c *canvas) vline(x, y1, y2, style int) {
	if y1 > y2 {
		y1, y2 = y2, y1
	}
	for y := y1; y <= y2; y++ {
		var m uint8
		if y > y1 {
			m |= wireUp
		}
		if y < y2 {
			m |= wireDown
		}
		c.wire(x, y, m, style)
	}
}

func (c *canvas) wire(x, y int, m uint8, style int) {
	cell := c.at(x, y)
	if cell == nil || m == 0 {
		return
	}
	if cell.wire == 0 && cell.r != ' ' {
		return // text and boxes win over wires
	}
	cell.wire |= m
	cell.r = wireRunes[cell.wire]
	cell.style = style
}

// box draws a rounded border; title, when set, sits in the top edge.
func (c *canvas) box(x, y, w, h int, title string, titleStyle, style int) {
	if w < 2 || h < 2 {
		return
	}
	for i := 1; i < w-1; i++ {
		c.text(x+i, y, "─", 0, style)
		c.text(x+i, y+h-1, "─", 0, style)
	}
	for j := 1; j < h-1; j++ {
		c.text(x, y+j, "│", 0, style)
		c.text(x+w-1, y+j, "│", 0, style)
	}
	c.text(x, y, "╭", 0, style)
	c.text(x+w-1, y, "╮", 0, style)
	c.text(x, y+h-1, "╰", 0, style)
	c.text(x+w-1, y+h-1, "╯", 0, style)
	if title != "" {
		c.text(x+2, y, " "+title+" ", w-4, titleStyle)
	}
}

// fill gives every cell from x to x+w on row y the style.
func (c *canvas) restyle(x, y, w, style int) {
	for i := x; i < x+w; i++ {
		if cell := c.at(i, y); cell != nil {
			cell.style = style
		}
	}
}

// lines renders the canvas, styling runs of cells that share a style.
func (c *canvas) lines() []string {
	out := make([]string, len(c.rows))
	var b, run strings.Builder
	for y, row := range c.rows {
		b.Reset()
		end := len(row)
		for end > 0 && row[end-1].r == ' ' && row[end-1].style == 0 {
			end--
		}
		for i := 0; i < end; {
			st := row[i].style
			run.Reset()
			for i < end && row[i].style == st {
				run.WriteRune(row[i].r)
				i++
			}
			if st == 0 {
				b.WriteString(run.String())
			} else {
				b.WriteString(c.styles[st].Render(run.String()))
			}
		}
		out[y] = b.String()
	}
	return out
}
