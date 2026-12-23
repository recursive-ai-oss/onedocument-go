package render

import (
	"math"
	"strings"

	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/layout"
)

// The colours of the icons.
const (
	iconRed    = "D9443F"
	iconAmber  = "EDB120"
	iconGreen  = "3E9B57"
	iconPink   = "EB9A94"
	iconGray   = "8C8C8C"
	iconPale   = "D0D0D0"
	iconBlack  = "333333"
	iconBlue   = "3A6EA5"
	iconOnDark = "FFFFFF"
)

// icon draws in a square of side 100 that is laid into the box.
type icon struct {
	p       *Painter
	x, y, k float64
}

func (c icon) fill(color string, q path) {
	c.p.fillPath(q.Path, onerender.FillNonZero, solid(hexColor(color)))
}

func (c icon) polygon(color string, points ...float64) {
	var q path
	for i := 0; i+1 < len(points); i += 2 {
		x, y := c.x+float64(points[i]*c.k), c.y+float64(points[i+1]*c.k)
		if i == 0 {
			q.move(x, y)
		} else {
			q.line(x, y)
		}
	}
	q.close()
	c.fill(color, q)
}

func (c icon) box(color string, x, y, w, h float64) {
	c.polygon(color, x, y, x+w, y, x+w, y+h, x, y+h)
}

// sector is the part of a disc from angle from to angle to, in degrees
// clockwise from the top.
func (c icon) sector(color string, cx, cy, r, from, to float64) {
	var points []float64
	if to-from < 360 {
		points = append(points, cx, cy)
	}
	steps := int(math.Ceil((to - from) / 7.5))
	for i := 0; i <= steps; i++ {
		sin, cos := math.Sincos((from + float64((to-from)*float64(i))/float64(steps)) * math.Pi / 180)
		points = append(points, cx+float64(r*sin), cy-float64(r*cos))
	}
	c.polygon(color, points...)
}

func (c icon) disc(color string, cx, cy, r float64) { c.sector(color, cx, cy, r, 0, 360) }

// arrow points up, turned clockwise by the angle in degrees.
func (c icon) arrow(color string, angle float64) {
	sin, cos := math.Sincos(angle * math.Pi / 180)
	points := []float64{0, -44, 36, -6, 15, -6, 15, 42, -15, 42, -15, -6, -36, -6}
	for i := 0; i+1 < len(points); i += 2 {
		x, y := points[i], points[i+1]
		points[i], points[i+1] = 50+float64(x*cos)-float64(y*sin), 50+float64(x*sin)+float64(y*cos)
	}
	c.polygon(color, points...)
}

// mark is a tick, an exclamation mark or a cross, by the value it stands for.
func (c icon) mark(color string, index int) {
	switch index {
	case 0:
		c.polygon(color, 22, 32, 32, 22, 50, 40, 68, 22, 78, 32, 60, 50, 78, 68, 68, 78, 50, 60, 32, 78, 22, 68, 40, 50)
	case 1:
		c.box(color, 42, 20, 16, 40)
		c.box(color, 42, 67, 16, 15)
	default:
		c.polygon(color, 18, 52, 29, 41, 42, 54, 72, 24, 83, 35, 42, 76)
	}
}

func (c icon) star(color string) {
	var points []float64
	for i := range 10 {
		r := 46.0
		if i%2 == 1 {
			r = 19
		}
		sin, cos := math.Sincos(float64(i) * math.Pi / 5)
		points = append(points, 50+float64(r*sin), 52-float64(r*cos))
	}
	c.polygon(color, points...)
}

// Icon draws icon number index, from 0 for the lowest values, of a conditional
// formatting icon set (ECMA-376 Part 1, 18.18.42), centred in the box. The
// shapes are plain ones of this package. An unknown set, or a number outside
// it, draws nothing.
func (p *Painter) Icon(set string, index int, box layout.Rect) {
	if p.list == nil || set == "" {
		return
	}
	count := int(set[0] - '0')
	if index < 0 || index >= count || count > 5 {
		return
	}
	r := pxRect(box)
	side := min(r.W, r.H)
	if !(side > 0) {
		return
	}
	c := icon{p, r.X + (r.W-side)/2, r.Y + (r.H-side)/2, side / 100}

	name := set[1:]
	gray := strings.HasSuffix(name, "Gray")
	pick := func(colors ...string) string {
		if gray {
			return iconGray
		}
		return colors[index]
	}
	three := []string{iconRed, iconAmber, iconGreen}
	switch name {
	case "Arrows", "ArrowsGray":
		switch count {
		case 3:
			c.arrow(pick(three...), []float64{180, 90, 0}[index])
		case 4:
			c.arrow(pick(iconRed, iconAmber, iconAmber, iconGreen), []float64{180, 135, 45, 0}[index])
		case 5:
			c.arrow(pick(iconRed, iconAmber, iconAmber, iconAmber, iconGreen), []float64{180, 135, 90, 45, 0}[index])
		}
	case "Triangles":
		switch index {
		case 0:
			c.polygon(iconRed, 10, 25, 90, 25, 50, 80)
		case 1:
			c.box(iconAmber, 12, 30, 76, 14)
			c.box(iconAmber, 12, 56, 76, 14)
		default:
			c.polygon(iconGreen, 50, 20, 90, 75, 10, 75)
		}
	case "Flags":
		c.box(iconBlack, 18, 8, 8, 84)
		c.polygon(pick(three...), 26, 10, 88, 28, 26, 52)
	case "TrafficLights", "TrafficLights1":
		if count == 4 {
			c.disc(pick(iconBlack, iconRed, iconAmber, iconGreen), 50, 50, 44)
			return
		}
		c.disc(pick(three...), 50, 50, 44)
	case "TrafficLights2":
		c.box(iconBlack, 4, 4, 92, 92)
		c.disc(pick(three...), 50, 50, 36)
	case "RedToBlack":
		c.disc(pick(iconBlack, iconGray, iconPink, iconRed), 50, 50, 44)
	case "Signs":
		switch index {
		case 0:
			c.polygon(iconRed, 50, 4, 96, 50, 50, 96, 4, 50)
		case 1:
			c.polygon(iconAmber, 50, 8, 96, 90, 4, 90)
		default:
			c.disc(iconGreen, 50, 50, 44)
		}
	case "Symbols":
		c.disc(pick(three...), 50, 50, 46)
		c.mark(iconOnDark, index)
	case "Symbols2":
		c.mark(pick(three...), index)
	case "Stars":
		c.star(iconPale)
		switch index {
		case 1:
			// The left half is filled.
			p.clipped(rectPath(c.x, c.y, float64(50*c.k), side), onerender.FillNonZero, func() { c.star(iconAmber) })
		case 2:
			c.star(iconAmber)
		}
	case "Rating":
		// Bars that rise, one more filled for each step.
		bars := 4
		filled := index + 1
		if count == 5 {
			filled = index
		}
		for i := range bars {
			color := iconPale
			if i < filled {
				color = iconBlue
			}
			h := float64(22 * (i + 1))
			c.box(color, float64(6+23*i), 94-h, 18, h)
		}
	case "Quarters":
		c.disc(iconPale, 50, 50, 44)
		if index > 0 {
			c.sector(iconBlack, 50, 50, 44, 0, float64(90*index))
		}
	case "Boxes":
		// Four boxes, filled from the bottom left.
		for i, at := range [4][2]float64{{8, 52}, {52, 52}, {8, 8}, {52, 8}} {
			color := iconPale
			if i < index {
				color = iconBlue
			}
			c.box(color, at[0], at[1], 40, 40)
		}
	}
}
