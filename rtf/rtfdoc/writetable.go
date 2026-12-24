package rtfdoc

import (
	"bytes"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/dmlpicture"
	"recursiveai.org/go/onedocument/internal/imagehead"
	"recursiveai.org/go/onedocument/internal/vmlshape"
	"recursiveai.org/go/onedocument/opc"
)

// defaultCellMargin is Word's margin at each side of a cell, in twips.
const defaultCellMargin = 108

type writtenCell struct {
	column, span     int
	cell             document.LogicalCell
	first, continued bool
}

func (e *exporter) table(t document.Table, depth int) {
	w := e.w
	grid := t.Grid()
	logical := slices.Collect(t.Logical().Cells())
	var rows []document.Row
	for r := range t.Rows() {
		rows = append(rows, r)
	}
	// The cells of each row, those a vertical merge covers included.
	perRow := make([][]writtenCell, len(rows))
	columns := len(grid)
	for _, c := range logical {
		columns = max(columns, c.Column+c.Columns)
		for i := c.Row; i < c.Row+c.Rows && i < len(rows); i++ {
			if i >= 0 {
				perRow[i] = append(perRow[i], writtenCell{column: c.Column, span: c.Columns, cell: c,
					first: i == c.Row && c.Rows > 1, continued: i > c.Row})
			}
		}
	}
	if columns > 4096 {
		e.lose("rtf.table-size", diag.Omitted, "a table with too many columns is left out")
		return
	}
	// edges are the positions of the grid lines from the table's left side.
	edges := make([]int, columns+1)
	for i := range columns {
		width := 1440
		if i < len(grid) && grid[i] > 0 {
			width = int(grid[i])
		}
		edges[i+1] = edges[i] + width
	}
	f := t.Format()
	if f.StyleID != "" && f.StyleID != "TableNormal" {
		e.lose("rtf.table-style", diag.Approximated, "a table style is written as the formatting it gives")
	}
	for i, row := range rows {
		cells := perRow[i]
		if len(cells) == 0 {
			continue
		}
		slices.SortStableFunc(cells, func(a, b writtenCell) int { return a.column - b.column })
		definition := func() {
			e.rowDefinition(row, f, cells, edges)
		}
		if depth == 1 {
			definition()
			w.Newline()
		}
		for _, c := range cells {
			if c.continued {
				w.Word("pard")
				w.Word("plain")
				w.Word("intbl")
				w.WordParam("itap", depth)
				if depth == 1 {
					w.Word("cell")
				} else {
					w.Word("nestcell")
				}
				continue
			}
			blocks := slices.Collect(c.cell.Blocks())
			if len(blocks) == 0 {
				w.Word("pard")
				w.Word("intbl")
				w.WordParam("itap", depth)
				if depth == 1 {
					w.Word("cell")
				} else {
					w.Word("nestcell")
				}
				continue
			}
			e.blocks(blocks, flowContext{depth: depth})
		}
		if depth == 1 {
			w.Word("row")
		} else {
			w.OpenDestination("nesttableprops")
			definition()
			w.Word("nestrow")
			w.CloseGroup()
			w.OpenGroup()
			w.Word("nonesttables")
			w.Word("par")
			w.CloseGroup()
		}
		w.Newline()
	}
}

func (e *exporter) rowDefinition(row document.Row, f document.TableFormat, cells []writtenCell, edges []int) {
	w := e.w
	gap := defaultCellMargin
	if m := cells[0].cell.Format().MarginLeft; m >= 0 {
		gap = int(m)
	}
	left := int(f.Indent) - gap + edges[min(cells[0].column, len(edges)-1)]
	w.Word("trowd")
	w.WordParam("trgaph", gap)
	w.WordParam("trleft", left)
	switch f.Alignment.String() {
	case "center":
		w.Word("trqc")
	case "right", "end":
		w.Word("trqr")
	}
	if f.RightToLeft {
		w.Word("taprtl")
	}
	p := row.Direct()
	if p.Header.Or(false) {
		w.Word("trhdr")
	}
	if p.CantSplit.Or(false) {
		w.Word("trkeep")
	}
	if h, ok := p.Height.Get(); ok {
		if p.ExactHeight.Or(false) {
			h = -h
		}
		w.WordParam("trrh", int(h))
	}
	e.side("trbrdrt", f.BorderTop)
	e.side("trbrdrl", f.BorderLeft)
	e.side("trbrdrb", f.BorderBottom)
	e.side("trbrdrr", f.BorderRight)
	e.side("trbrdrh", f.BorderInsideHorizontal)
	e.side("trbrdrv", f.BorderInsideVertical)
	base := left - edges[min(cells[0].column, len(edges)-1)]
	for _, c := range cells {
		if c.first {
			w.Word("clvmgf")
		} else if c.continued {
			w.Word("clvmrg")
		}
		cf := c.cell.Format()
		switch cf.VerticalAlign {
		case "center":
			w.Word("clvertalc")
		case "bottom":
			w.Word("clvertalb")
		}
		e.side("clbrdrt", cf.BorderTop)
		e.side("clbrdrl", cf.BorderLeft)
		e.side("clbrdrb", cf.BorderBottom)
		e.side("clbrdrr", cf.BorderRight)
		if n := e.color(cf.Fill); n > 0 {
			w.WordParam("clcbpat", n)
		}
		w.WordParam("cellx", base+edges[min(c.column+c.span, len(edges)-1)])
	}
}

