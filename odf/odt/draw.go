package odt

import (
	"bytes"
	"encoding/base64"
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/internal/odfchart"
)

type media struct {
	name, contentType string
	data              []byte
}

const (
	nsA   = "http://schemas.openxmlformats.org/drawingml/2006/main"
	nsC   = "http://schemas.openxmlformats.org/drawingml/2006/chart"
	nsPic = "http://schemas.openxmlformats.org/drawingml/2006/picture"
	nsWP  = "http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"
)

// pictureType tells the formats a WordprocessingML package holds by their
// first bytes.
func pictureType(data []byte) (ext, contentType string) {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n")):
		return "png", "image/png"
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return "jpg", "image/jpeg"
	case bytes.HasPrefix(data, []byte("GIF8")):
		return "gif", "image/gif"
	case bytes.HasPrefix(data, []byte("BM")):
		return "bmp", "image/bmp"
	case bytes.HasPrefix(data, []byte("II*\x00")), bytes.HasPrefix(data, []byte("MM\x00*")):
		return "tif", "image/tiff"
	case len(data) > 44 && bytes.Equal(data[40:44], []byte(" EMF")):
		return "emf", "image/x-emf"
	case bytes.HasPrefix(data, []byte{0xD7, 0xCD, 0xC6, 0x9A}):
		return "wmf", "image/x-wmf"
	}
	return "", ""
}

// picture adds the data of a draw:image to the package and returns its index,
// or false when there is nothing to show.
func (r *reader) picture(n markup.Node) (int, bool, error) {
	var key string
	var data []byte
	href := attr(n, odf.NSXLink, "href")
	switch {
	case href != "":
		if strings.Contains(href, ":") || strings.HasPrefix(href, "/") || strings.HasPrefix(href, "..") {
			r.lose("linked-images", "a linked picture was left out; nothing is fetched")
			return 0, false, nil
		}
		key = strings.TrimPrefix(href, "./")
		if i, ok := r.mediaByName[key]; ok {
			return i, true, nil
		}
		if !r.p.Has(key) {
			r.defect("missing-picture", "the picture "+key+" is not in the package")
			return 0, false, nil
		}
		var err error
		if data, err = r.p.Read(key); err != nil {
			return 0, false, err
		}
	default:
		encoded := n.Child(odf.NSOffice, "binary-data")
		if encoded.IsZero() {
			return 0, false, nil
		}
		var err error
		data, err = base64.StdEncoding.DecodeString(strings.Join(strings.Fields(encoded.Text()), ""))
		if err != nil {
			r.defect("bad-picture-data", "the data of a picture is not base64")
			return 0, false, nil
		}
	}
	ext, contentType := pictureType(data)
	if ext == "" {
		r.lose("pictures", "a picture of a format Word cannot hold was left out")
		return 0, false, nil
	}
	if err := r.grow(len(data)); err != nil {
		return 0, false, err
	}
	i := len(r.media)
	r.media = append(r.media, media{"image" + strconv.Itoa(i+1) + "." + ext, contentType, data})
	if key != "" {
		r.mediaByName[key] = i
	}
	return i, true, nil
}

