package biff

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/ole"
	"recursiveai.org/go/onedocument/opc"
)

const (
	sml       = "application/vnd.openxmlformats-officedocument.spreadsheetml."
	ctVML     = "application/vnd.openxmlformats-officedocument.vmlDrawing"
	ctDrawing = "application/vnd.openxmlformats-officedocument.drawing+xml"
	relMacro  = "http://schemas.microsoft.com/office/2006/relationships/xlMacrosheet"
)

// finish checks what was read as a whole.
func (b *book) finish() error {
	// What follows the last whole record is damage, unless it only pads the
	// stream.
	c := cursor{b: b.src.stream}
	for {
		if _, ok := c.one(); !ok {
			break
		}
	}
	if slices.ContainsFunc(c.b[c.pos:], func(x byte) bool { return x != 0 }) {
		b.defect("xls.trailing-bytes", "the stream ends inside a record")
	}
	// VBA modules have entries among the sheets but are none; the places of
	// names and formulas count them all the same.
	if !slices.ContainsFunc(b.sheets, func(s *sheet) bool { return !s.module }) {
		return formatError("xls.no-sheet", "the workbook has no sheet")
	}
	return b.readBlips()
}

// sheetNames gives every sheet a name the workbook can hold.
func (b *book) sheetNames() {
	seen := map[string]bool{}
	for _, s := range b.sheets {
		if !s.module {
			seen[strings.ToLower(s.name)] = false
		}
	}
	next := 0
	for _, s := range b.sheets {
		if s.module {
			continue
		}
		lower := strings.ToLower(s.name)
		n := utf8.RuneCountInString(s.name)
		if n == 0 || len(utf16.Encode([]rune(s.name))) > 31 || strings.ContainsAny(s.name, `[]:*?/\`) ||
			strings.ContainsFunc(s.name, func(r rune) bool { return r < 0x20 }) || seen[lower] {
			b.defect("xls.sheet-name", "a sheet has a name the workbook cannot hold")
			for {
				next++
				s.name = "Sheet" + itoa(next)
				lower = strings.ToLower(s.name)
				if _, taken := seen[lower]; !taken {
					break
				}
			}
		}
		seen[lower] = true
	}
}

// packer puts parts into the package.
type packer struct {
	b     *book
	pkg   *opc.Package
	total int64
}

func (p *packer) add(name, contentType string, data []byte) (*opc.Part, error) {
	if int64(len(data)) > p.b.lim.MaxPartSize {
		return nil, limits.Exceeded("MaxPartSize", p.b.lim.MaxPartSize, diag.Location{Part: name})
	}
	if p.total += int64(len(data)); p.total > p.b.lim.MaxTotalSize {
		return nil, limits.Exceeded("MaxTotalSize", p.b.lim.MaxTotalSize, diag.Location{})
	}
	return p.pkg.Add(name, contentType, data)
}

func relate(part *opc.Part, id, typ, target string, external bool) error {
	rels, err := part.Relationships()
	if err != nil {
		return err
	}
	rels.Set(opc.Relationship{ID: id, Type: typ, Target: target, External: external})
	return nil
}

// build makes the Office Open XML package that holds what was read.
func (b *book) build() (*opc.Package, error) {
	b.sheetNames()
	p := &packer{b: b, pkg: opc.New(opc.WithLimits(b.lim))}

	// The sheets are written first: they settle which cell formats there are
	// and may add names and shared strings. The style sheet gives the numbers
	// their cells use.
	styles := b.styleSheet()
	type written struct {
		s    *sheet
		data []byte
	}
	var sheets []written
	filters := map[int]string{} // the range of each sheet's automatic filter
	for i := range b.names {
		if n := &b.names[i]; n.builtin && n.name == "_FilterDatabase" && n.sheet > 0 {
			b.current = n.sheet - 1
			text, err := b.text(n.rgce, n.extra, calcName, firstCell)
			if err != nil {
				return nil, err
			}
			if at := strings.LastIndexByte(text, '!'); at >= 0 {
				filters[n.sheet-1] = strings.ReplaceAll(text[at+1:], "$", "")
			}
		}
	}
	tableNames, tableCount := map[string]bool{}, 0
	for i := range b.names {
		tableNames[strings.ToLower(b.names[i].shown())] = true
	}
	for i, s := range b.sheets {
		if s.module {
			continue
		}
		b.current = i
		if s.kind == kindWorksheet {
			s.parts = b.tableParts(s, tableNames, &tableCount)
		}
		s.noteTexts()
		if s.kind != kindChart {
			var err error
			if s.anchors, s.pictures, s.shapeLinks, err = b.drawingPart(s); err != nil {
				return nil, err
			}
		}
		data, err := b.worksheet(s, filters[i])
		if err != nil {
			return nil, err
		}
		sheets = append(sheets, written{s, data})
	}
	// Differential formats are read with their sheets.
	if len(b.dxfs) > 0 {
		styles = b.styleSheet()
	}
	b.current = -1

	visible := slices.ContainsFunc(sheets, func(w written) bool { return w.s.state == 0 })
	if !visible {
		b.defect("xls.no-visible-sheet", "every sheet is hidden; the first is shown")
		sheets[0].s.state = 0
	}
	book, err := b.workbookPart(sheets[0].s)
	if err != nil {
		return nil, err
	}
	project, err := b.macroProject()
	if err != nil {
		return nil, err
	}
	// A workbook with macros is a macro-enabled one (ECMA-376 Part 1, 15.2).
	mainType := sml + "sheet.main+xml"
	if project != nil {
		mainType = "application/vnd.ms-excel.sheet.macroEnabled.main+xml"
	}
	main, err := p.add("/xl/workbook.xml", mainType, book)
	if err != nil {
		return nil, err
	}
	if project != nil {
		if _, err := p.add("/xl/vbaProject.bin", "application/vnd.ms-office.vbaProject", project); err != nil {
			return nil, err
		}
		err := relate(main, "rVBA", "http://schemas.microsoft.com/office/2006/relationships/vbaProject", "vbaProject.bin", false)
		if err != nil {
			return nil, err
		}
	}
	p.pkg.Relationships().Set(opc.Relationship{ID: "rId1", Type: nsRel + "/officeDocument", Target: "xl/workbook.xml"})

	pictures := map[int]string{}
	drawings, comments, tables := 0, 0, 0
	for i, w := range sheets {
		s := w.s
		id, n := "rId"+itoa(i+1), itoa(i+1)
		folder, typ, contentType := "worksheets", nsRel+"/worksheet", sml+"worksheet+xml"
		switch s.kind {
		case kindChart:
			folder, typ, contentType = "chartsheets", nsRel+"/chartsheet", sml+"chartsheet+xml"
		case kindDialog:
			folder, typ, contentType = "dialogsheets", nsRel+"/dialogsheet", sml+"dialogsheet+xml"
		case kindMacro:
			typ, contentType = relMacro, "application/vnd.ms-excel.macrosheet+xml"
			folder = "macrosheets"
		}
		part, err := p.add("/xl/"+folder+"/sheet"+n+".xml", contentType, w.data)
		if err != nil {
			return nil, err
		}
		s.part = part
		if err := relate(main, id, typ, folder+"/sheet"+n+".xml", false); err != nil {
			return nil, err
		}
		for j, l := range s.links {
			if l.target != "" {
				if err := relate(part, "rLink"+itoa(j+1), nsRel+"/hyperlink", l.target, true); err != nil {
					return nil, err
				}
			}
		}
		for j, data := range s.parts {
			tables++
			name := "table" + itoa(tables) + ".xml"
			if _, err := p.add("/xl/tables/"+name, sml+"table+xml", data); err != nil {
				return nil, err
			}
			if err := relate(part, "rTable"+itoa(j+1), nsRel+"/table", "../tables/"+name, false); err != nil {
				return nil, err
			}
		}
		if s.kind == kindChart {
			// A chart sheet has to have a drawing (ECMA-376 Part 1, 18.3.1.12).
			drawings++
			if _, err := p.add("/xl/drawings/drawing"+itoa(drawings)+".xml", ctDrawing, drawingDocument(nil)); err != nil {
				return nil, err
			}
			if err := relate(part, "rDrawing", nsRel+"/drawing", "../drawings/drawing"+itoa(drawings)+".xml", false); err != nil {
				return nil, err
			}
			continue
		}
		if data, used := s.anchors, s.pictures; data != nil {
			drawings++
			name := "/xl/drawings/drawing" + itoa(drawings) + ".xml"
			drawing, err := p.add(name, ctDrawing, data)
			if err != nil {
				return nil, err
			}
			if err := relate(part, "rDrawing", nsRel+"/drawing", ".."+strings.TrimPrefix(name, "/xl"), false); err != nil {
				return nil, err
			}
			for j, l := range s.shapeLinks {
				target, external := l.target, true
				if l.location != "" {
					// A place in the workbook itself is a fragment.
					target, external = target+"#"+l.location, target != ""
				}
				if err := relate(drawing, "rIdLink"+itoa(j+1), nsRel+"/hyperlink", target, external); err != nil {
					return nil, err
				}
			}
			for j, index := range used {
				picture := b.blips[index]
				media := pictures[index]
				if media == "" {
					media = "image" + itoa(len(pictures)+1) + "." + picture.Extension
					if _, err := p.add("/xl/media/"+media, picture.ContentType, picture.Data); err != nil {
						return nil, err
					}
					pictures[index] = media
				}
				if err := relate(drawing, "rId"+itoa(j+1), nsRel+"/image", "../media/"+media, false); err != nil {
					return nil, err
				}
			}
		}
		if len(s.notes) > 0 {
			comments++
			name := "comments" + itoa(comments) + ".xml"
			if _, err := p.add("/xl/"+name, sml+"comments+xml", b.commentsPart(s)); err != nil {
				return nil, err
			}
			if err := relate(part, "rComments", nsRel+"/comments", "../"+name, false); err != nil {
				return nil, err
			}
			vml := "vmlDrawing" + itoa(comments) + ".vml"
			if _, err := p.add("/xl/drawings/"+vml, ctVML, b.noteShapes(s, comments)); err != nil {
				return nil, err
			}
			if err := relate(part, "rVml", nsRel+"/vmlDrawing", "../drawings/"+vml, false); err != nil {
				return nil, err
			}
		}
	}

	n := len(sheets)
	for i := range b.supBooks {
		sup := &b.supBooks[i]
		if sup.kind != bookExternal {
			continue
		}
		name := "externalLink" + itoa(sup.number) + ".xml"
		part, err := p.add("/xl/externalLinks/"+name, sml+"externalLink+xml", externalPart(sup))
		if err != nil {
			return nil, err
		}
		if err := relate(part, "rId1", nsRel+"/externalLinkPath", sup.path, true); err != nil {
			return nil, err
		}
		if err := relate(main, "rExt"+itoa(sup.number), nsRel+"/externalLink", "externalLinks/"+name, false); err != nil {
			return nil, err
		}
	}
	if _, err := p.add("/xl/styles.xml", sml+"styles+xml", styles); err != nil {
		return nil, err
	}
	if err := relate(main, "rId"+itoa(n+1), nsRel+"/styles", "styles.xml", false); err != nil {
		return nil, err
	}
	if len(b.sst) > 0 {
		if _, err := p.add("/xl/sharedStrings.xml", sml+"sharedStrings+xml", b.sharedStrings()); err != nil {
			return nil, err
		}
		if err := relate(main, "rId"+itoa(n+2), nsRel+"/sharedStrings", "sharedStrings.xml", false); err != nil {
			return nil, err
		}
	}
	return p.pkg, nil
}

// macroProject returns the VBA project of the file as a compound file of its
// own ([MS-XLS] 2.1.7.1), nil when there is none or it cannot be copied.
func (b *book) macroProject() ([]byte, error) {
	if b.src.file == nil || b.src.raw == nil {
		return nil, nil
	}
	if e, ok := b.src.file.Stat("_VBA_PROJECT_CUR"); !ok || !e.Storage {
		return nil, nil
	}
	var out bytes.Buffer
	file, err := ole.Open(b.src.raw, b.src.size, ole.WithLimits(b.lim))
	if err == nil {
		var storage ole.ObjectStorage
		if storage, err = file.ObjectStorage("/_VBA_PROJECT_CUR"); err == nil {
			var project *ole.File
			if project, err = storage.Compound(); err == nil {
				_, err = project.WriteTo(&out)
			}
		}
	}
	if errors.Is(err, diag.ErrLimit) {
		return nil, err
	}
	if err != nil {
		b.loss.Add("xls.macros", diag.Omitted, diag.Location{}, "the VBA project is damaged and left out")
		return nil, nil
	}
	return out.Bytes(), nil
}
