package odp

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/opc"
)

// tree builds the shape tree of one slide or master.
type tree struct {
	r    *reader
	part *opc.Part
	// master says that the shapes are of styles.xml.
	master bool
	// of is the master whose placeholders the slide takes.
	of     *master
	out    strings.Builder
	next   int64
	ids    map[string]int64 // draw:id and xml:id to the shape's number
	links  map[string]string
	counts map[string]int // placeholders of a kind so far
	page   int            // the number of the slide
}

type box struct {
	x, y, cx, cy int64
	rot          int64
	flipH, flipV bool
}

func (b box) xfrm(element string) string {
	var a strings.Builder
	a.WriteString("<" + element)
	if b.rot != 0 {
		a.WriteString(` rot="` + itoa(b.rot) + `"`)
	}
	if b.flipH {
		a.WriteString(` flipH="1"`)
	}
	if b.flipV {
		a.WriteString(` flipV="1"`)
	}
	a.WriteString(`><a:off x="` + itoa(b.x) + `" y="` + itoa(b.y) + `"/><a:ext cx="` + itoa(max(0, b.cx)) +
		`" cy="` + itoa(max(0, b.cy)) + `"/></` + element + ">")
	return a.String()
}

const farthest = 1 << 36

func clamp(v int64) int64 { return max(-farthest, min(v, farthest)) }

// bounds reads where a shape is: its svg attributes and draw:transform
// (Part 3, 19.228).
func (t *tree) bounds(n markup.Node) box {
	get := func(local string) (int64, bool) {
		v, ok := lengthEMU(attr(n, odf.NSSVG, local))
		return clamp(v), ok
	}
	if x1, ok := get("x1"); ok {
		y1, _ := get("y1")
		x2, _ := get("x2")
		y2, _ := get("y2")
		return box{x: min(x1, x2), y: min(y1, y2), cx: max(x1, x2) - min(x1, x2), cy: max(y1, y2) - min(y1, y2),
			flipH: x2 < x1, flipV: y2 < y1}
	}
	var b box
	b.cx, _ = get("width")
	b.cy, _ = get("height")
	b.x, _ = get("x")
	b.y, _ = get("y")
	if _, ok := get("width"); !ok {
		if radius, ok := get("r"); ok {
			cx, _ := get("cx")
			cy, _ := get("cy")
			b = box{x: cx - radius, y: cy - radius, cx: 2 * radius, cy: 2 * radius}
		} else {
			// A frame may state only the least size of its text box.
			c := n.Child(odf.NSDraw, "text-box")
			b.cx, b.cy = emu(attr(c, odf.NSFO, "min-width")), emu(attr(c, odf.NSFO, "min-height"))
		}
	}
	transform := attr(n, odf.NSDraw, "transform")
	if transform == "" {
		return b
	}
	px, py := float64(b.cx)/2, float64(b.cy)/2
	turned := 0.0
	for _, f := range strings.Split(transform, ")") {
		name, args, ok := strings.Cut(f, "(")
		if !ok {
			continue
		}
		values := strings.Fields(strings.ReplaceAll(args, ",", " "))
		switch strings.TrimSpace(name) {
		case "rotate":
			if len(values) == 0 {
				continue
			}
			a, err := strconv.ParseFloat(values[0], 64)
			if err != nil || math.IsNaN(a) || math.IsInf(a, 0) {
				continue
			}
			a = math.Mod(a, 2*math.Pi)
			turned += a
			sin, cos := math.Sincos(a)
			px, py = float64(px*cos)+float64(py*sin), float64(py*cos)-float64(px*sin)
		case "translate":
			if len(values) > 0 {
				px += float64(emu(values[0]))
			}
			if len(values) > 1 {
				py += float64(emu(values[1]))
			}
		default:
			t.r.lose("transforms", "a skewed or scaled shape is kept without that")
		}
	}
	b.x = clamp(b.x + int64(math.Round(px-float64(b.cx)/2)))
	b.y = clamp(b.y + int64(math.Round(py-float64(b.cy)/2)))
	// Angles are written with limited precision.
	deg := float64(-turned * 180 / math.Pi)
	b.rot = (int64(math.Round(deg*600))*100%21600000 + 21600000) % 21600000
	return b
}

