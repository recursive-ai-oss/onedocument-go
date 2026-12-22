package pptbin

import (
	"math"
	"strings"

	"recursiveai.org/go/onedocument/internal/officeart"
)

// geometryXML writes the geometry of a shape.
func (c *conversion) geometryXML(b *strings.Builder, s *officeart.Shape) {
	if has(s, opVertices) {
		if c.customXML(b, s) {
			return
		}
		c.omit("ppt.paths", "a freeform outline that cannot be expressed is replaced by a rectangle")
		b.WriteString(`<a:prstGeom prst="rect"><a:avLst/></a:prstGeom>`)
		return
	}
	name := preset(s.Type)
	if name == "" {
		if s.Type != 0 && !(s.Type >= 136 && s.Type < 176) {
			c.omit("ppt.shapes", "a shape with no preset outline is replaced by a rectangle")
		}
		name = "rect"
	}
	b.WriteString(`<a:prstGeom prst="` + name + `"><a:avLst>`)
	// The adjustments are in the 21600 units of the shape's own box.
	switch {
	case s.Type == msosptRoundRect && has(s, opAdjust):
		v := int(int32(s.Value(opAdjust, 0)))
		b.WriteString(`<a:gd name="adj" fmla="val ` + itoa((max(min(v, 10800), 0)*100000+10800)/21600) + `"/>`)
	case s.Type == msosptTriangle && has(s, opAdjust):
		v := int(int32(s.Value(opAdjust, 0)))
		b.WriteString(`<a:gd name="adj" fmla="val ` + itoa((max(min(v, 21600), 0)*100000+10800)/21600) + `"/>`)
	default:
		for i := range 10 {
			if has(s, uint16(opAdjust+i)) {
				c.omit("ppt.adjustments", "the adjustments of a preset shape are left at their defaults")
				break
			}
		}
	}
	b.WriteString(`</a:avLst></a:prstGeom>`)
}

// array returns the elements of an IMsoArray ([MS-ODRAW] 2.2.51) and their
// size.
func array(d []byte) ([]byte, int, int) {
	if len(d) < 6 {
		return nil, 0, 0
	}
	n, size := int(le.Uint16(d)), int(le.Uint16(d[4:]))
	if size == 0xFFF0 {
		size = 4
	}
	if size == 0 || size > 16 {
		return nil, 0, 0
	}
	return d[6:], min(n, (len(d)-6)/size), size
}

