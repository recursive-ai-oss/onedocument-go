package spreadsheet

import (
	"bytes"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// MaxTextLength is the longest text a cell holds, in UTF-16 units, as Excel
// counts them.
const MaxTextLength = 32767

func textTooLong(s string) bool {
	if len(s) <= MaxTextLength {
		return false
	}
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n > MaxTextLength
}

// isEscape reports whether s starts with _xHHHH_.
func isEscape(s string) (rune, bool) {
	if len(s) < 7 || s[0] != '_' || s[1] != 'x' || s[6] != '_' {
		return 0, false
	}
	v, err := strconv.ParseUint(s[2:6], 16, 32)
	return rune(v), err == nil
}

// decodeText decodes the _xHHHH_ escapes of ST_Xstring (ECMA-376 Part 1,
// 22.9.2.19).
func decodeText(s string) string {
	if !strings.Contains(s, "_x") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, ok := isEscape(s[i:])
		if !ok {
			b.WriteByte(s[i])
			i++
			continue
		}
		i += 7
		if utf16.IsSurrogate(r) {
			if low, ok := isEscape(s[i:]); ok {
				if c := utf16.DecodeRune(r, low); c != utf8.RuneError {
					b.WriteRune(c)
					i += 7
					continue
				}
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}

func xmlCannotCarry(r rune) bool {
	return r < 0x20 && r != '\t' && r != '\n' && r != '\r' || r == 0xFFFE || r == 0xFFFF
}

// encodeText escapes what XML cannot carry, and text that would be read as an
// escape.
func encodeText(s string) string {
	need := strings.Contains(s, "_x")
	for _, r := range s {
		if xmlCannotCarry(r) || r == '\r' {
			need = true
			break
		}
	}
	if !need {
		return s
	}
	var b strings.Builder
	for i, r := range s {
		switch {
		case xmlCannotCarry(r) || r == '\r':
			const hex = "0123456789ABCDEF"
			b.WriteString("_x")
			for shift := 12; shift >= 0; shift -= 4 {
				b.WriteByte(hex[r>>shift&15])
			}
			b.WriteByte('_')
		case r == '_':
			if _, ok := isEscape(s[i:]); ok {
				b.WriteString("_x005F_")
			} else {
				b.WriteByte('_')
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// readString reads the content of an si or is element, whose start tag r has
// just read: its text, without phonetic runs, and, when there is more to it
// than one t element, the content as written.
func readString(r *markup.Reader, scratch []byte) (p pooled, buf []byte, err error) {
	scratch = scratch[:0]
	// Most strings are short enough to gather without allocating.
	var short [64]byte
	text := short[:0]
	depth := r.Depth()
	simple := true
	children := 0
	// inText is the depth of the open t element; skip that of an rPh.
	inText, skip := 0, 0
	if bytes.HasSuffix(r.Raw(), []byte("/>")) {
		_, err = r.Next()
		return p, scratch, err
	}
	for {
		ev, err := r.Next()
		if err != nil {
			return p, scratch, err
		}
		d := r.Depth()
		if ev == markup.EndElement && d == depth {
			break
		}
		if !(ev == markup.EndElement && bytes.HasSuffix(r.Raw(), []byte("/>"))) {
			scratch = append(scratch, r.Raw()...)
		}
		switch ev {
		case markup.StartElement:
			if d == depth+1 {
				children++
				if !r.Is(nsMain, "t") {
					simple = false
				}
			}
			if skip == 0 && r.Is(nsMain, "rPh") {
				skip = d
			}
			if inText == 0 && skip == 0 && r.Is(nsMain, "t") {
				inText = d
			}
		case markup.EndElement:
			if d == inText {
				inText = 0
			}
			if d == skip {
				skip = 0
			}
		case markup.CharData:
			if inText != 0 {
				text = append(text, r.Text()...)
			}
		}
	}
	p.text = decodeText(string(text))
	if !simple || children > 1 {
		p.rich = string(scratch)
	}
	return p, scratch, nil
}

// sharedStrings is the shared string table: what the part holds and what has
// been added to it.
type sharedStrings struct {
	part  *opc.Part
	items []pooled
	// stored is the number of items in base.
	stored int
	// base is the part as UTF-8, kept once items are to be added to it.
	base  []byte
	index map[string]uint32 // plain items by text, built for adding
}

func (w *Workbook) strings() *sharedStrings {
	w.sstOnce.Do(func() {
		w.sst = &sharedStrings{}
		part := w.relatedPart(relSharedStrings)
		if part == nil {
			return
		}
		w.sst.part = part
		if err := w.sst.read(w.lim); err != nil {
			w.defect("xlsx.shared-strings-unreadable", diag.Dropped, part.Name(), err.Error())
			w.sstErr = err
		}
		w.sst.stored = len(w.sst.items)
	})
	return w.sst
}

func (s *sharedStrings) read(lim diag.Limits) error {
	rc, err := s.part.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	r := markup.NewReader(rc, markup.WithLimits(lim), markup.WithPart(s.part.Name()))
	var scratch []byte
	for {
		ev, err := r.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if ev == markup.StartElement && r.Depth() == 2 && r.Is(nsMain, "si") {
			if len(s.items) >= lim.MaxCells {
				return limits.Exceeded("MaxCells", int64(lim.MaxCells), diag.Location{Part: s.part.Name()})
			}
			var p pooled
			if p, scratch, err = readString(r, scratch); err != nil {
				return err
			}
			s.items = append(s.items, p)
		}
	}
}

// get returns item i.
func (s *sharedStrings) get(i uint64) pooled {
	if i < uint64(len(s.items)) {
		return s.items[i]
	}
	return pooled{}
}

// add returns the index of an item equal to p, appending one if there is none.
func (w *Workbook) addShared(p pooled) (uint64, error) {
	s := w.strings()
	if w.sstErr != nil {
		return 0, w.sstErr
	}
	if s.index == nil {
		s.index = make(map[string]uint32, len(s.items))
		for i, it := range s.items {
			if it.rich == "" {
				if _, ok := s.index[it.text]; !ok {
					s.index[it.text] = uint32(i)
				}
			}
		}
	}
	if p.rich == "" {
		if i, ok := s.index[p.text]; ok {
			return uint64(i), nil
		}
	}
	if s.part == nil {
		part, err := w.newPart("sharedStrings", ".xml", ctSharedStrings, nil)
		if err != nil {
			return 0, err
		}
		s.part = part
		w.main().Add(relType(w.pkg, relSharedStrings), part)
		s.base = el("sst").document("", w.space())
		s.part.SetSource(s)
	} else if s.base == nil {
		data, err := s.part.Data()
		if err != nil {
			return 0, err
		}
		s.base = toUTF8(data)
		s.part.SetSource(s)
	}
	i := uint32(len(s.items))
	s.items = append(s.items, p)
	if p.rich == "" {
		s.index[p.text] = i
	}
	return uint64(i), nil
}

// WriteTo writes the table: the stored part with the new items at its end.
func (s *sharedStrings) WriteTo(out io.Writer) (int64, error) {
	root, start, end, prefix, err := findRoot(s.base)
	if err != nil {
		return 0, err
	}
	var items []byte
	for _, it := range s.items[s.stored:] {
		si := el("si")
		if it.rich != "" {
			si.raw = it.rich
		} else {
			si.add(textElem("t", encodeText(it.text)))
		}
		items = si.render(items, prefix)
	}
	tag := setRawAttr(s.base[start:end], "uniqueCount", strconv.Itoa(len(s.items)))
	// The count of references is only a hint; keep it no smaller than the
	// count of items.
	tag = setRawAttr(tag, "count", strconv.Itoa(max(len(s.items), rawAttrInt(tag, "count"))))
	var b bytes.Buffer
	b.Write(s.base[:start])
	if bytes.HasSuffix(tag, []byte("/>")) {
		b.Write(tag[:len(tag)-2])
		b.WriteByte('>')
		b.Write(items)
		b.WriteString("</" + root + ">")
		b.Write(s.base[end:])
	} else {
		b.Write(tag)
		close := bytes.LastIndex(s.base, []byte("</"+root))
		if close < end {
			close = len(s.base)
		}
		b.Write(s.base[end:close])
		b.Write(items)
		b.Write(s.base[close:])
	}
	n, err := out.Write(b.Bytes())
	return int64(n), err
}

// findRoot returns the qualified name of the root element of a part, where its
// start tag begins and ends, and its prefix.
func findRoot(data []byte) (name string, start, end int, prefix string, err error) {
	r := markup.NewReader(bytes.NewReader(data))
	for {
		ev, err := r.Next()
		if err != nil {
			return "", 0, 0, "", err
		}
		if ev == markup.StartElement {
			raw := r.Raw()
			start = int(r.Offset())
			end = start + len(raw)
			i := 1
			for i < len(raw) && raw[i] != '>' && raw[i] != '/' && !isSpace(raw[i]) {
				i++
			}
			name = string(raw[1:i])
			if p, _, ok := strings.Cut(name, ":"); ok {
				prefix = p
			}
			return name, start, end, prefix, nil
		}
	}
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// rawAttrs calls visit for each attribute of a start tag as written, with the
// whole of it from the white space before its name to its closing quote.
func rawAttrs(tag []byte, visit func(name, value, whole []byte)) {
	i := 1
	for i < len(tag) && !isSpace(tag[i]) && tag[i] != '/' && tag[i] != '>' {
		i++
	}
	for {
		lead := i
		for i < len(tag) && isSpace(tag[i]) {
			i++
		}
		if i >= len(tag) || tag[i] == '/' || tag[i] == '>' {
			return
		}
		name := i
		for i < len(tag) && tag[i] != '=' && !isSpace(tag[i]) {
			i++
		}
		nameEnd := i
		for i < len(tag) && tag[i] != '"' && tag[i] != '\'' {
			i++
		}
		if i >= len(tag) {
			return
		}
		q := tag[i]
		i++
		n := bytes.IndexByte(tag[i:], q)
		if n < 0 {
			return
		}
		value := tag[i : i+n]
		i += n + 1
		visit(tag[name:nameEnd], value, tag[lead:i])
	}
}

func rawAttrInt(tag []byte, name string) int {
	v := 0
	rawAttrs(tag, func(n, value, _ []byte) {
		if string(n) == name {
			v, _ = strconv.Atoi(string(value))
		}
	})
	return v
}

// setRawAttr returns the tag with an unprefixed attribute set.
func setRawAttr(tag []byte, name, value string) []byte {
	var old []byte
	rawAttrs(tag, func(n, _, whole []byte) {
		if string(n) == name {
			old = whole
		}
	})
	with := []byte(" " + name + `="` + markup.Escape(value) + `"`)
	if old != nil {
		return bytes.Replace(tag, old, with, 1)
	}
	end := len(tag) - 1
	if bytes.HasSuffix(tag, []byte("/>")) {
		end--
	}
	out := append(append([]byte(nil), tag[:end]...), with...)
	return append(out, tag[end:]...)
}