// look is the graphic properties of a shape, and the name of the levels of its
// presentation style.
func (t *tree) look(n markup.Node) (shape, text cascade, outline string) {
	name, family := attr(n, odf.NSPresentation, "style-name"), "presentation"
	if name == "" {
		name, family = attr(n, odf.NSDraw, "style-name"), "graphic"
	}
	shape = t.r.s.chain(family, name, t.master)
	if family == "presentation" {
		var st odf.Style
		var ok bool
		if t.master {
			st, ok = t.r.s.set.FindMaster(family, name)
		} else {
			st, ok = t.r.s.set.Find(family, name)
		}
		if ok {
			list, _ := t.r.s.set.Chain(st)
			for _, c := range list {
				if base, ok := strings.CutSuffix(c.Name, "-outline1"); ok {
					outline = base + "-outline"
				}
			}
		}
	}
	text = t.r.s.chain("paragraph", attr(n, odf.NSDraw, "text-style-name"), t.master)
	return shape, text, outline
}

func (t *tree) number(n markup.Node) int64 {
	for _, key := range []string{attr(n, odf.NSXML, "id"), attr(n, odf.NSDraw, "id")} {
		if id, ok := t.ids[key]; ok && key != "" {
			return id
		}
	}
	t.next++
	return t.next
}

// identify numbers the shapes that have an id, so that connectors can name
// shapes that come later.
func (t *tree) identify(n markup.Node) {
	for d := range n.Descendants() {
		if d.Kind() != markup.ElementNode || d.NamespaceURI() != odf.NSDraw {
			continue
		}
		xid, did := attr(d, odf.NSXML, "id"), attr(d, odf.NSDraw, "id")
		if xid == "" && did == "" {
			continue
		}
		t.next++
		for _, key := range []string{xid, did} {
			if key != "" {
				t.ids[key] = t.next
			}
		}
	}
}

// cNvPr writes the name and description of a shape, and its click.
func (t *tree) cNvPr(n markup.Node, id int64, kind string) (string, error) {
	name := attr(n, odf.NSDraw, "name")
	if name == "" {
		name = kind + " " + itoa(id-1)
	}
	out := `<p:cNvPr id="` + itoa(id) + `" name="` + escape(name) + `"`
	if d := n.Child(odf.NSSVG, "desc").Text(); d != "" {
		out += ` descr="` + escape(d) + `"`
	}
	if d := n.Child(odf.NSSVG, "title").Text(); d != "" {
		out += ` title="` + escape(d) + `"`
	}
	click := ""
	for e := range n.Child(odf.NSOffice, "event-listeners").Elements() {
		if !e.Is(odf.NSPresentation, "event-listener") {
			t.r.lose("scripts", "a script a shape runs was left out")
			continue
		}
		action := attr(e, odf.NSPresentation, "action")
		href := attr(e, odf.NSXLink, "href")
		switch action {
		case "show", "document", "next-page", "previous-page", "first-page", "last-page":
			var err error
			if click, err = t.link(href, action); err != nil {
				return "", err
			}
		case "", "none":
		default:
			t.r.lose("actions", "what a click on a shape does was left out")
		}
	}
	if click != "" {
		return out + ">" + click + "</p:cNvPr>", nil
	}
	return out + "/>", nil
}

// shape writes one drawing element and returns the box it takes.
func (t *tree) shape(n markup.Node, depth int) (box, bool, error) {
	if err := t.r.c.stop.Step(); err != nil {
		return box{}, false, err
	}
	if depth > maxDepth {
		return box{}, false, tooDeep()
	}
	if n.NamespaceURI() != odf.NSDraw && !n.Is(odf.NSTable, "table") {
		if n.NamespaceURI() == "urn:oasis:names:tc:opendocument:xmlns:dr3d:1.0" {
			t.r.lose("3d", "a three-dimensional scene was left out")
		}
		return box{}, false, nil
	}
	switch n.LocalName() {
	case "g":
		return t.group(n, depth)
	case "a":
		var all box
		found := false
		for c := range n.Elements() {
			b, ok, err := t.shape(c, depth+1)
			if err != nil {
				return box{}, false, err
			}
			if ok {
				all, found = b, true
			}
			t.r.lose("links", "a link around a shape was left out")
		}
		return all, found, nil
	case "frame":
		return t.frame(n)
	case "line", "connector", "measure":
		return t.connector(n)
	case "rect", "ellipse", "circle", "custom-shape", "polygon", "polyline", "path", "regular-polygon", "caption":
		return t.sp(n)
	case "control":
		t.r.lose("controls", "a form control was left out")
	}
	return box{}, false, nil
}

