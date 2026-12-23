package odp

import (
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
)

// outlinePath collects the commands of one a:path.
type outlinePath struct {
	b        strings.Builder
	x, y     float64 // the current point
	count    int
	noFill   bool
	noStroke bool
	startX   float64
	startY   float64
}

const farPoint = 1e12

func point(x, y float64) string {
	round := func(v float64) int64 {
		if math.IsNaN(v) {
			return 0
		}
		return int64(math.Round(max(-farPoint, min(v, farPoint))))
	}
	return `<a:pt x="` + itoa(round(x)) + `" y="` + itoa(round(y)) + `"/>`
}

func (p *outlinePath) command(name string, coords ...float64) {
	p.b.WriteString("<a:" + name + ">")
	for i := 0; i+1 < len(coords); i += 2 {
		p.b.WriteString(point(coords[i], coords[i+1]))
	}
	p.b.WriteString("</a:" + name + ">")
	if n := len(coords); n >= 2 {
		p.x, p.y = coords[n-2], coords[n-1]
	}
	p.count++
}

func (p *outlinePath) move(x, y float64) {
	p.command("moveTo", x, y)
	p.startX, p.startY = x, y
}

func (p *outlinePath) close() {
	p.b.WriteString("<a:close/>")
	p.x, p.y = p.startX, p.startY
}

// arc adds an elliptical arc that starts at the current point; the angles are
// in degrees, clockwise (ECMA-376 Part 1, 20.1.9.3).
func (p *outlinePath) arc(rx, ry, start, sweep float64) {
	p.b.WriteString(`<a:arcTo wR="` + itoa(int64(min(math.Abs(rx), farPoint))) + `" hR="` + itoa(int64(min(math.Abs(ry), farPoint))) +
		`" stAng="` + itoa(int64(math.Round(math.Mod(start, 360)*60000))) + `" swAng="` +
		itoa(int64(math.Round(sweep*60000))) + `"/>`)
	p.count++
}

// pathList collects the paths of a custom geometry.
type pathList struct {
	w, h  float64
	paths strings.Builder
	cur   outlinePath
	n     int
}

func (l *pathList) end() {
	if l.cur.count > 0 {
		l.paths.WriteString(`<a:path w="` + itoa(int64(l.w)) + `" h="` + itoa(int64(l.h)) + `"`)
		if l.cur.noFill {
			l.paths.WriteString(` fill="none"`)
		}
		if l.cur.noStroke {
			l.paths.WriteString(` stroke="0"`)
		}
		l.paths.WriteString(">" + l.cur.b.String() + "</a:path>")
		l.n++
	}
	l.cur = outlinePath{}
}

func (l *pathList) xml() (string, bool) {
	l.end()
	if l.n == 0 {
		return "", false
	}
	return "<a:custGeom><a:avLst/><a:pathLst>" + l.paths.String() + "</a:pathLst></a:custGeom>", true
}

func viewBox(n markup.Node) (x, y, w, h float64, ok bool) {
	f := strings.Fields(strings.ReplaceAll(attr(n, odf.NSSVG, "viewBox"), ",", " "))
	if len(f) != 4 {
		return 0, 0, 0, 0, false
	}
	var v [4]float64
	for i := range v {
		var err error
		if v[i], err = strconv.ParseFloat(f[i], 64); err != nil || !(math.Abs(v[i]) <= farPoint) {
			return 0, 0, 0, 0, false
		}
	}
	return v[0], v[1], math.Round(v[2]), math.Round(v[3]), v[2] >= 0.5 && v[3] >= 0.5
}

// scanner reads the commands and numbers of path data.
type scanner struct{ s string }

func (s *scanner) skip() {
	s.s = strings.TrimLeft(s.s, " ,\t\r\n")
}

func (s *scanner) letter() (byte, bool) {
	s.skip()
	if s.s == "" {
		return 0, false
	}
	c := s.s[0]
	if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' {
		s.s = s.s[1:]
		return c, true
	}
	return 0, false
}

func (s *scanner) number() (float64, bool) {
	s.skip()
	i, seen, dot := 0, false, false
	for ; i < len(s.s); i++ {
		c := s.s[i]
		switch {
		case c >= '0' && c <= '9':
			seen = true
			continue
		case (c == '-' || c == '+') && (i == 0 || s.s[i-1] == 'e' || s.s[i-1] == 'E'):
			continue
		case c == '.' && !dot:
			dot = true
			continue
		case (c == 'e' || c == 'E') && seen && i+1 < len(s.s) && (s.s[i+1] == '-' || s.s[i+1] >= '0' && s.s[i+1] <= '9'):
			dot = true
			continue
		}
		break
	}
	v, err := strconv.ParseFloat(s.s[:i], 64)
	if !seen || err != nil || !(math.Abs(v) <= farPoint) {
		return 0, false
	}
	s.s = s.s[i:]
	return v, true
}