// drawing writes a frame or shape at its anchor.
func (w *inline) drawing(n markup.Node, st runState, depth int) error {
	r := w.s.r
	if depth > maxDepth {
		r.lose("nesting", "content nested too deeply was left out")
		return nil
	}
	switch n.LocalName() {
	case "a", "g":
		if n.LocalName() == "g" {
			r.lose("shapes", "the geometry of a group of shapes was left out")
		}
		for c := range n.Elements() {
			if c.NamespaceURI() == odf.NSDraw {
				if err := w.drawing(c, st, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	case "frame":
	default:
		r.lose("shapes", "the geometry of a shape was left out")
		if n.Child(odf.NSText, "p").IsZero() {
			return nil
		}
		return w.textBox(n, n, st, depth)
	}
	if box := n.Child(odf.NSDraw, "text-box"); !box.IsZero() {
		return w.textBox(n, box, st, depth)
	}
	if x := n.Child(odf.NSDraw, "object"); !x.IsZero() {
		if done, err := w.chart(n, x, st); done || err != nil {
			return err
		}
	}
	object := !n.Child(odf.NSDraw, "object").IsZero() || !n.Child(odf.NSDraw, "object-ole").IsZero()
	if object {
		r.lose("embedded-objects", "an embedded object keeps only its preview picture")
	}
	for c := range n.Elements() {
		if !c.Is(odf.NSDraw, "image") {
			continue
		}
		i, ok, err := r.picture(c)
		if err != nil {
			return err
		}
		if ok {
			w.child(st, r.pictureXML(n, w.s.part, i))
			return nil
		}
	}
	return nil
}

func (r *reader) pictureXML(frame markup.Node, p *part, i int) string {
	id, name, size := r.frameSize(frame, 914400, 914400, "Picture ")
	rel := p.relate("image", "media/"+r.media[i].name, false)
	graphic := `<a:graphic xmlns:a="` + nsA + `"><a:graphicData uri="` + nsPic + `"><pic:pic xmlns:pic="` + nsPic + `"><pic:nvPicPr>` +
		element("pic:cNvPr", "id", "0", "name", name) + `<pic:cNvPicPr/></pic:nvPicPr><pic:blipFill>` +
		element("a:blip", "r:embed", rel) + `<a:stretch><a:fillRect/></a:stretch></pic:blipFill><pic:spPr><a:xfrm><a:off x="0" y="0"/>` +
		element("a:ext", size...) + `</a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></pic:spPr></pic:pic></a:graphicData></a:graphic>`
	return anchored(frame, id, name, size, graphic)
}

// frameSize gives a frame an id, a name and the cx and cy of its extent.
func (r *reader) frameSize(frame markup.Node, width, height int64, kind string) (id, name string, size []string) {
	cx, cy := emu(attr(frame, odf.NSSVG, "width")), emu(attr(frame, odf.NSSVG, "height"))
	if cx == 0 || cy == 0 {
		cx, cy = width, height
	}
	id = r.id()
	name = attr(frame, odf.NSDraw, "name")
	if name == "" {
		name = kind + id
	}
	return id, name, []string{"cx", strconv.FormatInt(cx, 10), "cy", strconv.FormatInt(cy, 10)}
}

// anchored places a graphic in the line or at the anchor of its frame.
func anchored(frame markup.Node, id, name string, size []string, graphic string) string {
	doc := []string{"id", id, "name", name}
	if descr := frame.Child(odf.NSSVG, "desc").Text(); descr != "" {
		doc = append(doc, "descr", descr)
	}
	if title := frame.Child(odf.NSSVG, "title").Text(); title != "" {
		doc = append(doc, "title", title)
	}
	anchor := attr(frame, odf.NSText, "anchor-type")
	if anchor == "as-char" {
		return `<w:drawing><wp:inline xmlns:wp="` + nsWP + `" distT="0" distB="0" distL="0" distR="0">` +
			element("wp:extent", size...) + element("wp:docPr", doc...) + graphic + `</wp:inline></w:drawing>`
	}
	horizontal, vertical := "column", "paragraph"
	if anchor == "page" {
		horizontal, vertical = "page", "page"
	}
	offset := func(v string) string {
		pt, _ := odf.ParseLength(v)
		return "<wp:posOffset>" + strconv.FormatInt(int64(math.Round(max(-40000, min(pt, 40000))*12700)), 10) + "</wp:posOffset>"
	}
	return `<w:drawing><wp:anchor xmlns:wp="` + nsWP + `" distT="0" distB="0" distL="114300" distR="114300" simplePos="0" ` +
		`relativeHeight="` + id + `" behindDoc="0" locked="0" layoutInCell="1" allowOverlap="1"><wp:simplePos x="0" y="0"/>` +
		`<wp:positionH relativeFrom="` + horizontal + `">` + offset(attr(frame, odf.NSSVG, "x")) + `</wp:positionH>` +
		`<wp:positionV relativeFrom="` + vertical + `">` + offset(attr(frame, odf.NSSVG, "y")) + `</wp:positionV>` +
		element("wp:extent", size...) + `<wp:wrapSquare wrapText="bothSides"/>` + element("wp:docPr", doc...) + graphic +
		`</wp:anchor></w:drawing>`
}

// chart writes the chart of a draw:object, and reports whether the object is
// one.
func (w *inline) chart(frame, object markup.Node, st runState) (bool, error) {
	r := w.s.r
	d, err := odfchart.Find(r.p, object)
	if err != nil {
		r.lose("charts", "a chart that cannot be read is left out")
		return false, nil
	}
	if d == nil {
		return false, nil
	}
	c, losses := d.Convert(false)
	for _, l := range losses {
		r.lose(l.Code, l.Message)
	}
	if c == nil {
		return false, nil
	}
	if err := r.grow(len(c.XML)); err != nil {
		return true, err
	}
	r.charts = append(r.charts, c)
	id, name, size := r.frameSize(frame, 5486400, 3200400, "Chart ")
	rel := w.s.part.relate("chart", "charts/chart"+strconv.Itoa(len(r.charts))+".xml", false)
	graphic := `<a:graphic xmlns:a="` + nsA + `"><a:graphicData uri="` + nsC + `"><c:chart xmlns:c="` + nsC +
		`" xmlns:r="` + nsR + `" r:id="` + rel + `"/></a:graphicData></a:graphic>`
	w.child(st, anchored(frame, id, name, size, graphic))
	return true, nil
}

// textBox writes the text of a box or shape as a VML text box.
func (w *inline) textBox(frame, content markup.Node, st runState, depth int) error {
	r := w.s.r
	box := r.newStory(w.s.part)
	if err := box.blocksOf(content, nil, depth+1); err != nil {
		return err
	}
	size := func(local string, fallback float64) string {
		v, ok := odf.ParseLength(attr(frame, odf.NSSVG, local))
		if !ok {
			v, ok = odf.ParseLength(attr(content, odf.NSFO, "min-"+local))
		}
		if !ok || v <= 0 {
			v = fallback
		}
		return strconv.FormatFloat(min(v, 40000), 'f', 2, 64) + "pt"
	}
	var b strings.Builder
	b.WriteString(`<w:pict><v:shape xmlns:v="urn:schemas-microsoft-com:vml" id="box` + r.id() + `" style="width:` +
		size("width", 144) + `;height:` + size("height", 72) + `"><v:textbox><w:txbxContent>`)
	b.WriteString(box.ended())
	b.WriteString(`</w:txbxContent></v:textbox></v:shape></w:pict>`)
	w.child(st, b.String())
	return nil
}