func (t *tree) group(n markup.Node, depth int) (box, bool, error) {
	id := t.number(n)
	name, err := t.cNvPr(n, id, "Group")
	if err != nil {
		return box{}, false, err
	}
	before := t.out.String()
	t.out.Reset()
	var all box
	found := false
	for c := range n.Elements() {
		b, ok, err := t.shape(c, depth+1)
		if err != nil {
			return box{}, false, err
		}
		if !ok {
			continue
		}
		if !found {
			all, found = box{x: b.x, y: b.y, cx: b.cx, cy: b.cy}, true
			continue
		}
		right, bottom := max(all.x+all.cx, b.x+b.cx), max(all.y+all.cy, b.y+b.cy)
		all.x, all.y = min(all.x, b.x), min(all.y, b.y)
		all.cx, all.cy = right-all.x, bottom-all.y
	}
	inner := t.out.String()
	t.out.Reset()
	t.out.WriteString(before)
	if !found {
		return box{}, false, nil
	}
	at := `<a:off x="` + itoa(all.x) + `" y="` + itoa(all.y) + `"/><a:ext cx="` + itoa(all.cx) + `" cy="` + itoa(all.cy) + `"/>`
	child := `<a:chOff x="` + itoa(all.x) + `" y="` + itoa(all.y) + `"/><a:chExt cx="` + itoa(all.cx) + `" cy="` + itoa(all.cy) + `"/>`
	t.out.WriteString("<p:grpSp><p:nvGrpSpPr>" + name + "<p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr><a:xfrm>" +
		at + child + "</a:xfrm></p:grpSpPr>" + inner + "</p:grpSp>")
	return all, true, nil
}

// placeholder is the p:ph of a class of presentation object, and notes the
// box for the layout.
func (t *tree) placeholder(class string, b box) string {
	kind := map[string]string{"title": "title", "outline": "body", "subtitle": "subTitle", "text": "body",
		"graphic": "pic", "table": "tbl", "chart": "chart", "object": "obj", "orgchart": "dgm"}[class]
	if kind == "" || t.of == nil {
		return ""
	}
	return t.holder(kind, b)
}

func (t *tree) holder(kind string, b box) string {
	m := t.of
	if t.counts == nil {
		t.counts = map[string]int{}
	}
	key := kind + " " + strconv.Itoa(t.counts[kind])
	t.counts[kind]++
	index, ok := m.index[key]
	if !ok {
		if kind != "title" {
			index = len(m.index) + 1
		}
		m.index[key] = index
		m.placeholders = append(m.placeholders, placeholder{kind, index, b})
	}
	out := `<p:ph type="` + kind + `"`
	if index != 0 {
		out += ` idx="` + itoa(int64(index)) + `"`
	}
	return out + "/>"
}

// frame converts draw:frame: a text box, a picture, a table or an object with
// its picture (Part 3, 10.4).
func (t *tree) frame(n markup.Node) (box, bool, error) {
	class := attr(n, odf.NSPresentation, "class")
	if t.master && class != "" {
		// The placeholders and footers of a master page are made from the
		// slides that use them.
		return box{}, false, nil
	}
	if class == "notes" || class == "page" || class == "handout" {
		return box{}, false, nil
	}
	var textBox, table, object markup.Node
	var images []markup.Node
	for c := range n.Elements() {
		switch {
		case c.Is(odf.NSDraw, "text-box"):
			textBox = c
		case c.Is(odf.NSTable, "table"):
			table = c
		case c.Is(odf.NSDraw, "image"):
			images = append(images, c)
		case c.Is(odf.NSDraw, "object"), c.Is(odf.NSDraw, "object-ole"):
			object = c
		case c.Is(odf.NSDraw, "plugin"), c.Is(odf.NSDraw, "applet"), c.Is(odf.NSDraw, "floating-frame"):
			t.r.lose("media", "a video, sound or other embedded program was left out")
		}
	}
	switch {
	case !textBox.IsZero():
		return t.textBox(n, textBox, class)
	case !table.IsZero():
		return t.table(n, table)
	}
	if !object.IsZero() {
		if b, done, err := t.chart(n, object, class); done || err != nil {
			return b, done, err
		}
		t.r.lose("objects", "an embedded object was left out; its picture is kept if it has one")
	}
	if len(images) > 0 {
		return t.picture(n, images, class)
	}
	if object.IsZero() && class != "" && attr(n, odf.NSPresentation, "placeholder") == "true" {
		return t.textBox(n, markup.Node{}, class)
	}
	return box{}, false, nil
}

func (t *tree) textBox(n, holder markup.Node, class string) (box, bool, error) {
	b := t.bounds(n)
	id := t.number(n)
	name, err := t.cNvPr(n, id, "TextBox")
	if err != nil {
		return box{}, false, err
	}
	ph := t.placeholder(class, b)
	nv := `<p:cNvSpPr txBox="1"/><p:nvPr/>`
	if ph != "" {
		nv = `<p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr>` + ph + "</p:nvPr>"
	}
	shape, textStyle, outline := t.look(n)
	full := join(shape, t.r.s.defaults("graphic"))
	spPr := b.xfrm("a:xfrm") + `<a:prstGeom prst="rect"><a:avLst/></a:prstGeom>`
	style, err := t.style(full)
	if err != nil {
		return box{}, false, err
	}
	body, err := t.body("p:txBody", &text{t: t, shape: shape, box: textStyle, outline: outline}, bodyProps(full), holder)
	if err != nil {
		return box{}, false, err
	}
	t.out.WriteString("<p:sp><p:nvSpPr>" + name + nv + "</p:nvSpPr><p:spPr>" + spPr + style + "</p:spPr>" + body + "</p:sp>")
	return b, true, nil
}

