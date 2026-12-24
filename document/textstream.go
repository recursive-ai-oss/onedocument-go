package document

// Text of a body that has not been parsed, read straight from its markup: a
// tree built to be read once costs several times what reading does.
//
// This follows the walk of text.go element by element, for the content that
// walk handles without looking around: paragraphs, tables, runs, fields and
// the wrappers around them. Anything else, and anything wrong with the part,
// is left to the tree, which gives the same text and reports the faults.

import (
	"bytes"
	"io"
	"strings"

	"recursiveai.org/go/onedocument/internal/xmltok"
	"recursiveai.org/go/onedocument/markup"
)

// What the children of an open element are to the walk.
type streamContext uint8

const (
	inRoot  streamContext = iota // of w:document
	inBody                       // blocks
	inPara                       // inline content
	inPPr                        // paragraph properties
	inMark                       // run properties of the paragraph mark
	inRun                        // the items of a run
	inText                       // character data of w:t
	inTable                      // rows
	inRow                        // cells
	inCell                       // paragraphs, those of inner tables too
	inSdt                        // of a content control, whose content is inner
)

// What closing an element finishes.
type streamEnd uint8

const (
	endNothing streamEnd = iota
	endPara
	endRow
	endCell
)

type streamFrame struct {
	ctx, inner streamContext
	end        streamEnd
	// own marks the paragraph itself, not a wrapper in it, and a content
	// control whose content has been seen.
	own bool
}

// noteRef is a reference to a footnote, endnote or comment, to be checked.
type noteRef struct {
	kind  string
	id    string
	hasID bool
}

type textStream struct {
	dec  xmltok.Decoder
	data []byte

	out strings.Builder
	// cell holds the text of the table cell being read.
	cell    []byte
	inCell  bool
	cells   int // of the row being read
	stack   []streamFrame
	fields  []bool
	refs    []noteRef
	scratch []byte

	sawPPr, sawRPr, joined bool
}

func (s *textStream) inCode() bool {
	for _, code := range s.fields {
		if code {
			return true
		}
	}
	return false
}

func (s *textStream) write(p []byte) {
	if s.inCell {
		s.cell = append(s.cell, p...)
	} else {
		s.out.Write(p)
	}
}

func (s *textStream) writeByte(c byte) {
	if s.inCell {
		s.cell = append(s.cell, c)
	} else {
		s.out.WriteByte(c)
	}
}

// attr returns an attribute of the last start tag as attr does: the
// WordprocessingML one, else the one without a prefix.
func (s *textStream) attr(local string) (string, bool) {
	var value []byte
	found := false
	for _, a := range s.dec.Attrs() {
		name := s.data[a.Name:a.NameEnd]
		if a.Prefix == 0 {
			if string(name) != local || found {
				continue
			}
			value, found = s.data[a.Value:a.ValueEnd], true
			continue
		}
		if string(name[a.Prefix+1:]) != local {
			continue
		}
		if b, ok := s.dec.Lookup(name[:a.Prefix]); ok && b.Canon == nsW {
			value, found = s.data[a.Value:a.ValueEnd], true
			break
		}
	}
	if !found {
		return "", false
	}
	if xmltok.NeedsAttr(value) {
		return string(xmltok.AppendAttr(nil, value)), true
	}
	return string(value), true
}

// start takes a start tag and returns how to read its children. skip says they
// hold nothing for the text, and ok that the stream can still be followed.
func (s *textStream) start(t xmltok.Token) (f streamFrame, skip, ok bool) {
	name := s.data[t.NameStart:t.NameEnd]
	binding, _ := s.dec.Lookup(name[:t.Prefix])
	ns, local := binding.Canon, name
	if t.Prefix > 0 {
		local = name[t.Prefix+1:]
	}
	if len(s.stack) == 0 {
		return streamFrame{ctx: inRoot}, false, ns == nsW && string(local) == "document"
	}
	top := &s.stack[len(s.stack)-1]
	switch top.ctx {
	case inRoot:
		if ns == nsW && string(local) == "body" && !top.own {
			top.own = true
			return streamFrame{ctx: inBody}, false, true
		}
		return f, true, true
	case inText:
		return streamFrame{ctx: inText}, false, true
	}
	// Markup Compatibility chooses what is read here.
	if ns == markup.CompatibilityNamespace {
		return f, false, false
	}
	if ns == nsM && top.ctx == inPara && (string(local) == "oMath" || string(local) == "oMathPara") {
		return f, false, false
	}
	if ns != nsW {
		return f, true, true
	}
	switch top.ctx {
	case inSdt:
		if string(local) == "sdtContent" && !top.own {
			top.own = true
			return streamFrame{ctx: top.inner}, false, true
		}
		return f, true, true
	case inPPr:
		if string(local) == "rPr" && !s.sawRPr {
			s.sawRPr = true
			return streamFrame{ctx: inMark}, false, true
		}
		return f, true, true
	case inMark:
		if string(local) == "del" || string(local) == "moveFrom" {
			s.joined = true
		}
		return f, true, true
	case inRun:
		return s.item(string(local))
	}
	// The other contexts are walked through wrappers.
	switch string(local) {
	case "sdt":
		return streamFrame{ctx: inSdt, inner: top.ctx}, false, true
	case "customXml", "ins", "moveTo", "smartTag", "hyperlink", "fldSimple", "dir", "bdo":
		return streamFrame{ctx: top.ctx}, false, true
	case "del", "moveFrom":
		return f, true, true
	}
	switch top.ctx {
	case inBody:
		switch string(local) {
		case "p":
			return s.paragraph(), false, true
		case "tbl":
			return streamFrame{ctx: inTable}, false, true
		}
	case inPara:
		switch string(local) {
		case "r":
			return streamFrame{ctx: inRun}, false, true
		case "pPr":
			if top.own && !s.sawPPr {
				s.sawPPr = true
				return streamFrame{ctx: inPPr}, false, true
			}
		}
	case inTable:
		if string(local) == "tr" {
			s.cells = 0
			return streamFrame{ctx: inRow, end: endRow}, false, true
		}
	case inRow:
		if string(local) == "tc" {
			if s.cells > 0 {
				s.out.WriteByte('\t')
			}
			s.cells++
			s.inCell, s.cell = true, s.cell[:0]
			return streamFrame{ctx: inCell, end: endCell}, false, true
		}
	case inCell:
		switch string(local) {
		case "p":
			return s.paragraph(), false, true
		case "tbl", "tr", "tc":
			return streamFrame{ctx: inCell}, false, true
		}
	}
	return f, true, true
}

