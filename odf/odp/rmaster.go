package odp

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
)

const templateFormat = format.POTX

const groupStart = `<p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/>`

const colorMap = `<p:clrMap bg1="lt1" tx1="dk1" bg2="lt2" tx2="dk2" accent1="accent1" accent2="accent2" ` +
	`accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" hlink="hlink" folHlink="folHlink"/>`

// addMasters makes a slide master and its layout for each master page.
func (r *reader) addMasters(pages []markup.Node) error {
	used := map[string]bool{}
	for _, n := range pages {
		used[attr(n, odf.NSDraw, "master-page-name")] = true
	}
	var spare []markup.Node
	add := func(n markup.Node, name, shown string) error {
		m := &master{node: n, name: name, shown: shown, number: len(r.masters) + 1, index: map[string]int{}}
		var err error
		at := itoa(int64(m.number))
		if m.part, err = r.add("/ppt/slideMasters/slideMaster"+at+".xml", ct+"presentationml.slideMaster+xml"); err != nil {
			return err
		}
		if m.layout, err = r.add("/ppt/slideLayouts/slideLayout"+at+".xml", ct+"presentationml.slideLayout+xml"); err != nil {
			return err
		}
		th, err := r.pkg.Add("/ppt/theme/theme"+at+".xml", drawing.ThemeContentType, theme())
		if err != nil {
			return err
		}
		if _, err := r.relate(m.part, "theme", th); err != nil {
			return err
		}
		if _, err := r.relate(m.layout, "slideMaster", m.part); err != nil {
			return err
		}
		r.masters = append(r.masters, m)
		return nil
	}
	for st := range r.s.set.All() {
		if st.Family != odf.MasterPageFamily {
			continue
		}
		// A file with more master pages than it could use keeps the used ones.
		if len(r.masters) >= 100 && !used[st.Name] {
			spare = append(spare, st.Node)
			continue
		}
		if len(r.masters) >= 1000 {
			break
		}
		if err := add(st.Node, st.Name, st.DisplayName); err != nil {
			return err
		}
	}
	if len(spare) > 0 {
		r.lose("masters", "master pages that no slide uses were left out")
	}
	if len(r.masters) == 0 {
		r.defect("no-master-page", "the file has no master page")
		return add(markup.Node{}, "", "Default")
	}
	return nil
}

func (r *reader) tree(part *master) *tree {
	return &tree{r: r, part: part.part, master: true, next: 1, ids: map[string]int64{}}
}

// shapes converts the drawing elements of a page or master page.
func (t *tree) shapes(page markup.Node) error {
	t.identify(page)
	for c := range page.Elements() {
		if _, _, err := t.shape(c, 0); err != nil {
			return err
		}
		if err := t.r.grow(0); err != nil {
			return err
		}
	}
	return nil
}

// background is the p:bg that a drawing-page style states, "" for none.
func (t *tree) background(look cascade) (string, error) {
	fill, err := t.fill(look, "drawing-page-properties")
	if err != nil || fill == "" || fill == "<a:noFill/>" {
		return "", err
	}
	return "<p:bg><p:bgPr>" + fill + "<a:effectLst/></p:bgPr></p:bg>", nil
}

func footerBox(i int, w, h int64) box {
	x := [...]int64{w / 20, w / 3, w * 7 / 10}
	cx := [...]int64{w / 4, w / 3, w / 4}
	return box{x: x[i], y: h * 9 / 10, cx: cx[i], cy: h / 14}
}

// The footers of a page: the switch of its style, the class of the frame of
// the master page that shows it, and the placeholder it becomes.
var footers = [...]struct {
	show, class, kind, decl, use string
}{
	{"display-date-time", "date-time", "dt", "date-time-decl", "use-date-time-name"},
	{"display-footer", "footer", "ftr", "footer-decl", "use-footer-name"},
	{"display-page-number", "page-number", "sldNum", "", ""},
}