func (t *tree) body(element string, tx *text, props string, holder markup.Node) (string, error) {
	var b strings.Builder
	n, err := tx.paragraphs(&b, holder, -1, "", nil, 0)
	if err != nil {
		return "", err
	}
	if n == 0 {
		b.WriteString("<a:p/>")
	}
	return "<" + element + ">" + props + "<a:lstStyle/>" + b.String() + "</" + element + ">", nil
}

func bodyProps(look cascade) string {
	var a strings.Builder
	switch look.graphic(odf.NSFO, "wrap-option") {
	case "no-wrap":
		a.WriteString(` wrap="none"`)
	case "wrap":
		a.WriteString(` wrap="square"`)
	}
	for _, side := range [...][2]string{{"left", "lIns"}, {"top", "tIns"}, {"right", "rIns"}, {"bottom", "bIns"}} {
		for _, st := range look {
			one := cascade{st}
			v := one.graphic(odf.NSFO, "padding-"+side[0])
			if v == "" {
				v = one.graphic(odf.NSFO, "padding")
			}
			if e, ok := lengthEMU(v); ok {
				a.WriteString(" " + side[1] + `="` + itoa(max(0, min(e, 51206400))) + `"`)
				break
			}
		}
	}
	switch look.draw("textarea-vertical-align") {
	case "top":
		a.WriteString(` anchor="t"`)
	case "middle":
		a.WriteString(` anchor="ctr"`)
	case "bottom":
		a.WriteString(` anchor="b"`)
	}
	fit := ""
	switch {
	case look.graphic(odf.NSStyle, "shrink-to-fit") == "true", look.draw("fit-to-size") == "true",
		look.draw("fit-to-size") == "shrink-to-fit":
		fit = "<a:normAutofit/>"
	case look.draw("auto-grow-height") == "true":
		fit = "<a:spAutoFit/>"
	}
	if fit == "" {
		return "<a:bodyPr" + a.String() + "/>"
	}
	return "<a:bodyPr" + a.String() + ">" + fit + "</a:bodyPr>"
}

// style writes the fill, line and shadow of a shape.
func (t *tree) style(look cascade) (string, error) {
	fill, err := t.fill(look, "graphic-properties")
	if err != nil {
		return "", err
	}
	return fill + t.line(look) + shadow(look), nil
}

// fill writes the fill that graphic or drawing-page properties state
// (Part 3, 20), "" when they state none.
func (t *tree) fill(look cascade, element string) (string, error) {
	get := func(space, local string) string {
		v, _ := look.get(element, space, local)
		return v
	}
	alpha := int64(-1)
	if v, ok := percent(get(odf.NSDraw, "opacity")); ok {
		alpha = max(0, min(v, 100000))
	}
	switch get(odf.NSDraw, "fill") {
	case "none":
		return "<a:noFill/>", nil
	case "solid":
		c, ok := rgb(get(odf.NSDraw, "fill-color"))
		if !ok {
			return "", nil
		}
		return solidXML(c, alpha), nil
	case "gradient":
		g, ok := t.r.s.named[[2]string{"gradient", get(odf.NSDraw, "fill-gradient-name")}]
		if !ok {
			t.r.defect("missing-gradient", "a shape names a gradient the file does not have")
			return "", nil
		}
		return gradient(g, alpha), nil
	case "bitmap":
		n, ok := t.r.s.named[[2]string{"fill-image", get(odf.NSDraw, "fill-image-name")}]
		if !ok {
			t.r.defect("missing-fill-image", "a shape names a picture the file does not have")
			return "", nil
		}
		id, err := t.embed(n)
		if err != nil || id == "" {
			return "", err
		}
		mode := "<a:stretch><a:fillRect/></a:stretch>"
		if get(odf.NSStyle, "repeat") == "repeat" {
			mode = "<a:tile/>"
		}
		return `<a:blipFill><a:blip r:embed="` + id + `"/>` + mode + "</a:blipFill>", nil
	case "hatch":
		t.r.lose("hatches", "a hatched fill became a plain one")
		if c, ok := rgb(get(odf.NSDraw, "fill-color")); ok {
			return solidXML(c, alpha), nil
		}
		return "<a:noFill/>", nil
	}
	return "", nil
}