// pathGeometry converts draw:points or svg:d in the units of svg:viewBox
// (Part 3, 10.3.4 to 10.3.6; SVG 1.1, 8.3).
func pathGeometry(n markup.Node) (string, bool) {
	vx, vy, w, h, ok := viewBox(n)
	if !ok {
		return "", false
	}
	l := pathList{w: w, h: h}
	p := &l.cur
	if n.LocalName() != "path" {
		for i, pair := range strings.Fields(attr(n, odf.NSDraw, "points")) {
			s := scanner{pair}
			x, ok1 := s.number()
			y, ok2 := s.number()
			if !ok1 || !ok2 {
				return "", false
			}
			if i == 0 {
				p.move(x-vx, y-vy)
			} else {
				p.command("lnTo", x-vx, y-vy)
			}
		}
		if n.LocalName() == "polygon" {
			p.close()
		}
		return l.xml()
	}
	s := scanner{attr(n, odf.NSSVG, "d")}
	arity := map[byte]int{'M': 2, 'L': 2, 'H': 1, 'V': 1, 'C': 6, 'S': 4, 'Q': 4, 'T': 2, 'Z': 0}
	command := byte(0)
	var x, y, startX, startY, cx, cy float64 // position, start of the subpath, last control point
	last := byte(0)
	for {
		if c, ok := s.letter(); ok {
			command = c
		} else if s.skip(); s.s == "" {
			break
		} else if command == 0 || command == 'Z' || command == 'z' {
			return "", false
		}
		kind := command &^ 0x20
		count, known := arity[kind]
		if !known {
			return "", false
		}
		var v [6]float64
		for i := range count {
			var ok bool
			if v[i], ok = s.number(); !ok {
				return "", false
			}
		}
		if kind == 'Z' {
			p.close()
			x, y, last = startX, startY, 'Z'
			continue
		}
		var bx, by float64
		if command >= 'a' {
			bx, by = x, y
		}
		at := func(i int) (float64, float64) { return v[i] + bx, v[i+1] + by }
		shift := func(px, py float64) (float64, float64) { return px - vx, py - vy }
		switch kind {
		case 'M':
			x, y = at(0)
			startX, startY = x, y
			p.move(shift(x, y))
			// Further pairs are lines.
			command -= 'M' - 'L'
		case 'L', 'H', 'V':
			switch kind {
			case 'L':
				x, y = at(0)
			case 'H':
				x = v[0] + bx
			case 'V':
				y = v[0] + by
			}
			px, py := shift(x, y)
			p.command("lnTo", px, py)
		case 'C', 'S':
			var x1, y1, x2, y2 float64
			if kind == 'C' {
				x1, y1 = at(0)
				x2, y2 = at(2)
				x, y = at(4)
			} else {
				x1, y1 = x, y
				if last == 'C' {
					x1, y1 = 2*x-cx, 2*y-cy
				}
				x2, y2 = at(0)
				x, y = at(2)
			}
			cx, cy = x2, y2
			kind = 'C'
			a, b := shift(x1, y1)
			c, d := shift(x2, y2)
			e, f := shift(x, y)
			p.command("cubicBezTo", a, b, c, d, e, f)
		case 'Q', 'T':
			var x1, y1 float64
			if kind == 'Q' {
				x1, y1 = at(0)
				x, y = at(2)
			} else {
				x1, y1 = x, y
				if last == 'Q' {
					x1, y1 = 2*x-cx, 2*y-cy
				}
				x, y = at(0)
			}
			cx, cy = x1, y1
			kind = 'Q'
			a, b := shift(x1, y1)
			c, d := shift(x, y)
			p.command("quadBezTo", a, b, c, d)
		}
		last = kind
		if p.b.Len() > 1<<21 {
			return "", false
		}
	}
	return l.xml()
}

// formulas evaluates the equations of an enhanced geometry (Part 3, 19.171).
type formulas struct {
	text      map[string]string
	value     map[string]float64
	modifiers []float64
	w, h      float64
	steps     int
	bad       bool
}

func (f *formulas) fail() float64 { f.bad = true; return 0 }

// named returns the value of the equation of a name.
func (f *formulas) named(name string, depth int) float64 {
	if v, ok := f.value[name]; ok {
		return v
	}
	text, ok := f.text[name]
	if !ok || depth > 64 || len(f.value) > 2000 {
		return f.fail()
	}
	f.value[name] = 0 // a loop reads 0
	s := scanner{text}
	v := f.sum(&s, depth)
	s.skip()
	if s.s != "" || math.IsNaN(v) || math.IsInf(v, 0) {
		v = f.fail()
	}
	f.value[name] = v
	return v
}

func (f *formulas) next(s *scanner, c byte) bool {
	s.skip()
	if s.s != "" && s.s[0] == c {
		s.s = s.s[1:]
		return true
	}
	return false
}