// textBox writes the text of a box as a shape of the size given in twips.
func (e *exporter) textBox(box *document.Story, width, height int) {
	if e.boxDepth >= maxBoxDepth {
		e.lose("rtf.text-box-depth", diag.Omitted, "the text of text boxes nested too deeply is left out")
		return
	}
	e.boxDepth++
	defer func() { e.boxDepth-- }()
	w := e.w
	e.lose("rtf.shape-position", diag.Approximated, "the anchor and wrapping of a text box are left out")
	w.OpenGroup()
	w.Word("shp")
	w.OpenDestination("shpinst")
	w.WordParam("shpleft", 0)
	w.WordParam("shptop", 0)
	w.WordParam("shpright", width)
	w.WordParam("shpbottom", height)
	shapeProperty(e, "shapeType", "202")
	w.OpenGroup()
	w.Word("shptxt")
	e.blocks(slices.Collect(box.Blocks()), flowContext{})
	w.CloseGroup()
	w.CloseGroup()
	w.CloseGroup()
}

// vml writes the pictures and text boxes of a VML shape, group or embedded
// object.
func (e *exporter) vml(it document.Item) {
	boxes := slices.Collect(it.TextBoxes())
	content := vmlshape.Read(it.Node())
	pictures := false
	for p := range it.VMLPictures() {
		pictures = true
		_, linked := p.ImageID()
		e.picture(picture{part: p.Image(), linked: linked, description: p.Description, floating: p.Floating,
			width: int(p.Width / 635), height: int(p.Height / 635), crop: p.Crop})
	}
	if content.Object && pictures {
		e.lose("rtf.ole-objects", diag.Approximated, "an embedded object is written as its preview picture")
	}
	if content.Others || !pictures && len(boxes) == 0 {
		e.lose("rtf.shape", diag.Omitted, "a VML shape or embedded object is left out")
	}
	for _, box := range boxes {
		// The box is in a v:textbox of the shape whose size it has.
		style, _ := box.Node().Parent().Parent().Attr("", "style")
		e.textBox(box, vmlTwips(style, "width", 144*20), vmlTwips(style, "height", 72*20))
	}
}

// vmlTwips reads a length of a VML style, in twips; def where there is none
// with a unit, as for the shapes of a group, which count in the group's own.
func vmlTwips(style, name string, def int) int {
	for property := range strings.SplitSeq(style, ";") {
		key, value, _ := strings.Cut(property, ":")
		if strings.TrimSpace(key) != name {
			continue
		}
		value = strings.TrimSpace(value)
		for unit, twips := range map[string]float64{"pt": 20, "in": 1440, "cm": 1440 / 2.54, "mm": 1440 / 25.4, "pc": 240, "px": 15} {
			if number, ok := strings.CutSuffix(value, unit); ok {
				if v, err := strconv.ParseFloat(number, 64); err == nil && v >= 0 && v <= 1e6 {
					return min(int(float64(v*twips)), 31680)
				}
			}
		}
	}
	return def
}

// drawing writes the pictures and text boxes of a drawing.
func (e *exporter) drawing(g document.Drawing) {
	boxes := slices.Collect(g.TextBoxes())
	content := dmlpicture.Read(g.Node())
	pictures := false
	for p := range g.Pictures() {
		pictures = true
		_, linked := p.ImageID()
		e.picture(picture{part: p.Image(), linked: linked, description: p.Description, floating: g.Floating,
			width: int(p.Width / 635), height: int(p.Height / 635), crop: p.Crop})
	}
	if content.Others || !pictures && len(boxes) == 0 {
		e.lose("rtf.shape", diag.Omitted, "a shape, chart or diagram is left out")
	}
	for _, box := range boxes {
		e.textBox(box, int(g.Width/635), int(g.Height/635))
	}
}

