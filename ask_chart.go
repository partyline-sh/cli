package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	xansi "github.com/charmbracelet/x/ansi"
)

func panelNumber(v float64) string    { return strconv.FormatFloat(v, 'g', 4, 64) }
func panelFit(s string, w int) string { return xansi.Truncate(s, max(1, w), "…") }
func panelPad(s string, w int) string {
	s = panelFit(s, w)
	return s + strings.Repeat(" ", max(0, w-xansi.StringWidth(s)))
}

func chartLines(c panelChart, w int) []string {
	out := []string{panelFit(c.Title, w)}
	lo, hi := c.Series[0].Values[0], c.Series[0].Values[0]
	for _, s := range c.Series {
		for _, v := range s.Values {
			lo = min(lo, v)
			hi = math.Max(hi, v)
		}
	}
	if c.Type == "bar" {
		lo = min(lo, 0)
		hi = math.Max(hi, 0)
	}
	scale := math.Max(math.Abs(lo), math.Abs(hi))
	// Normalize before subtraction so even opposite float64 extremes fit.
	position := func(v float64, size int) int {
		if scale == 0 || lo == hi {
			return size / 2
		}
		return int(math.Round((v/scale - lo/scale) / (hi/scale - lo/scale) * float64(size)))
	}
	for _, s := range c.Series {
		out = append(out, panelFit(s.Name, w))
		if c.Type == "bar" {
			labelWidth := max(1, min(w/3, 18))
			numberWidth := 1
			for _, v := range s.Values {
				numberWidth = max(numberWidth, len(panelNumber(v)))
			}
			plot := max(1, w-labelWidth-numberWidth-2)
			zero := position(0, plot-1)
			for i, v := range s.Values {
				x := position(v, plot-1)
				row := []rune(strings.Repeat(" ", plot))
				row[zero] = '│'
				for j := min(zero, x); j <= max(zero, x); j++ {
					if j != zero || v != 0 {
						row[j] = '█'
					}
				}
				out = append(out, panelFit(fmt.Sprintf("%s %s %*s", panelPad(c.Labels[i], labelWidth), string(row), numberWidth, panelNumber(v)), w))
			}
			continue
		}
		axis := max(len(panelNumber(lo)), len(panelNumber(hi)))
		cols := max(1, w-axis-2)
		const rows = 4
		cells := make([]rune, rows*cols)
		dot := func(x, y int) {
			bits := [2][4]rune{{1, 2, 4, 64}, {8, 16, 32, 128}}
			cells[(y/4)*cols+x/2] |= bits[x%2][y%4]
		}
		lastX, lastY := 0, 0
		for i, v := range s.Values {
			x := i * (2*cols - 1) / max(1, len(s.Values)-1)
			y := rows*4 - 1 - position(v, rows*4-1)
			if i == 0 {
				dot(x, y)
			} else {
				steps := max(max(x-lastX, int(math.Abs(float64(y-lastY)))), 1)
				for j := 1; j <= steps; j++ {
					dot(lastX+(x-lastX)*j/steps, lastY+(y-lastY)*j/steps)
				}
			}
			lastX, lastY = x, y
		}
		for r := 0; r < rows; r++ {
			label := ""
			if r == 0 {
				label = panelNumber(hi)
			} else if r == rows-1 {
				label = panelNumber(lo)
			}
			glyphs := cells[r*cols : (r+1)*cols]
			for i := range glyphs {
				glyphs[i] += 0x2800
			}
			out = append(out, panelFit(fmt.Sprintf("%*s │%s", axis, label, string(glyphs)), w))
		}
		first := panelFit(c.Labels[0], max(1, cols/2))
		labels := first
		if len(c.Labels) > 1 {
			last := panelFit(c.Labels[len(c.Labels)-1], max(1, cols/2))
			labels += strings.Repeat(" ", max(1, cols-xansi.StringWidth(first)-xansi.StringWidth(last))) + last
		}
		out = append(out, panelFit(strings.Repeat(" ", axis+2)+labels, w))
	}
	return out
}