func (f *formulas) sum(s *scanner, depth int) float64 {
	v := f.product(s, depth)
	for !f.bad {
		switch {
		case f.next(s, '+'):
			v += f.product(s, depth)
		case f.next(s, '-'):
			v -= f.product(s, depth)
		default:
			return v
		}
	}
	return v
}

func (f *formulas) product(s *scanner, depth int) float64 {
	v := f.operand(s, depth)
	for !f.bad {
		switch {
		case f.next(s, '*'):
			v *= f.operand(s, depth)
		case f.next(s, '/'):
			if d := f.operand(s, depth); d != 0 {
				v /= d
			} else {
				v = 0
			}
		default:
			return v
		}
	}
	return v
}

func word(s *scanner) string {
	i := 0
	for i < len(s.s) && (s.s[i] >= 'a' && s.s[i] <= 'z' || s.s[i] >= 'A' && s.s[i] <= 'Z' || s.s[i] >= '0' && s.s[i] <= '9' || s.s[i] == '_') {
		i++
	}
	w := s.s[:i]
	s.s = s.s[i:]
	return w
}

func (f *formulas) operand(s *scanner, depth int) float64 {
	// Signs and parentheses nest; the steps bound the work of a file.
	if f.steps++; f.steps > 100000 || depth > 64 {
		return f.fail()
	}
	s.skip()
	if s.s == "" {
		return f.fail()
	}
	switch c := s.s[0]; {
	case c == '-':
		s.s = s.s[1:]
		return -f.operand(s, depth+1)
	case c == '(':
		s.s = s.s[1:]
		v := f.sum(s, depth+1)
		if !f.next(s, ')') {
			return f.fail()
		}
		return v
	case c == '?':
		s.s = s.s[1:]
		return f.named(word(s), depth+1)
	case c == '$':
		s.s = s.s[1:]
		i, err := strconv.Atoi(word(s))
		if err != nil || i < 0 || i >= len(f.modifiers) {
			return f.fail()
		}
		return f.modifiers[i]
	case c >= '0' && c <= '9' || c == '.':
		v, ok := s.number()
		if !ok {
			return f.fail()
		}
		return v
	}
	name := word(s)
	switch name {
	case "pi":
		return math.Pi
	case "left", "top", "xstretch", "ystretch":
		return 0
	case "right", "width", "logwidth":
		return f.w
	case "bottom", "height", "logheight":
		return f.h
	case "hasstroke", "hasfill":
		return 1
	}
	if !f.next(s, '(') {
		return f.fail()
	}
	var args []float64
	for !f.bad {
		args = append(args, f.sum(s, depth+1))
		if !f.next(s, ',') {
			break
		}
	}
	if !f.next(s, ')') || f.bad {
		return f.fail()
	}
	one := map[string]func(float64) float64{"abs": math.Abs, "sqrt": math.Sqrt, "sin": math.Sin, "cos": math.Cos,
		"tan": math.Tan, "atan": math.Atan}
	switch {
	case len(args) == 1 && one[name] != nil:
		return one[name](args[0])
	case len(args) == 2 && name == "atan2":
		return math.Atan2(args[0], args[1])
	case len(args) == 2 && name == "min":
		return math.Min(args[0], args[1])
	case len(args) == 2 && name == "max":
		return math.Max(args[0], args[1])
	case len(args) == 3 && name == "if":
		if args[0] > 0 {
			return args[1]
		}
		return args[2]
	}
	return f.fail()
}

// parameter reads one value of an enhanced path.
func (f *formulas) parameter(s *scanner) (float64, bool) {
	s.skip()
	if s.s == "" {
		return 0, false
	}
	switch s.s[0] {
	case '?':
		s.s = s.s[1:]
		return f.named(word(s), 0), !f.bad
	case '$':
		v := f.operand(s, 0)
		return v, !f.bad
	}
	if c := s.s[0]; c >= 'a' && c <= 'z' {
		v := f.operand(s, 0)
		return v, !f.bad
	}
	return s.number()
}