// picture is a picture to write, its size in twips.
type picture struct {
	part             *opc.Part
	linked, floating bool
	description      string
	width, height    int
	crop             [4]int
}

func (e *exporter) picture(p picture) {
	w := e.w
	if p.linked || p.part == nil {
		e.lose("rtf.picture", diag.Omitted, "a linked or missing picture is left out")
		return
	}
	// Every read of a part of a file expands it anew, so a picture is read once.
	data, ok := e.pictures[p.part]
	if !ok {
		var err error
		if data, err = p.part.Data(); err != nil {
			e.lose("rtf.picture", diag.Omitted, "a picture that cannot be read is left out")
			return
		}
		if e.pictures == nil {
			e.pictures = map[*opc.Part][]byte{}
		}
		e.pictures[p.part] = data
	}
	width, height, crop := p.width, p.height, p.crop
	info, known := imagehead.Read(data)
	if known && (width <= 0 || height <= 0) {
		// A shape that states no size shows its picture at 96 pixels to the inch.
		width, height = min(info.Width, 2000)*15, min(info.Height, 2000)*15
	}
	var kind string
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG")):
		kind = "pngblip"
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8}):
		kind = "jpegblip"
	case len(data) > 44 && bytes.HasPrefix(data, []byte{1, 0, 0, 0}) && string(data[40:44]) == " EMF":
		kind = "emfblip"
	case len(data) > 22 && bytes.HasPrefix(data, []byte{0xD7, 0xCD, 0xC6, 0x9A}):
		kind, data = "wmetafile", data[22:] // without the placeable header
	case len(data) > 4 && (bytes.HasPrefix(data, []byte{1, 0, 9, 0}) || bytes.HasPrefix(data, []byte{2, 0, 9, 0})):
		kind = "wmetafile"
	case len(data) > 14 && bytes.HasPrefix(data, []byte("BM")):
		kind, data = "dibitmap", data[14:] // without the file header
	default:
		e.lose("rtf.picture-format", diag.Omitted, "a picture in a format RTF cannot hold is left out")
		return
	}
	if !e.shown.Allow(data) {
		e.lose("rtf.repeated-picture", diag.Omitted, "a picture shown very many times is left out after the first times")
		return
	}
	if p.floating {
		e.lose("rtf.floating-picture", diag.Approximated, "a floating picture is written in the line")
	}
	// RTF crops the picture at its goal size, and then scales it.
	goal := func(shown, a, b int) int {
		if rest := 100_000 - a - b; rest > 1000 {
			return min(int(int64(shown)*100_000/int64(rest)), 31680*4)
		}
		return shown
	}
	gw, gh := goal(width, crop[0], crop[2]), goal(height, crop[1], crop[3])
	w.OpenGroup()
	w.Word("pict")
	if p.description != "" {
		w.OpenDestination("picprop")
		shapeProperty(e, "wzDescription", p.description)
		w.CloseGroup()
	}
	if kind == "wmetafile" {
		w.WordParam(kind, 8)
	} else if kind == "dibitmap" {
		w.WordParam(kind, 0)
	} else {
		w.Word(kind)
	}
	if kind == "wmetafile" || kind == "emfblip" {
		w.WordParam("picw", gw*2540/1440)
		w.WordParam("pich", gh*2540/1440)
	} else {
		// The size of a bitmap in pixels (RTF 1.9.1, Picture Size, Scaling, and
		// Cropping); where its header does not tell, the size at 96 to the inch.
		pw, ph := gw/15, gh/15
		if known && info.Width > 0 && info.Height > 0 {
			pw, ph = min(info.Width, 1<<30), min(info.Height, 1<<30)
		}
		w.WordParam("picw", pw)
		w.WordParam("pich", ph)
	}
	w.WordParam("picwgoal", gw)
	w.WordParam("pichgoal", gh)
	w.WordParam("picscalex", 100)
	w.WordParam("picscaley", 100)
	for i, word := range [4]string{"piccropl", "piccropt", "piccropr", "piccropb"} {
		if crop[i] != 0 {
			size := gw
			if i%2 == 1 {
				size = gh
			}
			w.WordParam(word, int(int64(size)*int64(crop[i])/100_000))
		}
	}
	w.Newline()
	w.HexData(data)
	w.CloseGroup()
}

func shapeProperty(e *exporter, name, value string) {
	w := e.w
	w.OpenGroup()
	w.Word("sp")
	w.OpenGroup()
	w.Word("sn")
	w.Text(name)
	w.CloseGroup()
	w.OpenGroup()
	w.Word("sv")
	w.Text(value)
	w.CloseGroup()
	w.CloseGroup()
}