// gradient converts draw:gradient (Part 3, 16.40.1). Its angle turns
// anticlockwise from a gradient that runs from the top down.
func gradient(g markup.Node, alpha int64) string {
	start, ok := rgb(attr(g, odf.NSDraw, "start-color"))
	if !ok {
		start = "000000"
	}
	end, ok := rgb(attr(g, odf.NSDraw, "end-color"))
	if !ok {
		end = "FFFFFF"
	}
	stop := func(pos int, c string) string {
		return `<a:gs pos="` + strconv.Itoa(pos) + `">` + colorXML(c, alpha) + "</a:gs>"
	}
	angle := 0.0
	v := attr(g, odf.NSDraw, "angle")
	if d, ok := strings.CutSuffix(v, "deg"); ok {
		angle, _ = strconv.ParseFloat(d, 64)
	} else if n, err := strconv.ParseFloat(v, 64); err == nil {
		angle = n / 10
	}
	if math.IsNaN(angle) || math.IsInf(angle, 0) {
		angle = 0
	}
	lin := (int64(math.Round(math.Mod(90-angle, 360)*60000)) + 21600000) % 21600000
	stops, shade := stop(0, start)+stop(100000, end), `<a:lin ang="`+itoa(lin)+`" scaled="0"/>`
	switch attr(g, odf.NSDraw, "style") {
	case "axial":
		stops = stop(0, end) + stop(50000, start) + stop(100000, end)
	case "radial", "ellipsoid", "square", "rectangular":
		stops = stop(0, end) + stop(100000, start)
		shade = `<a:path path="circle"><a:fillToRect l="50000" t="50000" r="50000" b="50000"/></a:path>`
	}
	return "<a:gradFill><a:gsLst>" + stops + "</a:gsLst>" + shade + "</a:gradFill>"
}

var arrows = map[string]string{"Arrow": "triangle", "Triangle": "triangle", "Stealth Arrow": "stealth",
	"Diamond": "diamond", "Oval": "oval", "Circle": "oval", "Open Arrow": "arrow", "Line Arrow": "arrow"}

func (t *tree) line(look cascade) string {
	kind := look.draw("stroke")
	ends := ""
	for _, e := range [...][2]string{{"start", "headEnd"}, {"end", "tailEnd"}} {
		if name := look.draw("marker-" + e[0]); name != "" {
			shape := arrows[odf.DecodeName(name)]
			if shape == "" {
				shape = "triangle"
			}
			ends += "<a:" + e[1] + ` type="` + shape + `"/>`
		}
	}
	switch kind {
	case "none":
		return "<a:ln><a:noFill/></a:ln>"
	case "":
		if ends == "" {
			return ""
		}
	}
	a := ""
	width, ok := lengthEMU(look.graphic(odf.NSSVG, "stroke-width"))
	if ok {
		a = ` w="` + itoa(max(0, min(width, 20116800))) + `"`
	}
	c, ok := rgb(look.graphic(odf.NSSVG, "stroke-color"))
	if !ok {
		c = "000000"
	}
	alpha := int64(-1)
	if v, ok := percent(look.graphic(odf.NSSVG, "stroke-opacity")); ok {
		alpha = max(0, min(v, 100000))
	}
	dash := "solid"
	if kind == "dash" {
		dash = "dash"
		d := t.r.s.named[[2]string{"stroke-dash", look.draw("stroke-dash")}]
		first := attr(d, odf.NSDraw, "dots1-length")
		switch length, ok := lengthEMU(first); {
		case attr(d, odf.NSDraw, "dots2") != "" && attr(d, odf.NSDraw, "dots2") != "0":
			dash = "dashDot"
		case ok && length <= max(width, 12700)*3/2:
			dash = "sysDot"
		case strings.HasSuffix(first, "%"):
			if v, _ := percent(first); v <= 100000 {
				dash = "sysDot"
			}
		}
	}
	return "<a:ln" + a + ">" + solidXML(c, alpha) + `<a:prstDash val="` + dash + `"/>` + ends + "</a:ln>"
}