// footers adds the placeholders a page shows of its master page's footer, date
// and number (Part 3, 10.9).
func (t *tree) footers(s *slide, look cascade) error {
	r := t.r
	for i, f := range footers {
		if look.page(odf.NSPresentation, f.show) != "true" {
			continue
		}
		var frame markup.Node
		for c := range s.master.node.Elements() {
			if attr(c, odf.NSPresentation, "class") == f.class {
				frame = c
				break
			}
		}
		if frame.IsZero() {
			continue
		}
		var decl markup.Node
		if f.decl != "" {
			var ok bool
			if decl, ok = r.decls[[2]string{f.decl, attr(s.node, odf.NSPresentation, f.use)}]; !ok {
				continue
			}
		}
		// The text is formatted as the master page's frame says.
		master := t.master
		t.master = true
		shape, textStyle, _ := t.look(frame)
		format := r.s.chain("paragraph", attr(frame.Child(odf.NSDraw, "text-box").Child(odf.NSText, "p"), odf.NSText, "style-name"), true)
		full := join(shape, r.s.defaults("graphic"))
		props := r.runProps(join(format, textStyle, shape, r.s.defaults("graphic"), r.s.defaults("paragraph")), "")
		align := join(format, textStyle, shape).para(odf.NSFO, "text-align")
		b := t.bounds(frame)
		t.master = master
		if b.cx <= 0 || b.cy <= 0 {
			w, h := r.slideSize()
			b = footerBox(i, w, h)
		}
		field, words := "", decl.Text()
		switch {
		case f.kind == "sldNum":
			field, words = "slidenum", itoa(int64(t.page))
		case f.kind == "dt" && attr(decl, odf.NSPresentation, "source") == "current-date":
			field = "datetime1"
		}
		if err := r.grow(len(words) + len(props)); err != nil {
			return err
		}
		run := "<a:r>" + props + "<a:t>" + escape(words) + "</a:t></a:r>"
		if field != "" {
			run = `<a:fld id="{B6F15528-21DE-4FAA-801E-634DDDAF4B2B}" type="` + field + `">` + props + "<a:t>" + escape(words) + "</a:t></a:fld>"
		}
		p := "<a:p>"
		if code := map[string]string{"center": "ctr", "end": "r", "right": "r"}[align]; code != "" {
			p += `<a:pPr algn="` + code + `"/>`
		}
		t.next++
		t.out.WriteString("<p:sp><p:nvSpPr><p:cNvPr id=\"" + itoa(t.next) + `" name="` + escape(f.class) + ` placeholder"/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr>` +
			t.holder(f.kind, b) + "</p:nvPr></p:nvSpPr><p:spPr>" + b.xfrm("a:xfrm") + "</p:spPr><p:txBody>" + bodyProps(full) +
			"<a:lstStyle/>" + p + run + "</a:p></p:txBody></p:sp>")
	}
	return nil
}

func (r *reader) slide(s *slide) error {
	t := &tree{r: r, part: s.part, of: s.master, next: 1, ids: map[string]int64{}}
	for i, other := range r.slides {
		if other == s {
			t.page = i + 1
			break
		}
	}
	if err := t.shapes(s.node); err != nil {
		return err
	}
	look := join(r.s.chain("drawing-page", attr(s.node, odf.NSDraw, "style-name"), false), r.s.defaults("drawing-page"))
	if err := t.footers(s, look); err != nil {
		return err
	}
	bg, err := t.background(look)
	if err != nil {
		return err
	}
	attrs := ""
	if look.page(odf.NSPresentation, "visibility") == "hidden" {
		attrs += ` show="0"`
	}
	if look.page(odf.NSPresentation, "background-objects-visible") == "false" {
		attrs += ` showMasterSp="0"`
	}
	for c := range s.node.Elements() {
		if c.NamespaceURI() == "urn:oasis:names:tc:opendocument:xmlns:animation:1.0" {
			r.lose("animations", "animations were left out")
		}
	}
	if _, err := r.relate(s.part, "slideLayout", s.master.layout); err != nil {
		return err
	}
	name := ""
	if s.name != "" && !defaultName(s.name) {
		name = ` name="` + escape(s.name) + `"`
	}
	s.part.SetData(part("sld", attrs, "<p:cSld"+name+">"+bg+"<p:spTree>"+groupStart+t.out.String()+"</p:spTree></p:cSld>"+
		"<p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr>"+r.transition(look)))
	return r.notes(s)
}

