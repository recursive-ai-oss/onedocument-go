package sheets

import (
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/layout"
)

// maxHeader bounds the text of a header or footer; Excel takes 255 characters.
const maxHeader = 4096

// headerFields are the values the codes of a header stand for.
type headerFields struct {
	page, pages                   int
	sheet, file, dir, date, clock string
}

// pictureAt is the line of a section that holds its picture, and whether the
// picture comes before the text of that line.
type pictureAt struct {
	line   int
	before bool
}

// headerParts reads the codes of a header or footer (ECMA-376 Part 1,
// 18.3.1.46) into the lines of its left, centre and right parts. unknown tells
// which sections have a picture, and where.
func (b *builder) headerParts(code string, v headerFields) (parts [3][][]layout.Span, pictures [3]*pictureAt) {
	if len(code) > maxHeader {
		code = code[:maxHeader]
	}
	normal := *b.font(b.normal, "000000")
	style := normal
	part := 1 // text before any of &L, &C and &R is in the centre
	var text strings.Builder
	flush := func() {
		if text.Len() == 0 {
			return
		}
		if len(parts[part]) == 0 {
			parts[part] = [][]layout.Span{nil}
		}
		st := style
		last := len(parts[part]) - 1
		parts[part][last] = append(parts[part][last], layout.Span{Text: text.String(), Style: &st})
		text.Reset()
	}
	for i := 0; i < len(code); {
		c, n := utf8.DecodeRuneInString(code[i:])
		i += n
		if c == '\n' {
			flush()
			if len(parts[part]) == 0 {
				parts[part] = [][]layout.Span{nil}
			}
			parts[part] = append(parts[part], nil)
			continue
		}
		if c != '&' || i >= len(code) {
			if c >= 0x20 {
				text.WriteRune(c)
			}
			continue
		}
		c, n = utf8.DecodeRuneInString(code[i:])
		i += n
		switch c {
		case '&':
			text.WriteByte('&')
		case 'P':
			// &P+n and &P-n offset the number.
			page := v.page
			if i < len(code) && (code[i] == '+' || code[i] == '-') {
				j := i + 1
				for j < len(code) && j < i+9 && code[j] >= '0' && code[j] <= '9' {
					j++
				}
				if d, err := strconv.Atoi(code[i:j]); err == nil {
					page, i = page+d, j
				}
			}
			text.WriteString(strconv.Itoa(page))
		case 'N':
			text.WriteString(strconv.Itoa(v.pages))
		case 'A':
			text.WriteString(v.sheet)
		case 'F':
			text.WriteString(v.file)
		case 'Z':
			text.WriteString(v.dir)
		case 'D':
			text.WriteString(v.date)
		case 'T':
			text.WriteString(v.clock)
		case 'G':
			flush()
			if len(parts[part]) == 0 {
				parts[part] = [][]layout.Span{nil}
			}
			last := len(parts[part]) - 1
			pictures[part] = &pictureAt{line: last, before: len(parts[part][last]) == 0}
		default:
			flush()
			switch c {
			case 'L', 'C', 'R':
				part, style = strings.IndexRune("LCR", c), normal
			case 'B':
				style.Bold = !style.Bold
			case 'I':
				style.Italic = !style.Italic
			case 'S':
				style.Strike = !style.Strike
			case 'U', 'E':
				kind := "single"
				if c == 'E' {
					kind = "double"
				}
				if style.Underline == kind {
					kind = ""
				}
				style.Underline = kind
			case 'X':
				style.Superscript = !style.Superscript
			case 'Y':
				style.Subscript = !style.Subscript
			case 'K':
				// A colour as RRGGBB, or a theme colour with a tint.
				if i+6 <= len(code) {
					if rgb, err := strconv.ParseUint(code[i:i+6], 16, 32); err == nil && !b.blackAndWhite {
						style.Color = hex(uint32(rgb))
					}
					i += 6
				}
			case '"':
				end := strings.IndexByte(code[i:], '"')
				if end < 0 {
					i = len(code)
					continue
				}
				name, look, _ := strings.Cut(code[i:i+end], ",")
				i += end + 1
				if name != "" && name != "-" {
					style.Font, style.HighFont, style.EastAsiaFont, style.ComplexFont = name, name, name, name
				}
				look = strings.ToLower(look)
				style.Bold, style.Italic = strings.Contains(look, "bold"), strings.Contains(look, "italic")
			default:
				if c >= '0' && c <= '9' {
					j := i
					for j < len(code) && j < i+2 && code[j] >= '0' && code[j] <= '9' {
						j++
					}
					if size, err := strconv.Atoi(code[i-1 : j]); err == nil && size > 0 {
						style.Size = layout.Length(min(size, 409)) * layout.Point
					}
					i = j
				}
			}
		}
	}
	flush()
	return parts, pictures
}

