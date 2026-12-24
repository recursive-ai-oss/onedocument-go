// Package dmlpicture reads the pictures of a DrawingML group or canvas in a
// word-processing drawing (ECMA-376 Part 1, 20.1.7.5 and 20.4).
package dmlpicture

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

const (
	nsA = "http://schemas.openxmlformats.org/drawingml/2006/main"
	nsW = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
)

// Picture is one picture of a group.
type Picture struct {
	// Blip is the a:blip element.
	Blip markup.Node
	// Width and Height are the size shown, in EMU, after the scales of the
	// groups around it; 0 where the file states none.
	Width, Height int64
	// Description is the alternative text of the picture's own properties.
	Description string
	// Crop is what is cut off the left, top, right and bottom, in thousandths
	// of a percent.
	Crop [4]int
}

// Content is what a group or canvas holds besides text boxes.
type Content struct {
	// Grouped reports a drawing that is a group or a canvas. The rest is set
	// only then.
	Grouped  bool
	Pictures []Picture
	// Others reports a shape or frame that holds neither a picture nor text.
	Others bool
}

var consumer = markup.Consumer{Understands: func(ns string) bool {
	return strings.HasPrefix(ns, "http://schemas.openxmlformats.org/") || strings.HasPrefix(ns, "http://purl.oclc.org/ooxml/") ||
		strings.HasPrefix(ns, "http://schemas.microsoft.com/office/") || strings.HasPrefix(ns, "urn:schemas-microsoft-com:")
}}

type frame struct {
	node markup.Node
	// x and y are what one unit of the enclosing group's coordinates is shown
	// as.
	x, y    float64
	grouped bool
}

// Read reads a w:drawing, wp:inline or wp:anchor, in document order. The
// content of text boxes is not entered.
func Read(n markup.Node) Content {
	var (
		c      Content
		extent [2]float64
		stack  []frame
	)
	push := func(f frame) {
		from := len(stack)
		for e := range consumer.Children(f.node) {
			g := f
			g.node = e
			stack = append(stack, g)
		}
		slices.Reverse(stack[from:])
	}
	push(frame{node: n, x: 1, y: 1})
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		e := f.node
		switch e.LocalName() {
		case "inline", "anchor", "graphic", "graphicData":
			push(f)
		case "extent":
			extent[0], extent[1] = number(e, "cx"), number(e, "cy")
		case "wpc":
			c.Grouped, f.grouped = true, true
			push(f)
		case "wgp", "grpSp":
			c.Grouped = true
			xfrm := child(child(e, "grpSpPr"), "xfrm")
			inner := child(xfrm, "chExt")
			w, h := number(child(xfrm, "ext"), "cx"), number(child(xfrm, "ext"), "cy")
			if f.grouped {
				w, h = float64(w*f.x), float64(h*f.y)
			} else if extent[0] > 0 && extent[1] > 0 {
				w, h = extent[0], extent[1] // the size the outermost group is shown at
			}
			if cw := number(inner, "cx"); cw > 0 && w > 0 {
				f.x = w / cw
			}
			if ch := number(inner, "cy"); ch > 0 && h > 0 {
				f.y = h / ch
			}
			f.grouped = true
			push(f)
		case "pic", "wsp", "sp", "cxnSp":
			if !f.grouped {
				continue
			}
			blip, properties, text := parts(e)
			if blip.IsZero() {
				c.Others = c.Others || !text
				continue
			}
			p := Picture{Blip: blip}
			ext := child(child(child(e, "spPr"), "xfrm"), "ext")
			p.Width, p.Height = emu(float64(number(ext, "cx")*f.x)), emu(float64(number(ext, "cy")*f.y))
			p.Description, _ = properties.Attr("", "descr")
			if rect := child(blip.Parent(), "srcRect"); !rect.IsZero() {
				for i, side := range [4]string{"l", "t", "r", "b"} {
					p.Crop[i] = int(max(-100_000, min(number(rect, side), 100_000)))
				}
			}
			c.Pictures = append(c.Pictures, p)
		case "graphicFrame", "contentPart":
			c.Others = c.Others || f.grouped
		}
	}
	return c
}

// parts finds in a shape its picture, its non-visual properties and whether it
// has text of its own.
func parts(shape markup.Node) (blip, properties markup.Node, text bool) {
	stack := []markup.Node{shape}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch {
		case n.Is(nsW, "txbxContent"):
			text = true
			continue
		case n.LocalName() == "txBody":
			text = true
			continue
		case n.Is(nsA, "blip") && blip.IsZero():
			blip = n
			continue
		case n.LocalName() == "cNvPr" && properties.IsZero():
			properties = n
		}
		from := len(stack)
		for e := range consumer.Children(n) {
			stack = append(stack, e)
		}
		slices.Reverse(stack[from:])
	}
	return blip, properties, text
}

func child(n markup.Node, local string) markup.Node {
	if n.IsZero() {
		return n
	}
	for e := range consumer.Children(n) {
		if e.LocalName() == local {
			return e
		}
	}
	return markup.Node{}
}

// number is an integer attribute, 0 if there is none that can be a length or
// a share.
func number(n markup.Node, name string) float64 {
	if n.IsZero() {
		return 0
	}
	v, _ := n.Attr("", name)
	x, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || x <= -1<<40 || x >= 1<<40 {
		return 0
	}
	return float64(x)
}

func emu(v float64) int64 {
	if v = math.Round(v); !(v > 0 && v < 1<<36) {
		return 0
	}
	return int64(v)
}