// defaultName reports a name a program gives a page by itself.
func defaultName(name string) bool {
	number, ok := strings.CutPrefix(name, "page")
	_, err := strconv.Atoi(number)
	return ok && err == nil
}

// notes keeps the text of the notes page, to be added once the presentation
// stands.
func (r *reader) notes(s *slide) error {
	page := s.node.Child(odf.NSPresentation, "notes")
	for c := range page.Elements() {
		if attr(c, odf.NSPresentation, "class") != "notes" {
			continue
		}
		box := c.Child(odf.NSDraw, "text-box")
		if box.IsZero() {
			continue
		}
		t := &tree{r: r, next: 1, ids: map[string]int64{}}
		shape, textStyle, outline := t.look(c)
		var b strings.Builder
		n, err := (&text{t: t, shape: shape, box: textStyle, outline: outline, plain: true}).paragraphs(&b, box, -1, "", nil, 0)
		if err != nil {
			return err
		}
		var words []string
		for e := range box.Elements() {
			if e.Is(odf.NSText, "p") {
				line, err := r.plain(e, 0)
				if err != nil {
					return err
				}
				words = append(words, line)
			}
		}
		if n > 0 && strings.Contains(b.String(), "<a:t>") {
			s.notes, s.words = b.String(), strings.Join(words, "\n")
		}
		return nil
	}
	return nil
}

// Transitions by smil:type (Part 3, 19; SMIL 2.1, 12.8).
var transitions = map[string]string{"fade": "fade", "pushWipe": "push", "barWipe": "wipe", "slideWipe": "cover",
	"barnDoorWipe": "split", "dissolve": "dissolve", "randomBarWipe": "randomBar", "pinWheelWipe": "wheel",
	"checkerBoardWipe": "checker", "blindsWipe": "blinds"}

func (r *reader) transition(look cascade) string {
	kind := look.page("urn:oasis:names:tc:opendocument:xmlns:smil-compatible:1.0", "type")
	style := look.page(odf.NSPresentation, "transition-style")
	effect := transitions[kind]
	if effect == "" && strings.HasPrefix(style, "fade-from-") {
		effect = "wipe"
	}
	if effect == "" {
		if kind != "" || style != "" && style != "none" {
			r.lose("transitions", "a transition PowerPoint lacks was left out")
		}
		return ""
	}
	if style != "" && style != "none" && kind == "" {
		r.lose("transitions", "a transition was replaced by the closest one")
	}
	speed := map[string]string{"slow": ` spd="slow"`, "medium": ` spd="med"`}[look.page(odf.NSPresentation, "transition-speed")]
	return "<p:transition" + speed + "><p:" + effect + "/></p:transition>"
}

