package spreadsheet

import (
	"bytes"
	"io"
	"math"
	"strconv"

	"recursiveai.org/go/onedocument/markup"
)

func float64bits(f float64) uint64 { return math.Float64bits(f) }

func (c *cell) number() float64 { return math.Float64frombits(c.bits) }

func parseNumber(b []byte) (float64, bool) {
	f, err := strconv.ParseFloat(string(bytes.TrimSpace(b)), 64)
	return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
}

// appendNumber writes the shortest form that reads back as the same value.
func appendNumber(b []byte, f float64) []byte {
	if a := math.Abs(f); a != 0 && (a < 1e-7 || a >= 1e21) {
		return strconv.AppendFloat(b, f, 'E', -1, 64)
	}
	return strconv.AppendFloat(b, f, 'f', -1, 64)
}

// sheetWriter writes a sheet part from its frame and its cells.
type sheetWriter struct{ s *Sheet }

const writeChunk = 64 << 10

// WriteTo writes the part.
func (w sheetWriter) WriteTo(out io.Writer) (int64, error) {
	s := w.s
	frame := s.frame.Bytes()
	at := bytes.Index(frame, []byte(rowsMarker))
	if at < 0 {
		return 0, &sheetError{s.name, "the place of the rows was lost"}
	}
	// A buffer that collects the part is given room for most of it at once.
	if b, ok := out.(*bytes.Buffer); ok {
		b.Grow(len(frame) + 40*s.data.count)
	}
	var total int64
	buf := make([]byte, 0, writeChunk+4096)
	flush := func(limit int) error {
		if len(buf) < limit {
			return nil
		}
		n, err := out.Write(buf)
		total += int64(n)
		buf = buf[:0]
		return err
	}
	buf = append(buf, frame[:at]...)
	p := s.frame.Root().Prefix()
	if p != "" {
		p += ":"
	}
	rowTag, cellTag := "<"+p+"row r=\"", "<"+p+"c r=\""
	vOpen, vClose := "<"+p+"v>", "</"+p+"v>"
	var col [8]byte
	for i := range s.data.rows {
		r := &s.data.rows[i]
		e := r.ext
		if e != nil {
			buf = append(buf, e.before...)
		}
		buf = append(buf, rowTag...)
		buf = strconv.AppendInt(buf, int64(r.num), 10)
		buf = append(buf, '"')
		if e != nil {
			if e.style != 0 {
				buf = append(strconv.AppendUint(append(buf, ` s="`...), uint64(e.style), 10), '"')
			}
			if e.customFormat {
				buf = append(buf, ` customFormat="1"`...)
			}
			if e.hasHeight {
				buf = append(appendNumber(append(buf, ` ht="`...), e.height), '"')
			}
			if e.hidden {
				buf = append(buf, ` hidden="1"`...)
			}
			if e.customHeight {
				buf = append(buf, ` customHeight="1"`...)
			}
			if e.outline != 0 {
				buf = append(strconv.AppendUint(append(buf, ` outlineLevel="`...), uint64(e.outline), 10), '"')
			}
			if e.collapsed {
				buf = append(buf, ` collapsed="1"`...)
			}
			if e.thickTop {
				buf = append(buf, ` thickTop="1"`...)
			}
			if e.thickBot {
				buf = append(buf, ` thickBot="1"`...)
			}
			if e.phonetic {
				buf = append(buf, ` ph="1"`...)
			}
			buf = append(buf, e.attrs...)
		}
		if len(r.cells) == 0 && (e == nil || e.children == "") {
			buf = append(buf, "/>"...)
		} else {
			buf = append(buf, '>')
			number := strconv.AppendInt(nil, int64(r.num), 10)
			for j := range r.cells {
				c := &r.cells[j]
				var x cellExtra
				if e != nil && e.cells != nil {
					x = e.cells[c.col]
				}
				buf = append(buf, cellTag...)
				buf = append(buf, appendColumn(col[:0], int(c.col))...)
				buf = append(append(buf, number...), '"')
				if c.style != 0 {
					buf = append(strconv.AppendUint(append(buf, ` s="`...), uint64(c.style), 10), '"')
				}
				if t := cellType(c.kind); t != "" {
					buf = append(append(append(buf, ` t="`...), t...), '"')
				}
				buf = append(buf, x.attrs...)
				fid := r.formulaAt(j)
				if fid == 0 && c.kind == kEmpty && x.children == "" {
					buf = append(buf, "/>"...)
					continue
				}
				buf = append(buf, '>')
				if fid != 0 {
					buf = appendFormula(buf, p, s.data.formula(fid))
				}
				switch c.kind {
				case kNumber:
					buf = append(appendNumber(append(buf, vOpen...), c.number()), vClose...)
				case kShared, kBool:
					buf = append(strconv.AppendUint(append(buf, vOpen...), c.bits, 10), vClose...)
				case kStr:
					buf = append(buf, el("v").withText(encodeText(s.data.pool[c.bits].text)).xml(trimColon(p))...)
				case kError, kDate:
					buf = append(append(append(buf, vOpen...), markup.Escape(s.data.pool[c.bits].text)...), vClose...)
				case kInline:
					is := el("is")
					if v := s.data.pool[c.bits]; v.rich != "" {
						is.raw = v.rich
					} else {
						is.add(textElem("t", encodeText(v.text)))
					}
					buf = is.render(buf, trimColon(p))
				}
				buf = append(buf, x.children...)
				buf = append(append(append(buf, "</"...), p...), "c>"...)
				if err := flush(writeChunk); err != nil {
					return total, err
				}
			}
			if e != nil {
				buf = append(buf, e.children...)
			}
			buf = append(append(append(buf, "</"...), p...), "row>"...)
		}
		if err := flush(writeChunk); err != nil {
			return total, err
		}
	}
	buf = append(buf, s.data.tail...)
	buf = append(buf, frame[at+len(rowsMarker):]...)
	err := flush(0)
	return total, err
}

func trimColon(p string) string {
	if p == "" {
		return ""
	}
	return p[:len(p)-1]
}

func (e *elem) withText(s string) *elem {
	e.text = s
	return e
}

func cellType(kind uint8) string {
	switch kind {
	case kShared:
		return "s"
	case kStr:
		return "str"
	case kInline:
		return "inlineStr"
	case kBool:
		return "b"
	case kError:
		return "e"
	case kDate:
		return "d"
	}
	return ""
}

func appendFormula(buf []byte, p string, f formula) []byte {
	buf = append(append(append(buf, '<'), p...), 'f')
	switch f.kind {
	case SharedFormula:
		buf = append(buf, ` t="shared"`...)
	case ArrayFormula:
		buf = append(buf, ` t="array"`...)
	case DataTableFormula:
		buf = append(buf, ` t="dataTable"`...)
	}
	if f.ref != "" {
		buf = append(append(append(buf, ` ref="`...), markup.Escape(f.ref)...), '"')
	}
	if f.si >= 0 {
		buf = append(strconv.AppendInt(append(buf, ` si="`...), int64(f.si), 10), '"')
	}
	buf = append(buf, f.attrs...)
	if f.text == "" {
		return append(buf, "/>"...)
	}
	buf = append(append(buf, '>'), markup.Escape(f.text)...)
	return append(append(append(buf, "</"...), p...), "f>"...)
}

type sheetError struct{ sheet, msg string }

func (e *sheetError) Error() string { return "spreadsheet: sheet " + e.sheet + ": " + e.msg }
