package scrobblecard

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"pymouse/pymouse/assets"

	"github.com/fogleman/gg"
)

var (
	svgPathAttrRegex = regexp.MustCompile(`d="([^"]+)"`)
	svgTokenRegex    = regexp.MustCompile(`[MmLlCcZz]|[-+]?(?:\d*\.\d+|\d+)`)
)

// drawSVGPath renders an embedded single-path SVG (such as supernova.svg)
// into dc, scaled to fit targetH while preserving aspect ratio and anchored
// at (rightX, bottomY).
func drawSVGPath(dc *gg.Context, assetPath string, viewBoxW, viewBoxH, rightX, bottomY, targetH float64) {
	raw, err := assets.ReadFile(assetPath)
	if err != nil {
		return
	}
	m := svgPathAttrRegex.FindSubmatch(raw)
	if len(m) < 2 {
		return
	}

	tokens := svgTokenRegex.FindAllString(string(m[1]), -1)
	if len(tokens) == 0 {
		return
	}

	// Compute tight bounding box of all coordinates so we align the visible
	// artwork rather than empty viewBox padding.
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)

	type cmd struct {
		op   byte
		vals []float64
	}
	var cmds []cmd

	i := 0
	var curOp byte
	for i < len(tokens) {
		tok := tokens[i]
		if len(tok) == 1 && strings.ContainsAny(tok, "MmLlCcZz") {
			curOp = tok[0]
			i++
			if curOp == 'Z' || curOp == 'z' {
				cmds = append(cmds, cmd{op: curOp})
				continue
			}
		}

		need := 2
		if curOp == 'C' || curOp == 'c' {
			need = 6
		}
		if i+need > len(tokens) {
			break
		}
		vals := make([]float64, need)
		ok := true
		for j := 0; j < need; j++ {
			v, perr := strconv.ParseFloat(tokens[i+j], 64)
			if perr != nil {
				ok = false
				break
			}
			vals[j] = v
		}
		if !ok {
			break
		}
		for j := 0; j < need; j += 2 {
			if vals[j] < minX {
				minX = vals[j]
			}
			if vals[j] > maxX {
				maxX = vals[j]
			}
			if vals[j+1] < minY {
				minY = vals[j+1]
			}
			if vals[j+1] > maxY {
				maxY = vals[j+1]
			}
		}
		cmds = append(cmds, cmd{op: curOp, vals: vals})
		i += need
	}

	if len(cmds) == 0 || math.IsInf(minX, 1) {
		return
	}

	artH := maxY - minY
	if artH <= 0 {
		artH = viewBoxH
	}
	scale := targetH / artH
	artW := (maxX - minX) * scale
	if artW <= 0 {
		artW = viewBoxW * scale
	}

	ox := rightX - artW - minX*scale
	oy := bottomY - targetH - minY*scale

	dc.Push()
	dc.SetFillRule(gg.FillRuleEvenOdd)
	for _, c := range cmds {
		switch c.op {
		case 'M':
			dc.MoveTo(ox+c.vals[0]*scale, oy+c.vals[1]*scale)
		case 'L':
			dc.LineTo(ox+c.vals[0]*scale, oy+c.vals[1]*scale)
		case 'C':
			dc.CubicTo(
				ox+c.vals[0]*scale, oy+c.vals[1]*scale,
				ox+c.vals[2]*scale, oy+c.vals[3]*scale,
				ox+c.vals[4]*scale, oy+c.vals[5]*scale,
			)
		case 'Z', 'z':
			dc.ClosePath()
		}
	}
	dc.Fill()
	dc.Pop()
}
