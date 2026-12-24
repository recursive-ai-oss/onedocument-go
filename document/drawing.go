package document

import (
	"encoding/binary"
	"iter"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// Offset places one edge of a floating drawing.
type Offset struct {
	// RelativeFrom names what the position is measured from, such as "page",
	// "margin", "column", "paragraph" or "line".
	RelativeFrom string
	// Align is an alignment such as "center" or "right"; when "" the Offset
	// applies.
	Align  string
	Offset EMU
}

// WrapKind says how text flows around a floating drawing.
type WrapKind uint8

// The wrapping kinds. An inline drawing has WrapInline.
const (
	WrapInline WrapKind = iota
	WrapNone
	WrapSquare
	WrapTight
	WrapThrough
	WrapTopAndBottom
)

// RelativeSize is a side of a floating drawing stated as a share of something on
// its page, as Word 2010 and later write it (wp14:sizeRelH and sizeRelV,
// [MS-DOCX]). The zero value is none, and the extent holds.
type RelativeSize struct {
	// RelativeFrom is what the share is of: "page", "margin", "insideMargin",
	// "outsideMargin", and for a width "leftMargin" or "rightMargin", for a
	// height "topMargin" or "bottomMargin".
	RelativeFrom string
	// Percent is the share in thousandths of a percent: 50000 is half. Zero or
	// less leaves the extent.
	Percent int
}

// Drawing is a DrawingML picture or shape in a run (wp:inline or wp:anchor).
type Drawing struct {
	// Floating reports an anchored drawing, positioned on the page rather
	// than set in the line.
	Floating bool
	// Width and Height are the extent of the drawing.
	Width, Height EMU
	// ID, Name and Description are those of its non-visual properties;
	// Description is the alternative text.
	ID          int
	Name, Title string
	Description string
	Hidden      bool

	// The rest applies to floating drawings.
	Horizontal, Vertical Offset
	// RelativeWidth and RelativeHeight, where set, take the place of Width and
	// Height on the page.
	RelativeWidth, RelativeHeight RelativeSize
	Wrap                          WrapKind
	// WrapText is the side text flows on: "bothSides", "left", "right" or
	// "largest".
	WrapText                                                 string
	DistanceTop, DistanceBottom, DistanceLeft, DistanceRight EMU
	BehindText, AllowOverlap, Locked, LayoutInCell           bool
	// ZOrder orders overlapping drawings.
	ZOrder uint32

	d    *Document
	part *opc.Part
	node markup.Node
}

// Node returns the wp:inline or wp:anchor element.
func (g Drawing) Node() markup.Node { return g.node }

func emuText(s string) EMU {
	var n int64
	neg := false
	for i, c := range strings.TrimSpace(s) {
		switch {
		case c == '-' && i == 0:
			neg = true
		case c >= '0' && c <= '9' && n < 1<<50:
			n = n*10 + int64(c-'0')
		default:
			return 0
		}
	}
	if neg {
		n = -n
	}
	return EMU(n)
}

func emuAttr(n markup.Node, name string) EMU {
	v, _ := n.Attr("", name)
	return emuText(v)
}

func boolAttr(n markup.Node, name string) bool {
	v, ok := n.Attr("", name)
	return ok && onOff(v)
}

func newDrawing(d *Document, part *opc.Part, drawing markup.Node) (Drawing, bool) {
	var n markup.Node
	for c := range kids(drawing) {
		if c.Is(nsWP, "inline") || c.Is(nsWP, "anchor") {
			n = c
			break
		}
	}
	if n.IsZero() {
		return Drawing{}, false
	}
	g := Drawing{d: d, part: part, node: n, Floating: n.LocalName() == "anchor",
		DistanceTop: emuAttr(n, "distT"), DistanceBottom: emuAttr(n, "distB"), DistanceLeft: emuAttr(n, "distL"), DistanceRight: emuAttr(n, "distR"),
		BehindText: boolAttr(n, "behindDoc"), AllowOverlap: boolAttr(n, "allowOverlap"), Locked: boolAttr(n, "locked"), LayoutInCell: boolAttr(n, "layoutInCell")}
	if h := emuAttr(n, "relativeHeight"); h > 0 && h <= 0xffffffff {
		g.ZOrder = uint32(h)
	}
	for c := range n.Elements() {
		switch {
		case c.Is(nsWP14, "sizeRelH"):
			g.RelativeWidth = relativeSize(c, "pctWidth")
		case c.Is(nsWP14, "sizeRelV"):
			g.RelativeHeight = relativeSize(c, "pctHeight")
		}
	}
	for c := range kids(n) {
		switch c.LocalName() {
		case "extent":
			g.Width, g.Height = emuAttr(c, "cx"), emuAttr(c, "cy")
		case "docPr":
			g.ID = int(emuAttr(c, "id"))
			g.Name, _ = c.Attr("", "name")
			g.Title, _ = c.Attr("", "title")
			g.Description, _ = c.Attr("", "descr")
			g.Hidden = boolAttr(c, "hidden")
		case "positionH":
			g.Horizontal = offsetOf(c)
		case "positionV":
			g.Vertical = offsetOf(c)
		case "wrapNone":
			g.Wrap = WrapNone
		case "wrapSquare":
			g.Wrap = WrapSquare
		case "wrapTight":
			g.Wrap = WrapTight
		case "wrapThrough":
			g.Wrap = WrapThrough
		case "wrapTopAndBottom":
			g.Wrap = WrapTopAndBottom
		}
		if strings.HasPrefix(c.LocalName(), "wrap") {
			g.WrapText, _ = c.Attr("", "wrapText")
		}
	}
	return g, true
}

const nsWP14 = "http://schemas.microsoft.com/office/word/2010/wordprocessingDrawing"

func relativeSize(n markup.Node, child string) RelativeSize {
	r := RelativeSize{}
	r.RelativeFrom, _ = n.Attr("", "relativeFrom")
	for c := range n.Elements() {
		if c.LocalName() == child {
			if v, err := strconv.Atoi(strings.TrimSpace(c.Text())); err == nil {
				r.Percent = v
			}
		}
	}
	return r
}

func offsetOf(n markup.Node) Offset {
	o := Offset{}
	o.RelativeFrom, _ = n.Attr("", "relativeFrom")
	for c := range kids(n) {
		switch c.LocalName() {
		case "align":
			o.Align = strings.TrimSpace(c.Text())
		case "posOffset":
			o.Offset = emuText(c.Text())
		}
	}
	return o
}

// ImageID returns the relationship id of the picture, "" if the drawing is not
// a picture. linked reports a picture that is referenced, not stored; it is
// never fetched.
func (g Drawing) ImageID() (id string, linked bool) {
	blip := g.blip()
	if blip.IsZero() {
		return "", false
	}
	if id, ok := blip.Attr(nsR, "embed"); ok {
		return id, false
	}
	id, ok := blip.Attr(nsR, "link")
	return id, ok
}

// blip is the first a:blip of the drawing. A picture inside a text box of the
// drawing is the box's, not this one's.
func (g Drawing) blip() markup.Node {
	stack := []markup.Node{g.node}
	for len(stack) > 0 {
		c := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if !isW(c, "txbxContent") {
			stack = pushKids(stack, c)
		}
		if c.Is(nsA, "blip") {
			return c
		}
	}
	return markup.Node{}
}

// Image returns the part holding the picture, or nil.
func (g Drawing) Image() *opc.Part {
	id, linked := g.ImageID()
	return imagePart(g.part, id, linked)
}

func imagePart(host *opc.Part, id string, linked bool) *opc.Part {
	if id == "" || linked {
		return nil
	}
	rels, err := host.Relationships()
	if err != nil {
		return nil
	}
	rel, ok := rels.ByID(id)
	if !ok {
		return nil
	}
	return rels.Part(rel)
}

// TextBoxes iterates over the stories of the text boxes of a DrawingItem or
// VMLItem: every box of the drawing, shape or group, in order, but not the
// boxes inside them. A box that the file holds twice, for newer and older
// readers, is yielded once. Other items have none.
func (i Item) TextBoxes() iter.Seq[*Story] {
	return func(yield func(*Story) bool) {
		if i.Kind != DrawingItem && i.Kind != VMLItem || !mayHoldBoxes(i.node) {
			return
		}
		for _, box := range findBoxes(i.node) {
			if !yield(&Story{container{i.d, i.part, box}, TextBoxStory, 0}) {
				return
			}
		}
	}
}

// TextBoxes iterates over the stories of the text boxes of the drawing.
func (g Drawing) TextBoxes() iter.Seq[*Story] {
	return func(yield func(*Story) bool) {
		for _, box := range findBoxes(g.node) {
			if !yield(&Story{container{g.d, g.part, box}, TextBoxStory, 0}) {
				return
			}
		}
	}
}

// imageInfo tells the type and pixel size of a picture from its header.
func imageInfo(b []byte) (ext, contentType string, w, h int, ok bool) {
	be, le := binary.BigEndian, binary.LittleEndian
	switch {
	case len(b) >= 24 && string(b[:8]) == "\x89PNG\r\n\x1a\n" && string(b[12:16]) == "IHDR":
		return "png", "image/png", int(be.Uint32(b[16:])), int(be.Uint32(b[20:])), true
	case len(b) >= 10 && (string(b[:6]) == "GIF87a" || string(b[:6]) == "GIF89a"):
		return "gif", "image/gif", int(le.Uint16(b[6:])), int(le.Uint16(b[8:])), true
	case len(b) >= 26 && string(b[:2]) == "BM":
		if le.Uint32(b[14:]) == 12 {
			return "bmp", "image/bmp", int(le.Uint16(b[18:])), int(le.Uint16(b[20:])), true
		}
		height := int(int32(le.Uint32(b[22:])))
		return "bmp", "image/bmp", int(int32(le.Uint32(b[18:]))), max(height, -height), true
	case len(b) >= 4 && b[0] == 0xff && b[1] == 0xd8:
		for i := 2; i+9 < len(b); {
			if b[i] != 0xff {
				break
			}
			m := b[i+1]
			switch {
			case m == 0xff:
				i++
				continue
			case m == 0x01 || m >= 0xd0 && m <= 0xd8:
				i += 2
				continue
			case m >= 0xc0 && m <= 0xcf && m != 0xc4 && m != 0xc8 && m != 0xcc:
				return "jpeg", "image/jpeg", int(be.Uint16(b[i+7:])), int(be.Uint16(b[i+5:])), true
			}
			i += 2 + int(be.Uint16(b[i+2:]))
		}
	}
	return "", "", 0, 0, false
}

// Picture describes an inline picture to add.
type Picture struct {
	// Data is a PNG, JPEG, GIF or BMP image. It is retained.
	Data []byte
	// Width and Height are the size shown. With one of them zero the picture
	// keeps its proportions; with both zero it shows at its pixel size at 96
	// dots per inch, made no wider than 6 inches.
	Width, Height EMU
	Description   string
}

// AddPicture appends a run holding an inline picture. The pixels are not
// decoded. It fails with [diag.ErrInvalid] if the data is not one of the
// supported image types.
func (p Paragraph) AddPicture(pic Picture) (Run, error) {
	ext, contentType, pw, ph, ok := imageInfo(pic.Data)
	if !ok || pw <= 0 || ph <= 0 || pic.Width < 0 || pic.Height < 0 {
		return Run{}, invalid("docx.picture", "not a PNG, JPEG, GIF or BMP picture, or a negative size")
	}
	w, h := pic.Width, pic.Height
	switch {
	case w == 0 && h == 0:
		w, h = EMU(pw)*9525, EMU(ph)*9525
		if limit := EMU(6 * 914400); w > limit {
			w, h = limit, EMU(float64(h)*float64(limit)/float64(w))
		}
	case w == 0:
		w = EMU(float64(h) * float64(pw) / float64(ph))
	case h == 0:
		h = EMU(float64(w) * float64(ph) / float64(pw))
	}
	x, err := p.d.index()
	if err != nil {
		return Run{}, err
	}
	// Ids are unique in the whole document.
	id := x.drawing + 1
	name := ""
	for i := 1; ; i++ {
		name = p.d.main.Name()[:strings.LastIndexByte(p.d.main.Name(), '/')+1] + "media/image" + itoa(i) + "." + ext
		if p.d.pkg.Part(name) == nil {
			break
		}
	}
	rels, err := p.part.Relationships()
	if err != nil {
		return Run{}, err
	}
	media, err := p.d.pkg.Add(name, contentType, pic.Data)
	if err != nil {
		return Run{}, err
	}
	rel := rels.Add(relBase+"image", media)
	cx, cy, sid := itoa(int(w)), itoa(int(h)), itoa(id)
	t := writer(p.node)
	xml := `<wp:inline xmlns:wp="` + nsWP + `" distT="0" distB="0" distL="0" distR="0"><wp:extent cx="` + cx + `" cy="` + cy + `"/>` +
		`<wp:docPr id="` + sid + `" name="Picture ` + sid + `" descr="` + markup.Escape(pic.Description) + `"/>` +
		`<a:graphic xmlns:a="` + nsA + `"><a:graphicData uri="` + nsPic + `"><pic:pic xmlns:pic="` + nsPic + `">` +
		`<pic:nvPicPr><pic:cNvPr id="` + sid + `" name="Picture ` + sid + `"/><pic:cNvPicPr/></pic:nvPicPr>` +
		`<pic:blipFill><a:blip xmlns:r="` + nsR + `" r:embed="` + markup.Escape(rel.ID) + `"/><a:stretch><a:fillRect/></a:stretch></pic:blipFill>` +
		`<pic:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="` + cx + `" cy="` + cy + `"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></pic:spPr>` +
		`</pic:pic></a:graphicData></a:graphic></wp:inline>`
	n, err := p.node.AppendXML(t.el("r", t.el("drawing", xml)))
	if err != nil {
		return Run{}, err
	}
	return Run{p, n}, nil
}
