// Package vmlshape reads what the VML shapes of a word-processing run hold
// (ECMA-376 Part 4, clause 19).
package vmlshape

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

const (
	nsVML    = "urn:schemas-microsoft-com:vml"
	nsOffice = "urn:schemas-microsoft-com:office:office"
	nsMC     = "http://schemas.openxmlformats.org/markup-compatibility/2006"
)

// Picture is the picture of one shape.
type Picture struct {
	// Data is the v:imagedata element.
	Data markup.Node
	// Width and Height are the size shown, in EMU; 0 where the shape states
	// none.
	Width, Height int64
	// Description is the alternative text of the shape, else the title of the
	// picture.
	Description string
	// Floating reports a shape placed on the page rather than set in the line.
	Floating bool
	// Crop is what is cut off the left, top, right and bottom, in thousandths
	// of a percent.
	Crop [4]int
}

// Content is what the shapes of a w:pict or w:object hold besides text boxes.
type Content struct {
	Pictures []Picture
	// Others reports a shape that holds neither a picture nor text.
	Others bool
	// Object reports an embedded object or control, of which the shapes are
	// only the preview.
	Object bool
	// Floating reports a shape placed on the page.
	Floating bool
}

type frame struct {
	node markup.Node
	// Inside a group, lengths without a unit count in its coordinates: these
	// are the EMU in one of them.
	x, y              float64
	grouped, floating bool
}

// Read reads the shapes below n, in document order. The content of text boxes
// is not entered.
func Read(n markup.Node) Content {
	var c Content
	stack := []frame{}
	push := func(f frame) {
		from := len(stack)
		for e := range f.node.Elements() {
			g := f
			g.node = e
			stack = append(stack, g)
		}
		slices.Reverse(stack[from:])
	}
	push(frame{node: n})
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		e := f.node
		switch space, local := markup.Canonical(e.NamespaceURI()), e.LocalName(); {
		case space == nsMC && local == "AlternateContent":
			// One branch counts.
			branch := e.Child(nsMC, "Fallback")
			if branch.IsZero() {
				branch = e.Child(nsMC, "Choice")
			}
			if !branch.IsZero() {
				f.node = branch
				push(f)
			}
		case local == "OLEObject" || local == "control":
			c.Object = true
		case space != nsVML:
		case local == "group":
			style := properties(e)
			w, h := f.size(style)
			if !f.grouped {
				f.floating = style["position"] == "absolute"
				c.Floating = c.Floating || f.floating
			}
			cw, ch := coordinates(e)
			f.x, f.y, f.grouped = float64(w)/cw, float64(h)/ch, true
			push(f)
		case isShape(local):
			style := properties(e)
			floating := f.floating
			if !f.grouped {
				floating = style["position"] == "absolute"
				c.Floating = c.Floating || floating
			}
			data := e.Child(nsVML, "imagedata")
			if data.IsZero() {
				if e.Child(nsVML, "textbox").IsZero() {
					c.Others = true
				}
				continue
			}
			p := Picture{Data: data, Floating: floating}
			p.Width, p.Height = f.size(style)
			p.Description, _ = e.Attr("", "alt")
			if p.Description == "" {
				p.Description, _ = data.Attr(nsOffice, "title")
			}
			p.Crop = Crop(data)
			c.Pictures = append(c.Pictures, p)
		}
	}
	return c
}

// Crop is what a v:imagedata element cuts off the left, top, right and bottom
// of its picture, in thousandths of a percent.
func Crop(data markup.Node) (crop [4]int) {
	for i, name := range [4]string{"cropleft", "croptop", "cropright", "cropbottom"} {
		v, _ := data.Attr("", name)
		crop[i] = fraction(v)
	}
	return crop
}

func isShape(local string) bool {
	switch local {
	case "shape", "rect", "roundrect", "oval", "line", "polyline", "curve", "arc", "image":
		return true
	}
	return false
}

func properties(n markup.Node) map[string]string {
	style, _ := n.Attr("", "style")
	out := map[string]string{}
	for property := range strings.SplitSeq(style, ";") {
		if key, value, ok := strings.Cut(property, ":"); ok {
			out[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	return out
}

// coordinates is the size of the coordinate space of a group, 1000 by 1000
// unless stated (19.1.2.7).
func coordinates(n markup.Node) (w, h float64) {
	w, h = 1000, 1000
	v, _ := n.Attr("", "coordsize")
	first, second, _ := strings.Cut(v, ",")
	if x, err := strconv.ParseFloat(strings.TrimSpace(first), 64); err == nil && x > 0 && x < 1e12 {
		w = x
	}
	if y, err := strconv.ParseFloat(strings.TrimSpace(second), 64); err == nil && y > 0 && y < 1e12 {
		h = y
	}
	return w, h
}

func (f frame) size(style map[string]string) (w, h int64) {
	return length(style["width"], f.x), length(style["height"], f.y)
}

// length reads a length in EMU. unit is the EMU of a number without a unit,
// which outside a group counts in EMU. What cannot be read, or is larger than a
// page can be, is 0.
func length(s string, unit float64) int64 {
	if unit == 0 {
		unit = 1
	}
	for _, u := range [...]struct {
		name string
		emu  float64
	}{{"pt", 12700}, {"in", 914400}, {"cm", 360000}, {"mm", 36000}, {"pc", 152400}, {"px", 9525}} {
		if number, ok := strings.CutSuffix(s, u.name); ok {
			s, unit = number, u.emu
			break
		}
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if v = math.Round(v * unit); err != nil || !(v > 0 && v < 1<<36) {
		return 0
	}
	return int64(v)
}

// fraction reads a share of a picture, "0.25" or in 65536ths as "16384f"
// (19.1.2.11), as thousandths of a percent.
func fraction(s string) int {
	scale := 1.0
	if number, ok := strings.CutSuffix(s, "f"); ok {
		s, scale = number, 1.0/65536
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) {
		return 0
	}
	return int(math.Round(max(-1, min(v*scale, 1)) * 100_000))
}