func shadow(look cascade) string {
	if look.draw("shadow") != "visible" {
		return ""
	}
	x, y := float64(emu(look.draw("shadow-offset-x"))), float64(emu(look.draw("shadow-offset-y")))
	c, ok := rgb(look.draw("shadow-color"))
	if !ok {
		c = "808080"
	}
	alpha := int64(-1)
	if v, ok := percent(look.draw("shadow-opacity")); ok {
		alpha = max(0, min(v, 100000))
	}
	dist := int64(min(math.Hypot(x, y), 2147483647))
	dir := (int64(math.Round(float64(math.Atan2(y, x)*180/math.Pi)*60000)) + 21600000) % 21600000
	blur := max(0, min(emu(look.draw("shadow-blur")), 2147483647))
	return `<a:effectLst><a:outerShdw blurRad="` + itoa(blur) + `" dist="` + itoa(dist) + `" dir="` + itoa(dir) +
		`" algn="tl" rotWithShape="0">` + colorXML(c, alpha) + "</a:outerShdw></a:effectLst>"
}

// pictureType tells the formats a presentation holds by their first bytes.
func pictureType(data []byte) (ext, contentType string) {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n")):
		return "png", "image/png"
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return "jpeg", "image/jpeg"
	case bytes.HasPrefix(data, []byte("GIF8")):
		return "gif", "image/gif"
	case bytes.HasPrefix(data, []byte("BM")):
		return "bmp", "image/bmp"
	case bytes.HasPrefix(data, []byte("II*\x00")), bytes.HasPrefix(data, []byte("MM\x00*")):
		return "tiff", "image/tiff"
	case len(data) > 44 && bytes.Equal(data[40:44], []byte(" EMF")):
		return "emf", "image/x-emf"
	case bytes.HasPrefix(data, []byte{0xD7, 0xCD, 0xC6, 0x9A}):
		return "wmf", "image/x-wmf"
	case bytes.Contains(data[:min(len(data), 1000)], []byte("<svg")):
		return "svg", "image/svg+xml"
	}
	return "", ""
}

// embed relates the part being built to the picture of a draw:image or
// draw:fill-image and returns the id, "" when there is no picture to keep.
func (t *tree) embed(n markup.Node) (string, error) {
	r := t.r
	href := attr(n, odf.NSXLink, "href")
	var data []byte
	key := ""
	switch {
	case href != "":
		if strings.Contains(href, ":") || strings.HasPrefix(href, "/") || strings.HasPrefix(href, "..") {
			r.lose("linked-pictures", "a linked picture was left out; nothing is fetched")
			return "", nil
		}
		key = strings.TrimPrefix(href, "./")
		if p := r.media[key]; p != nil {
			return t.r.relate(t.part, "image", p)
		}
		if !r.p.Has(key) {
			r.defect("missing-picture", "a picture is not in the package")
			return "", nil
		}
		var err error
		if data, err = r.p.Read(key); err != nil {
			return "", err
		}
	default:
		encoded := n.Child(odf.NSOffice, "binary-data")
		if encoded.IsZero() {
			return "", nil
		}
		var err error
		data, err = base64.StdEncoding.DecodeString(strings.Join(strings.Fields(encoded.Text()), ""))
		if err != nil {
			r.defect("bad-picture-data", "the data of a picture is not base64")
			return "", nil
		}
		sum := sha256.Sum256(data)
		key = string(sum[:])
		if p := r.media[key]; p != nil {
			return t.r.relate(t.part, "image", p)
		}
	}
	ext, contentType := pictureType(data)
	if ext == "" {
		r.lose("pictures", "a picture of a format PowerPoint cannot hold was left out")
		return "", nil
	}
	if int64(r.spent)+int64(len(data)) > r.c.lim.MaxPartSize {
		return "", limits.Exceeded("MaxPartSize", r.c.lim.MaxPartSize, diag.Location{Part: odf.ContentPart})
	}
	r.spent += len(data)
	r.images++
	p, err := r.pkg.Add("/ppt/media/image"+strconv.Itoa(r.images)+"."+ext, contentType, data)
	if err != nil {
		return "", err
	}
	r.media[key] = p
	return t.r.relate(t.part, "image", p)
}

func (t *tree) picture(n markup.Node, images []markup.Node, class string) (box, bool, error) {
	id := ""
	blip := ""
	// The images are alternatives; the first that can be held is used, and a
	// vector picture brings the next along for readers that need it.
	for _, image := range images {
		var err error
		if id, err = t.embed(image); err != nil {
			return box{}, false, err
		}
		if id != "" {
			blip = `<a:blip r:embed="` + id + `"/>`
			break
		}
	}
	if blip == "" {
		return box{}, false, nil
	}
	b := t.bounds(n)
	shape, _, _ := t.look(n)
	full := join(shape, t.r.s.defaults("graphic"))
	if m := full.graphic(odf.NSStyle, "mirror"); strings.Contains(m, "horizontal") {
		b.flipH = true
	}
	if clip := full.graphic(odf.NSFO, "clip"); clip != "" && strings.ContainsAny(clip, "123456789") {
		t.r.lose("cropping", "a cropped picture is shown whole")
	}
	number := t.number(n)
	name, err := t.cNvPr(n, number, "Picture")
	if err != nil {
		return box{}, false, err
	}
	ph := ""
	if class != "" {
		ph = t.placeholder(class, b)
	}
	line := t.line(full)
	t.out.WriteString("<p:pic><p:nvPicPr>" + name + `<p:cNvPicPr><a:picLocks noChangeAspect="1"/></p:cNvPicPr><p:nvPr>` + ph +
		"</p:nvPr></p:nvPicPr><p:blipFill>" + blip + "<a:stretch><a:fillRect/></a:stretch></p:blipFill><p:spPr>" +
		b.xfrm("a:xfrm") + `<a:prstGeom prst="rect"><a:avLst/></a:prstGeom>` + line + shadow(full) + "</p:spPr></p:pic>")
	return b, true, nil
}