// enhancedGeometry converts draw:enhanced-path with its equations and
// modifiers (Part 3, 19.145) into a custom geometry.
func enhancedGeometry(g markup.Node) (string, bool) {
	data := attr(g, odf.NSDraw, "enhanced-path")
	vx, vy, w, h, ok := viewBox(g)
	if !ok {
		w, h = 21600, 21600
	}
	if data == "" || len(data) > 1<<16 {
		return "", false
	}
	f := &formulas{text: map[string]string{}, value: map[string]float64{}, w: w, h: h}
	for _, v := range strings.Fields(attr(g, odf.NSDraw, "modifiers")) {
		x, err := strconv.ParseFloat(v, 64)
		if err != nil || len(f.modifiers) > 100 {
			break
		}
		f.modifiers = append(f.modifiers, x)
	}
	for e := range g.Elements() {
		if e.Is(odf.NSDraw, "equation") && len(f.text) < 2000 {
			f.text[attr(e, odf.NSDraw, "name")] = attr(e, odf.NSDraw, "formula")
		}
	}
	arity := map[byte]int{'M': 2, 'L': 2, 'C': 6, 'Z': 0, 'N': 0, 'F': 0, 'S': 0, 'T': 6, 'U': 6,
		'Q': 4, 'X': 2, 'Y': 2, 'A': 8, 'B': 8, 'W': 8, 'V': 8}
	l := pathList{w: w, h: h}
	s := scanner{data}
	command := byte(0)
	horizontal := false
	for {
		if c, ok := s.letter(); ok {
			command = c
			horizontal = c == 'X'
		} else if s.skip(); s.s == "" {
			break
		} else if arity[command] == 0 {
			return "", false
		}
		count, known := arity[command]
		if !known {
			return "", false
		}
		var v [8]float64
		for i := range count {
			var ok bool
			if v[i], ok = f.parameter(&s); !ok {
				return "", false
			}
		}
		p := &l.cur
		switch command {
		case 'M':
			p.move(v[0]-vx, v[1]-vy)
			command = 'L'
		case 'L':
			p.command("lnTo", v[0]-vx, v[1]-vy)
		case 'C':
			p.command("cubicBezTo", v[0]-vx, v[1]-vy, v[2]-vx, v[3]-vy, v[4]-vx, v[5]-vy)
		case 'Q':
			p.command("quadBezTo", v[0]-vx, v[1]-vy, v[2]-vx, v[3]-vy)
		case 'Z':
			p.close()
		case 'N':
			l.end()
		case 'F':
			p.noFill = true
		case 'S':
			p.noStroke = true
		case 'X', 'Y':
			// A quarter of an ellipse, leaving along the x or the y axis in
			// turn.
			const k = 0.5522847498
			x, y := v[0]-vx, v[1]-vy
			if horizontal {
				p.command("cubicBezTo", p.x+k*(x-p.x), p.y, x, y-k*(y-p.y), x, y)
			} else {
				p.command("cubicBezTo", p.x, p.y+k*(y-p.y), x-k*(x-p.x), y, x, y)
			}
			horizontal = !horizontal
		case 'T', 'U':
			cx, cy, rx, ry := v[0]-vx, v[1]-vy, v[2], v[3]
			sweep := v[5] - v[4]
			if sweep <= 0 {
				sweep += 360
			}
			sweep = max(0, min(sweep, 360))
			sin, cos := math.Sincos(math.Mod(v[4], 360) * math.Pi / 180)
			x, y := ellipsePoint(cx, cy, rx, ry, cos, sin)
			if command == 'U' || p.count == 0 {
				p.move(x, y)
			} else {
				p.command("lnTo", x, y)
			}
			p.arc(rx, ry, v[4], sweep)
			p.x, p.y = ellipsePoint(cx, cy, rx, ry, math.Cos((v[4]+sweep)*math.Pi/180), math.Sin((v[4]+sweep)*math.Pi/180))
		case 'A', 'B', 'W', 'V':
			cx, cy := (v[0]+v[2])/2-vx, (v[1]+v[3])/2-vy
			rx, ry := math.Abs(v[2]-v[0])/2, math.Abs(v[3]-v[1])/2
			start := math.Atan2(v[5]-vy-cy, v[4]-vx-cx) * 180 / math.Pi
			end := math.Atan2(v[7]-vy-cy, v[6]-vx-cx) * 180 / math.Pi
			sweep := math.Mod(end-start+720, 360)
			if command == 'A' || command == 'B' {
				sweep -= 360 // anticlockwise
			} else if sweep == 0 {
				sweep = 360
			}
			x, y := ellipsePoint(cx, cy, rx, ry, math.Cos(start*math.Pi/180), math.Sin(start*math.Pi/180))
			if command == 'B' || command == 'V' || p.count == 0 {
				p.move(x, y)
			} else {
				p.command("lnTo", x, y)
			}
			p.arc(rx, ry, start, sweep)
			p.x, p.y = ellipsePoint(cx, cy, rx, ry, math.Cos((start+sweep)*math.Pi/180), math.Sin((start+sweep)*math.Pi/180))
		}
		if p.b.Len() > 1<<20 {
			return "", false
		}
	}
	return l.xml()
}

// ellipsePoint is where the ray at an angle from the center meets the ellipse.
func ellipsePoint(cx, cy, rx, ry, cos, sin float64) (float64, float64) {
	d := math.Hypot(ry*cos, rx*sin)
	if d == 0 {
		return cx, cy
	}
	return cx + rx*ry*cos/d, cy + rx*ry*sin/d
}