// writeMaster writes a master page: its own shapes, its background and the
// styles of its titles and outlines go to the master, and the placeholders its
// slides use to the layout.
func (r *reader) writeMaster(m *master) error {
	t := r.tree(m)
	if err := t.shapes(m.node); err != nil {
		return err
	}
	bg, err := t.background(join(r.s.chain("drawing-page", attr(m.node, odf.NSDraw, "style-name"), true), r.s.defaults("drawing-page")))
	if err != nil {
		return err
	}
	w, h := r.slideSize()
	boxes := map[string]box{"title": {x: w / 20, y: h / 25, cx: w * 9 / 10, cy: h / 6},
		"body": {x: w / 20, y: h / 4, cx: w * 9 / 10, cy: h * 3 / 5}}
	found := map[string]bool{}
	for c := range m.node.Elements() {
		kind := map[string]string{"title": "title", "outline": "body"}[attr(c, odf.NSPresentation, "class")]
		if kind != "" && !found[kind] {
			if b := t.bounds(c); b.cx > 0 && b.cy > 0 {
				boxes[kind], found[kind] = b, true
			}
		}
	}
	for _, p := range m.placeholders {
		kind := p.kind
		if (kind == "title" || kind == "body") && !found[kind] {
			boxes[kind], found[kind] = p.box, true
		}
	}
	sp := func(id int64, p placeholder) string {
		index := ""
		if p.index != 0 {
			index = ` idx="` + itoa(int64(p.index)) + `"`
		}
		return `<p:sp><p:nvSpPr><p:cNvPr id="` + itoa(id) + `" name="` + p.kind + ` placeholder ` + itoa(id) + `"/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr>` +
			`<p:nvPr><p:ph type="` + p.kind + `"` + index + "/></p:nvPr></p:nvSpPr><p:spPr>" + p.box.xfrm("a:xfrm") +
			"</p:spPr><p:txBody><a:bodyPr/><a:lstStyle/><a:p/></p:txBody></p:sp>"
	}
	var own strings.Builder
	own.WriteString(sp(t.next+1, placeholder{"title", 0, boxes["title"]}) + sp(t.next+2, placeholder{"body", 1, boxes["body"]}))

	levels := func(element string, names []string) (string, error) {
		var b strings.Builder
		b.WriteString("<p:" + element + ">")
		for i, name := range names {
			shape := r.s.chain("presentation", name, true)
			if shape == nil {
				continue
			}
			look := join(shape, r.s.defaults("graphic"), r.s.defaults("paragraph"))
			var in *item
			if element == "bodyStyle" {
				in = &item{}
			}
			props := r.paragraphProps(&text{t: t, shape: shape}, look, i, in)
			// A level of a list style is a:pPr under another name, with the
			// run properties inside.
			level := "a:lvl" + itoa(int64(i+1)) + "pPr"
			props = strings.Replace(props, ` lvl="`+itoa(int64(i))+`"`, "", 1)
			run := strings.Replace(strings.Replace(r.runProps(look, ""), "<a:rPr", "<a:defRPr", 1), "</a:rPr>", "</a:defRPr>", 1)
			if inner, ok := strings.CutSuffix(props, "</a:pPr>"); ok {
				props = inner + run + "</a:pPr>"
			} else {
				props = strings.TrimSuffix(props, "/>") + ">" + run + "</a:pPr>"
			}
			b.WriteString(strings.Replace(strings.Replace(props, "<a:pPr", "<"+level, 1), "</a:pPr>", "</"+level+">", 1))
		}
		b.WriteString("</p:" + element + ">")
		return b.String(), r.grow(b.Len())
	}
	titles, err := levels("titleStyle", []string{m.name + "-title"})
	if err != nil {
		return err
	}
	var names []string
	for i := range 9 {
		names = append(names, m.name+"-outline"+strconv.Itoa(i+1))
	}
	outline, err := levels("bodyStyle", names)
	if err != nil {
		return err
	}

	layoutID := itoa(1<<31 + 2*int64(m.number-1) + 1)
	rid, err := r.relate(m.part, "slideLayout", m.layout)
	if err != nil {
		return err
	}
	name := m.shown
	if name == "" {
		name = m.name
	}
	m.part.SetData(part("sldMaster", "", `<p:cSld name="`+escape(name)+`">`+bg+"<p:spTree>"+groupStart+t.out.String()+own.String()+
		"</p:spTree></p:cSld>"+colorMap+`<p:sldLayoutIdLst><p:sldLayoutId id="`+layoutID+`" r:id="`+rid+`"/></p:sldLayoutIdLst>`+
		"<p:txStyles>"+titles+outline+"<p:otherStyle/></p:txStyles>"))
	var holders strings.Builder
	for i, p := range m.placeholders {
		holders.WriteString(sp(int64(i)+2, p))
	}
	m.layout.SetData(part("sldLayout", ` preserve="1"`, `<p:cSld name="`+escape(name)+`"><p:spTree>`+groupStart+holders.String()+
		"</p:spTree></p:cSld><p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr>"))
	return nil
}