// connector converts draw:line and draw:connector.
func (t *tree) connector(n markup.Node) (box, bool, error) {
	b := t.bounds(n)
	preset := "line"
	links := ""
	if n.LocalName() == "connector" {
		switch attr(n, odf.NSDraw, "type") {
		case "line":
			preset = "straightConnector1"
		case "curve":
			preset = "curvedConnector3"
		default:
			preset = "bentConnector3"
		}
		for _, end := range [...][2]string{{"start", "a:stCxn"}, {"end", "a:endCxn"}} {
			id, ok := t.ids[attr(n, odf.NSDraw, end[0]+"-shape")]
			if !ok {
				continue
			}
			// Glue points count clockwise from the top (Part 3, 19.214),
			// the sites of a rectangle the other way.
			site, _ := strconv.Atoi(attr(n, odf.NSDraw, end[0]+"-glue-point"))
			site = max(0, min(site, 1000))
			if site == 1 || site == 3 {
				site = 4 - site
			}
			links += "<" + end[1] + ` id="` + itoa(id) + `" idx="` + itoa(int64(site)) + `"/>`
		}
	}
	if n.LocalName() == "measure" {
		t.r.lose("measures", "a dimension line became a plain one")
	}
	number := t.number(n)
	name, err := t.cNvPr(n, number, "Connector")
	if err != nil {
		return box{}, false, err
	}
	shape, textStyle, _ := t.look(n)
	full := join(shape, t.r.s.defaults("graphic"))
	style, err := t.style(full)
	if err != nil {
		return box{}, false, err
	}
	if !n.Child(odf.NSText, "p").IsZero() {
		words, err := t.body("p:txBody", &text{t: t, shape: shape, box: textStyle}, "<a:bodyPr/>", n)
		if err != nil {
			return box{}, false, err
		}
		if strings.Contains(words, "<a:t>") {
			t.r.lose("connector-text", "the text of a line was left out")
		}
	}
	t.out.WriteString("<p:cxnSp><p:nvCxnSpPr>" + name + "<p:cNvCxnSpPr>" + links + "</p:cNvCxnSpPr><p:nvPr/></p:nvCxnSpPr><p:spPr>" +
		b.xfrm("a:xfrm") + `<a:prstGeom prst="` + preset + `"><a:avLst/></a:prstGeom>` + style + "</p:spPr></p:cxnSp>")
	return b, true, nil
}

// LibreOffice's names for presets that it does not write with the ooxml-
// prefix.
var named = map[string]string{"rectangle": "rect", "round-rectangle": "roundRect", "ellipse": "ellipse",
	"diamond": "diamond", "isosceles-triangle": "triangle", "right-triangle": "rtTriangle",
	"right-arrow": "rightArrow", "left-arrow": "leftArrow", "up-arrow": "upArrow", "down-arrow": "downArrow",
	"flowchart-process": "flowChartProcess", "flowchart-decision": "flowChartDecision", "hexagon": "hexagon",
	"parallelogram": "parallelogram", "trapezoid": "trapezoid", "octagon": "octagon", "cross": "plus"}

func preset(name string, guides string) string {
	return `<a:prstGeom prst="` + name + `"><a:avLst>` + guides + "</a:avLst></a:prstGeom>"
}

func guide(name string, v int64) string {
	return `<a:gd name="` + name + `" fmla="val ` + itoa(v) + `"/>`
}