// customXML writes a freeform outline: the vertices (2.3.6.6) as the segments
// (2.3.6.8) use them. It reports false for what needs guides or arcs.
func (c *conversion) customXML(b *strings.Builder, s *officeart.Shape) bool {
	data, n, size := array(s.Properties[opVertices].Data)
	if n == 0 || size != 4 && size != 8 {
		return false
	}
	left, top := int64(int32(s.Value(opGeoLeft, 0))), int64(int32(s.Value(opGeoTop, 0)))
	w := max(int64(int32(s.Value(opGeoRight, 21600)))-left, 0)
	h := max(int64(int32(s.Value(opGeoBottom, 21600)))-top, 0)
	points := make([]string, n)
	for i := range points {
		var x, y int64
		if size == 4 {
			x, y = int64(int16(le.Uint16(data[4*i:]))), int64(int16(le.Uint16(data[4*i+2:])))
		} else {
			// A value from 0x80000000 to 0x8000007F names a guide.
			u, v := le.Uint32(data[8*i:]), le.Uint32(data[8*i+4:])
			if u&0xFFFFFF80 == 0x80000000 || v&0xFFFFFF80 == 0x80000000 {
				return false
			}
			x, y = int64(int32(u)), int64(int32(v))
		}
		points[i] = `<a:pt x="` + itoa(int(x-left)) + `" y="` + itoa(int(y-top)) + `"/>`
	}

	var path strings.Builder
	at := 0
	command := func(name string, count int) bool {
		if at+count > len(points) {
			return false
		}
		path.WriteString("<a:" + name + ">" + strings.Join(points[at:at+count], "") + "</a:" + name + ">")
		at += count
		return true
	}
	segments, count, width := array(s.Properties[opSegments].Data)
	if count > 0 && width == 2 {
		for i := range count {
			// MSOPATHINFO (2.2.53): three bits of type and a count.
			v := le.Uint16(segments[2*i:])
			kind, k := v>>13, int(v&0x1FFF)
			switch kind {
			case 0, 1:
				name, per := "lnTo", 1
				if kind == 1 {
					name, per = "cubicBezTo", 3
				}
				for range k {
					if !command(name, per) {
						return false
					}
				}
			case 2:
				if !command("moveTo", 1) {
					return false
				}
			case 3:
				path.WriteString("<a:close/>")
			case 4: // the end of a path
			default:
				// Escapes change how the path is drawn or add arcs. Those that
				// take no points only change the drawing.
				if v&0xFF != 0 {
					return false
				}
			}
		}
	} else {
		// Without segments the shape path type says what the points are.
		kind := s.Value(opShapePath, 1)
		if kind > 3 || !command("moveTo", 1) {
			return false
		}
		name, per := "lnTo", 1
		if kind >= 2 {
			name, per = "cubicBezTo", 3
		}
		for at+per <= len(points) {
			command(name, per)
		}
		if kind == 1 || kind == 3 {
			path.WriteString("<a:close/>")
		}
	}
	if err := c.grow(path.Len()); err != nil {
		return false
	}
	b.WriteString(`<a:custGeom><a:avLst/><a:gdLst/><a:rect l="0" t="0" r="r" b="b"/><a:pathLst><a:path w="` +
		itoa(int(w)) + `" h="` + itoa(int(h)) + `">` + path.String() + `</a:path></a:pathLst></a:custGeom>`)
	return true
}

// fillXML writes the fill of a shape ([MS-ODRAW] 2.3.7). explicit writes
// nothing unless the shape says whether it is filled, so that it inherits.
func (c *conversion) fillXML(b *strings.Builder, p *page, s *officeart.Shape, explicit, def bool) error {
	if explicit && !isSet(s, opFillBools, 0x10) && !has(s, opFillColor) && !has(s, opFillType) {
		return nil
	}
	if !boolean(s, opFillBools, 0x10, def) {
		b.WriteString("<a:noFill/>")
		return nil
	}
	alpha := opacity(s, opFillOpacity)
	fore := func() string { return artColor(s, s.Value(opFillColor, 0x00FFFFFF), alpha) }
	solid := func() { b.WriteString("<a:solidFill>" + fore() + "</a:solidFill>") }
	switch kind := s.Value(opFillType, 0); kind {
	case 0:
		solid()
	case 2, 3: // a texture or a picture
		rid, _, err := c.picture(p, int(s.Value(opFillBlip, 0)))
		if err != nil {
			return err
		}
		if rid == "" {
			solid()
			return nil
		}
		b.WriteString(`<a:blipFill><a:blip r:embed="` + rid + `"/>`)
		if kind == 2 {
			b.WriteString(`<a:tile/>`)
		} else {
			b.WriteString(`<a:stretch><a:fillRect/></a:stretch>`)
		}
		b.WriteString(`</a:blipFill>`)
	case 4, 5, 6, 7: // shades
		c.approximate("ppt.fills", "a gradient takes its two main colours and its direction")
		back := artColor(s, s.Value(opFillBack, 0x00FFFFFF), opacity(s, opBackOpacity))
		b.WriteString(`<a:gradFill rotWithShape="1"><a:gsLst><a:gs pos="0">` + fore() + `</a:gs><a:gs pos="100000">` + back + `</a:gs></a:gsLst>`)
		if kind == 4 || kind == 7 {
			degrees := math.Mod(90-float64(int32(s.Value(opFillAngle, 0)))/65536, 360)
			if degrees < 0 {
				degrees += 360
			}
			b.WriteString(`<a:lin ang="` + itoa(int(math.Round(degrees*60000))%21600000) + `" scaled="0"/>`)
		} else {
			b.WriteString(`<a:path path="rect"><a:fillToRect l="50000" t="50000" r="50000" b="50000"/></a:path>`)
		}
		b.WriteString(`</a:gradFill>`)
	case 9: // the background's
		c.approximate("ppt.fills", "a shape filled with the slide background is left without fill")
		b.WriteString("<a:noFill/>")
	default:
		c.approximate("ppt.fills", "a pattern fill is made solid")
		solid()
	}
	return nil
}