// headerFooter sets the header and footer of a page.
func (b *builder) headerFooter(p *plan, first bool, number, pages int) ([]*layout.Block, error) {
	m := &p.setup
	header, footer := m.oddHeader, m.oddFooter
	suffix := ""
	switch {
	case first && m.differentFirst:
		header, footer, suffix = m.firstHeader, m.firstFooter, "FIRST"
	case m.differentOddEven && number%2 == 0:
		header, footer, suffix = m.evenHeader, m.evenFooter, "EVEN"
	}
	if header == "" && footer == "" {
		return nil, nil
	}
	v := headerFields{page: number, pages: pages, sheet: p.s.Name()}
	if dir, name := b.w.Resolver().FileName(); name != "" {
		v.file, v.dir = name, filepath.ToSlash(dir)
	}
	if b.config.fileName != "" {
		v.file, v.dir = b.config.fileName, ""
	}
	if t := b.config.now; !t.IsZero() {
		v.date, v.clock = t.Format("1/2/2006"), t.Format("3:04 PM")
	}
	scale := 100
	if m.scaleWithDoc {
		scale = p.scale
	}
	left, right := m.left, m.width-m.right
	if !m.alignWithMargins {
		// Excel puts them three quarters of an inch from the edges.
		left, right = layout.Pt(0.75*72), m.width-layout.Pt(0.75*72)
	}
	var out []*layout.Block
	for k, code := range []string{header, footer} {
		if code == "" {
			continue
		}
		parts, at := b.headerParts(code, v)
		block := &layout.Block{Source: p.src}
		var placedPictures []*HeaderPicture
		for side, lines := range parts {
			var set []*layout.Line
			var height layout.Length
			for n, spans := range lines {
				mark := b.font(b.normal, "000000")
				for i := range spans {
					st := *spans[i].Style
					st.Size = max(layout.Point, st.Size*layout.Length(scale)/100)
					spans[i].Style = &st
					mark = &st
				}
				s, err := b.shape(layout.Paragraph{Spans: spans, Mark: mark})
				if err != nil {
					return nil, err
				}
				l := s.Line(0, unbounded)
				var picture *HeaderPicture
				if at[side] != nil && at[side].line == n {
					if picture = b.headerPicture(p, string("LCR"[side])+string("HF"[k])+suffix); picture == nil {
						b.note("layout.header-picture")
					}
				}
				var pw, ph layout.Length
				if picture != nil {
					pw = picture.Box.Width * layout.Length(scale) / 100
					ph = picture.Box.Height * layout.Length(scale) / 100
				}
				x := left
				switch side {
				case 1:
					x = left + (right-left-l.Right-pw)/2
				case 2:
					x = right - l.Right - pw
				}
				tall := max(l.Height, ph)
				if picture != nil {
					placed := *picture
					placed.Box = layout.Rect{X: x + l.Right, Y: height, Width: pw, Height: ph}
					if at[side].before {
						placed.Box.X, x = x, x+pw
					}
					placedPictures = append(placedPictures, &placed)
				}
				// Text stands at the foot of a line that a picture makes taller.
				l.Shift(x, height+tall-l.Height)
				height += tall
				set = append(set, &l)
			}
			// A header hangs from its margin and a footer stands on its own.
			y := m.header
			if k == 1 {
				y = m.height - m.footer - height
			}
			for _, picture := range placedPictures {
				if picture.Box.Height > 0 {
					picture.Box.Y += y
					out = append(out, &layout.Block{Source: picture})
				}
			}
			placedPictures = placedPictures[:0]
			for _, l := range set {
				l.Shift(0, y)
				block.Lines = append(block.Lines, l)
				block.Fills = append(block.Fills, l.Decorate()...)
			}
		}
		out = append(out, block)
	}
	return out, nil
}