// geometry returns the outline of a shape, and whether it is mirrored.
func (t *tree) geometry(n markup.Node, b box) (xml string, flipH, flipV bool) {
	switch n.LocalName() {
	case "rect", "caption":
		radius := emu(attr(n, odf.NSDraw, "corner-radius"))
		if radius == 0 {
			radius = emu(attr(n, odf.NSSVG, "rx"))
		}
		if n.LocalName() == "caption" {
			t.r.lose("captions", "the pointer of a caption was left out")
		}
		if side := min(b.cx, b.cy); radius > 0 && side > 0 {
			return preset("roundRect", guide("adj", min(50000, int64(math.Round(float64(radius)*100000/float64(side)))))), false, false
		}
	case "ellipse", "circle":
		kind := map[string]string{"section": "pie", "arc": "arc", "cut": "chord"}[attr(n, odf.NSDraw, "kind")]
		if kind == "" {
			return preset("ellipse", ""), false, false
		}
		// ODF angles turn anticlockwise, those of DrawingML clockwise.
		angle := func(local string) int64 {
			v, err := strconv.ParseFloat(strings.TrimSuffix(attr(n, odf.NSDraw, local), "deg"), 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
				v = 0
			}
			return (int64(math.Round(math.Mod(-v, 360)*60000)) + 21600000) % 21600000
		}
		return preset(kind, guide("adj1", angle("end-angle"))+guide("adj2", angle("start-angle"))), false, false
	case "polygon", "polyline", "path":
		if xml, ok := pathGeometry(n); ok {
			return xml, false, false
		}
		t.r.defect("bad-path", "the outline of a shape cannot be read")
	case "regular-polygon":
		corners, _ := strconv.Atoi(attr(n, odf.NSDraw, "corners"))
		name := map[int]string{3: "triangle", 5: "pentagon", 6: "hexagon", 8: "octagon"}[corners]
		if name != "" && attr(n, odf.NSDraw, "concave") != "true" {
			return preset(name, ""), false, false
		}
		t.r.lose("shapes", "a polygon became a rectangle")
	case "custom-shape":
		g := n.Child(odf.NSDraw, "enhanced-geometry")
		kind := attr(g, odf.NSDraw, "type")
		flipH, flipV = attr(g, odf.NSDraw, "mirror-horizontal") == "true", attr(g, odf.NSDraw, "mirror-vertical") == "true"
		modifiers := strings.Fields(attr(g, odf.NSDraw, "modifiers"))
		if name, ok := strings.CutPrefix(kind, "ooxml-"); ok {
			if names, known := drawing.AdjustNames(name); known {
				// The modifiers are the adjust values in the order of the
				// preset's guides.
				var guides strings.Builder
				for i, v := range modifiers {
					f, err := strconv.ParseFloat(v, 64)
					if err != nil || math.IsNaN(f) || i >= len(names) {
						break
					}
					guides.WriteString(guide(names[i], int64(math.Round(max(-1e12, min(f, 1e12))))))
				}
				return preset(name, guides.String()), flipH, flipV
			}
		}
		if name := named[kind]; name != "" {
			// LibreOffice's rounded rectangle states its radius in units of
			// its view box.
			if name == "roundRect" && len(modifiers) > 0 {
				if f, err := strconv.ParseFloat(modifiers[0], 64); err == nil && f >= 0 && f <= 10800 {
					return preset(name, guide("adj", int64(math.Round(f*100000/21600)))), flipH, flipV
				}
			}
			return preset(name, ""), flipH, flipV
		}
		if xml, ok := enhancedGeometry(g); ok {
			return xml, flipH, flipV
		}
		t.r.lose("shapes", "a custom shape became a rectangle")
	}
	return preset("rect", ""), flipH, flipV
}

// sp converts a shape with its own geometry and text.
func (t *tree) sp(n markup.Node) (box, bool, error) {
	b := t.bounds(n)
	geometry, flipH, flipV := t.geometry(n, b)
	b.flipH, b.flipV = b.flipH != flipH, b.flipV != flipV
	number := t.number(n)
	name, err := t.cNvPr(n, number, "Shape")
	if err != nil {
		return box{}, false, err
	}
	ph := ""
	if class := attr(n, odf.NSPresentation, "class"); class != "" && !t.master {
		ph = t.placeholder(class, b)
	}
	shape, textStyle, outline := t.look(n)
	full := join(shape, t.r.s.defaults("graphic"))
	style, err := t.style(full)
	if err != nil {
		return box{}, false, err
	}
	if n.LocalName() == "polyline" {
		style = "<a:noFill/>" + t.line(full) + shadow(full)
	}
	body, err := t.body("p:txBody", &text{t: t, shape: shape, box: textStyle, outline: outline}, bodyProps(full), n)
	if err != nil {
		return box{}, false, err
	}
	t.out.WriteString("<p:sp><p:nvSpPr>" + name + "<p:cNvSpPr/><p:nvPr>" + ph + "</p:nvPr></p:nvSpPr><p:spPr>" +
		b.xfrm("a:xfrm") + geometry + style + "</p:spPr>" + body + "</p:sp>")
	return b, true, nil
}