var dashes = []string{"solid", "sysDash", "sysDot", "sysDashDot", "sysDashDotDot", "dot", "dash", "lgDash", "dashDot",
	"lgDashDot", "lgDashDotDot"}
var arrows = []string{"none", "triangle", "stealth", "diamond", "oval", "arrow"}
var arrowSizes = []string{"sm", "med", "lg"}

// lineXML writes the line of a shape ([MS-ODRAW] 2.3.8).
func (c *conversion) lineXML(b *strings.Builder, s *officeart.Shape, explicit, def bool) {
	if explicit && !isSet(s, opLineBools, 0x8) && !has(s, opLineColor) && !has(s, opLineWidth) {
		return
	}
	if !boolean(s, opLineBools, 0x8, def) {
		b.WriteString("<a:ln><a:noFill/></a:ln>")
		return
	}
	b.WriteString(`<a:ln w="` + itoa(int(min(s.Value(opLineWidth, 9525), 20116800))) + `"`)
	if has(s, opLineCap) {
		b.WriteString(` cap="` + []string{"rnd", "sq", "flat"}[min(s.Value(opLineCap, 2), 2)] + `"`)
	}
	if v := s.Value(opLineStyle, 0); v > 0 && v < 5 {
		b.WriteString(` cmpd="` + []string{"sng", "dbl", "thickThin", "thinThick", "tri"}[v] + `"`)
	}
	b.WriteString(`><a:solidFill>` + artColor(s, s.Value(opLineColor, 0), opacity(s, opLineOpacity)) + `</a:solidFill>`)
	if v := s.Value(opLineDash, 0); v > 0 && int(v) < len(dashes) {
		b.WriteString(`<a:prstDash val="` + dashes[v] + `"/>`)
	}
	if has(s, opLineJoin) {
		b.WriteString([]string{"<a:bevel/>", "<a:miter/>", "<a:round/>"}[min(s.Value(opLineJoin, 2), 2)])
	}
	end := func(tag string, kind, width, length uint16) {
		if v := s.Value(kind, 0); v > 0 && int(v) < len(arrows) {
			b.WriteString("<a:" + tag + ` type="` + arrows[v] + `" w="` + arrowSizes[min(s.Value(width, 1), 2)] +
				`" len="` + arrowSizes[min(s.Value(length, 1), 2)] + `"/>`)
		}
	}
	end("headEnd", opStartArrow, opStartWidth, opStartLength)
	end("tailEnd", opEndArrow, opEndWidth, opEndLength)
	b.WriteString("</a:ln>")
}

// effectXML writes the shadow of a shape ([MS-ODRAW] 2.3.13).
func (c *conversion) effectXML(b *strings.Builder, s *officeart.Shape) {
	if !boolean(s, opShadowBools, 0x2, false) {
		return
	}
	x, y := float64(int32(s.Value(opShadowX, 25400))), float64(int32(s.Value(opShadowY, 25400)))
	direction := math.Atan2(y, x) * 180 / math.Pi
	if direction < 0 {
		direction += 360
	}
	distance := int(math.Round(math.Min(math.Hypot(x, y), 2147483647)))
	b.WriteString(`<a:effectLst><a:outerShdw dist="` + itoa(distance) + `" dir="` + itoa(int(math.Round(direction*60000))%21600000) +
		`" algn="ctr" rotWithShape="0">` + artColor(s, s.Value(opShadowColor, 0x00808080), opacity(s, opShadowAlpha)) +
		`</a:outerShdw></a:effectLst>`)
}