func (s *textStream) paragraph() streamFrame {
	s.sawPPr, s.sawRPr, s.joined = false, false, false
	return streamFrame{ctx: inPara, end: endPara, own: true}
}

// item takes a child of a run, as Run.eachItem and Item.writeText do.
func (s *textStream) item(local string) (f streamFrame, skip, ok bool) {
	switch local {
	case "t":
		if !s.inCode() {
			return streamFrame{ctx: inText}, false, true
		}
	case "ruby":
		return f, false, false
	case "tab", "ptab":
		if !s.inCode() {
			s.writeByte('\t')
		}
	case "br", "cr":
		if !s.inCode() {
			s.writeByte('\n')
		}
	case "noBreakHyphen":
		if !s.inCode() {
			s.writeByte('-')
		}
	case "fldChar":
		switch kind, _ := s.attr("fldCharType"); kind {
		case "begin":
			s.fields = append(s.fields, true)
		case "separate":
			if n := len(s.fields); n > 0 {
				s.fields[n-1] = false
			}
		case "end":
			if n := len(s.fields); n > 0 {
				s.fields = s.fields[:n-1]
			}
		}
	case "footnoteReference", "endnoteReference", "commentReference":
		id, has := s.attr("id")
		s.refs = append(s.refs, noteRef{strings.TrimSuffix(local, "Reference"), id, has})
	}
	return f, true, true
}

func (s *textStream) close(f streamFrame) {
	switch f.end {
	case endPara:
		if !s.joined {
			s.writeByte('\n')
		}
	case endRow:
		s.out.WriteByte('\n')
	case endCell:
		text := bytes.TrimSuffix(s.cell, []byte("\n"))
		for i, c := range text {
			if c == '\n' {
				text[i] = ' '
			}
		}
		s.out.Write(text)
		s.inCell = false
	}
}

// read takes the whole part. It reports false when the tree is needed.
func (s *textStream) read(maxNodes int) bool {
	nodes, skip := 0, 0
	body := false
	for {
		t, err := s.dec.Next()
		if err == io.EOF {
			return body
		}
		if err != nil {
			return false
		}
		if t.Kind != xmltok.EndTag {
			if nodes++; nodes > maxNodes {
				return false
			}
		}
		switch t.Kind {
		case xmltok.StartTag:
			if skip > 0 {
				if !t.SelfClosing {
					skip++
				}
				continue
			}
			f, skipped, ok := s.start(t)
			switch {
			case !ok:
				return false
			case skipped:
				if !t.SelfClosing {
					skip = 1
				}
				continue
			}
			body = body || f.ctx == inBody
			if t.SelfClosing {
				s.close(f)
			} else {
				s.stack = append(s.stack, f)
			}
		case xmltok.EndTag:
			if skip > 0 {
				skip--
				continue
			}
			n := len(s.stack) - 1
			s.close(s.stack[n])
			s.stack = s.stack[:n]
		case xmltok.Text, xmltok.CDATA:
			if skip > 0 || len(s.stack) == 0 || s.stack[len(s.stack)-1].ctx != inText {
				continue
			}
			raw := s.data[t.Start:t.End]
			switch {
			case t.Kind == xmltok.CDATA:
				s.scratch = xmltok.AppendLines(s.scratch[:0], raw[len("<![CDATA["):len(raw)-len("]]>")])
				raw = s.scratch
			case xmltok.NeedsText(raw):
				s.scratch = xmltok.AppendText(s.scratch[:0], raw)
				raw = s.scratch
			}
			s.write(raw)
		}
	}
}

// streamBody reads the text of the body from the main part, if the part has not
// been parsed and holds only what the stream follows.
func (d *Document) streamBody() (*textStream, bool) {
	d.mu.Lock()
	parsed := d.trees[d.main] != nil
	d.mu.Unlock()
	if parsed {
		return nil, false
	}
	data, err := d.main.Data()
	if err != nil {
		return nil, false
	}
	lim := d.lim.WithDefaults()
	if int64(len(data)) > lim.MaxPartSize || uint64(len(data)) >= 1<<31 {
		return nil, false
	}
	enc, bom := xmltok.Detect(data)
	// Text boxes follow their paragraphs, and ProcessContent brings content up
	// from elements that would be skipped. Both names stand as written in any
	// part that uses them.
	if enc != xmltok.UTF8 || bytes.Contains(data, []byte("txbxContent")) || bytes.Contains(data, []byte("ProcessContent")) {
		return nil, false
	}
	text := data[bom:]
	s := &textStream{data: text, dec: xmltok.Decoder{Part: d.main.Name(), MaxDepth: lim.MaxXMLDepth,
		MaxAttrs: lim.MaxXMLAttributes, MaxName: lim.MaxXMLNameLength, Canon: markup.Canonical}}
	s.dec.Reset(text, true)
	s.out.Grow(len(text) / 4)
	if !s.read(lim.MaxXMLNodes) {
		return nil, false
	}
	return s, true
}
