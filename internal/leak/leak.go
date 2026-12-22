// Package leak searches a finished file for text that should no longer be in
// it. It takes the file apart itself, down to the bottom: every record of a
// zip, listed or not, the streams of compound files, compressed picture
// metadata and macro source, packages inside packages, the usual encodings,
// and XML as a reader sees it. It shares nothing with the code that removes
// content, so a mistake there is not repeated here.
package leak

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/cfbio"
	"recursiveai.org/go/onedocument/internal/zipio"
)

// Needle is one thing to look for: a literal, or a pattern when Pattern is set.
type Needle struct {
	Literal string
	Pattern *regexp.Regexp
	Fold    bool // the literal is matched without regard to case
}

// Hit is a needle that was found. Where names the zip items, streams and
// decodings on the way, separated by "!"; it is empty for the file itself.
type Hit struct {
	Needle int
	Where  string
}

// Gap is something that could not be searched.
type Gap struct{ Where, Reason string }

// Result is what a search found.
type Result struct {
	Hits []Hit
	Gaps []Gap
}

const (
	maxDepth = 8
	maxHits  = 1000
)

type search struct {
	needles []Needle
	lim     diag.Limits
	budget  int64 // bytes that may still be produced by decoding
	seen    map[Hit]bool
	gaps    map[Gap]bool
	out     Result
}

// Search looks for the needles in data.
func Search(data []byte, needles []Needle, lim diag.Limits) Result {
	lim = lim.WithDefaults()
	s := &search{needles: needles, lim: lim, budget: lim.MaxTotalSize, seen: map[Hit]bool{}, gaps: map[Gap]bool{}}
	s.walk(data, "", 0)
	return s.out
}

func (s *search) hit(n int, where string) {
	h := Hit{n, where}
	switch {
	case s.seen[h]:
	case len(s.out.Hits) < maxHits:
		s.seen[h] = true
		s.out.Hits = append(s.out.Hits, h)
	default:
		// What is left unreported could be anything, so say so.
		s.gap("", "more places hold a match than are listed")
	}
}

func (s *search) gap(where, reason string) {
	g := Gap{where, reason}
	if !s.gaps[g] && len(s.out.Gaps) < maxHits {
		s.gaps[g] = true
		s.out.Gaps = append(s.out.Gaps, g)
	}
}

// text searches text as a reader has it, and with its escapes undone.
func (s *search) text(t, where string) {
	if t == "" {
		return
	}
	forms := []string{t}
	if p := plain(t); p != t {
		forms = append(forms, p)
	}
	if strings.Contains(t, "_x") {
		forms = append(forms, unescapeX(t))
	}
	if strings.Contains(t, "%") {
		if u, err := url.PathUnescape(t); err == nil {
			forms = append(forms, u)
			if v, err := url.PathUnescape(u); err == nil && v != u {
				forms = append(forms, v)
			}
		}
	}
	for i, n := range s.needles {
		literal := plain(n.Literal)
		for _, f := range forms {
			switch {
			case n.Pattern != nil:
				if loc := n.Pattern.FindStringIndex(f); loc != nil && loc[1] > loc[0] {
					s.hit(i, where)
				}
			case n.Literal == "":
			case n.Fold:
				if strings.Contains(fold(f), fold(n.Literal)) || literal != "" && strings.Contains(fold(f), fold(literal)) {
					s.hit(i, where)
				}
			case strings.Contains(f, n.Literal) || literal != "" && strings.Contains(f, literal):
				s.hit(i, where)
			}
		}
	}
}

// plain is text as a reader sees it: characters that take no room are dropped,
// and spaces and hyphens that only forbid a line break are ordinary ones.
func plain(t string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\u00ad', '\u200b', '\u200c', '\u200d', '\u2060', '\ufeff':
			return -1
		case '\u00a0', '\u2007', '\u202f':
			return ' '
		case '\u2010', '\u2011':
			return '-'
		}
		return r
	}, t)
}

func fold(s string) string { return strings.ToLower(strings.ToUpper(s)) }

var escapeX = regexp.MustCompile(`_x[0-9A-Fa-f]{4}_`)

func unescapeX(t string) string {
	return escapeX.ReplaceAllStringFunc(t, func(m string) string {
		v, _ := strconv.ParseUint(m[2:6], 16, 32)
		return string(rune(v))
	})
}

// bytesOf searches raw bytes for the literals, in the encodings they could be
// stored in.
func (s *search) bytesOf(blob []byte, where string) {
	var lower []byte
	for i, n := range s.needles {
		if n.Pattern != nil || n.Literal == "" {
			continue
		}
		for _, form := range Encodings(n.Literal) {
			hay := blob
			if n.Fold {
				if lower == nil {
					lower = lowerASCII(blob)
				}
				hay, form = lower, lowerASCII(form)
			}
			if bytes.Contains(hay, form) {
				s.hit(i, where)
			}
		}
	}
}

func lowerASCII(b []byte) []byte {
	out := slices.Clone(b)
	for i, c := range out {
		if c >= 'A' && c <= 'Z' {
			out[i] = c + 'a' - 'A'
		}
	}
	return out
}

// Encodings returns the byte forms a string can be stored in: UTF-8, UTF-16 in
// both orders and, when every character has one, Latin-1.
func Encodings(t string) [][]byte {
	var le, be, latin []byte
	for _, u := range utf16.Encode([]rune(t)) {
		le = binary.LittleEndian.AppendUint16(le, u)
		be = binary.BigEndian.AppendUint16(be, u)
	}
	for _, r := range t {
		if r > 0xFF {
			return [][]byte{[]byte(t), le, be}
		}
		latin = append(latin, byte(r))
	}
	return [][]byte{[]byte(t), le, be, latin}
}

// printable searches the runs of printable characters of binary data for the
// patterns.
func (s *search) printable(blob []byte, where string) {
	if !slices.ContainsFunc(s.needles, func(n Needle) bool { return n.Pattern != nil }) {
		return
	}
	for _, step := range []struct{ start, width, low int }{{0, 1, 0}, {0, 2, 0}, {1, 2, 0}, {0, 2, 1}, {1, 2, 1}} {
		var run []byte
		flush := func() {
			if len(run) >= 4 {
				s.text(string(run), where)
			}
			run = run[:0]
		}
		for i := step.start; i+step.width <= len(blob); i += step.width {
			c := blob[i+step.low]
			if (step.width == 1 || blob[i+1-step.low] == 0) && c >= 0x20 && c < 0x7F {
				run = append(run, c)
			} else {
				flush()
			}
		}
		flush()
	}
}

// spend reports whether n decoded bytes are still within the budget.
func (s *search) spend(n int, where string) bool {
	if s.budget -= int64(n); s.budget < 0 {
		s.gap(where, "more content than the size limit allows")
		return false
	}
	return true
}

var (
	zipLocal = []byte("PK\x03\x04")
	pngMagic = []byte("\x89PNG\r\n\x1a\n")
)

func join(where, name string) string {
	if where == "" {
		return name
	}
	return where + "!" + name
}

func (s *search) walk(blob []byte, where string, depth int) {
	if len(blob) == 0 {
		return
	}
	if depth > maxDepth {
		s.gap(where, "nested too deeply")
		return
	}
	s.bytesOf(blob, where)
	switch {
	case bytes.HasPrefix(blob, zipLocal):
		s.zip(blob, where, depth)
		return
	case bytes.HasPrefix(blob, []byte(cfbio.Magic)):
		s.compound(blob, where, depth)
		s.printable(blob, where)
		return
	case bytes.HasPrefix(blob, pngMagic):
		s.png(blob, where, depth)
	case bytes.HasPrefix(blob, []byte{0x1f, 0x8b, 0x08}):
		s.gzip(blob, where, depth)
	}
	if doc, ok := asText(blob); ok {
		s.markup(doc, where, depth)
		return
	}
	s.decoded(blob, where, depth)
	s.printable(blob, where)
	if packed(blob) {
		s.gap(where, "a PDF or compressed archive, whose content is not read")
	}
	if bytes.Contains(blob, zipLocal) {
		s.zip(blob, where, depth)
	}
}

// packed reports content that compresses text in ways not undone here. A PDF
// may follow the header of a packaged object.
func packed(blob []byte) bool {
	for _, magic := range []string{"7z\xbc\xaf\x27\x1c", "Rar!\x1a\x07", "\xfd7zXZ\x00", "\x28\xb5\x2f\xfd", "BZh9"} {
		if bytes.HasPrefix(blob, []byte(magic)) {
			return true
		}
	}
	return bytes.Contains(blob, []byte("%PDF-"))
}

// asText returns markup as UTF-8.
func asText(blob []byte) ([]byte, bool) {
	if len(blob) >= 2 && (blob[0] == 0xFF && blob[1] == 0xFE || blob[0] == 0xFE && blob[1] == 0xFF) {
		order := binary.ByteOrder(binary.LittleEndian)
		if blob[0] == 0xFE {
			order = binary.BigEndian
		}
		u := make([]uint16, 0, len(blob)/2)
		for i := 2; i+1 < len(blob); i += 2 {
			u = append(u, order.Uint16(blob[i:]))
		}
		blob = []byte(string(utf16.Decode(u)))
	}
	trimmed := bytes.TrimLeft(bytes.TrimPrefix(blob, []byte("\xef\xbb\xbf")), " \t\r\n")
	return blob, bytes.HasPrefix(trimmed, []byte("<")) || bytes.HasPrefix(trimmed, []byte(`{\rtf`))
}

func (s *search) zip(blob []byte, where string, depth int) {
	if r, err := zipio.NewReader(bytes.NewReader(blob), int64(len(blob)), s.lim); err == nil {
		s.text(r.Comment(), where)
		for _, e := range r.Entries() {
			s.text(e.Name, where)
			s.text(e.Comment, where)
		}
	} else {
		s.gap(where, "a package whose directory cannot be read")
	}
	for at := 0; ; at += 4 {
		i := bytes.Index(blob[at:], zipLocal)
		if i < 0 {
			return
		}
		at += i
		if at+30 > len(blob) {
			return
		}
		h := blob[at:]
		le := binary.LittleEndian
		flags, method, size := le.Uint16(h[6:]), le.Uint16(h[8:]), int(le.Uint32(h[18:]))
		start := 30 + int(le.Uint16(h[26:])) + int(le.Uint16(h[28:]))
		if start > len(h) {
			continue
		}
		name := join(where, string(h[30:30+int(le.Uint16(h[26:]))]))
		var content []byte
		switch {
		case flags&1 != 0:
			s.gap(name, "an encrypted entry")
		case method == zipio.Deflate:
			content = zipio.InflatePrefix(h[start:], min(s.lim.MaxPartSize, max(s.budget, 0))+1)
			if int64(len(content)) > s.lim.MaxPartSize {
				s.gap(name, "an entry larger than the part limit")
			}
		case method == zipio.Store:
			end := start + size
			if size == 0 && flags&8 != 0 {
				end = start + max(bytes.Index(h[start:], []byte("PK\x07\x08")), 0)
			}
			content = h[start:max(start, min(end, len(h)))]
		default:
			s.gap(name, "an unsupported compression method")
		}
		if !s.spend(len(content), name) {
			return
		}
		s.walk(content, name, depth+1)
	}
}

func (s *search) compound(blob []byte, where string, depth int) {
	f, err := cfbio.NewReader(bytes.NewReader(blob), int64(len(blob)), s.lim)
	if err != nil {
		s.gap(where, "a compound file that cannot be read")
		return
	}
	var visit func(dir string, level int)
	visit = func(dir string, level int) {
		for _, e := range f.List(dir) {
			path := e.Name
			if dir != "" {
				path = dir + "/" + e.Name
			}
			name := join(where, path)
			s.text(e.Name, name)
			if e.Storage {
				if level < 32 {
					visit(path, level+1)
				} else {
					s.gap(name, "nested too deeply")
				}
				continue
			}
			if e.Name == "EncryptedPackage" {
				s.gap(name, "encrypted content")
			}
			data, err := f.ReadFile(path)
			if err != nil {
				s.gap(name, "a stream that cannot be read")
				continue
			}
			if !s.spend(len(data), name) {
				return
			}
			s.walk(data, name, depth+1)
			s.macroSource(data, name)
		}
	}
	visit("", 0)
}

// macroSource decompresses every compressed container in a stream: the source
// of a macro module is stored that way after its compiled form ([MS-OVBA]
// 2.4.1).
func (s *search) macroSource(data []byte, where string) {
	for at := 0; at+3 <= len(data); at++ {
		if data[at] != 1 || data[at+2]&0xF0 != 0xB0 {
			continue
		}
		out, used := decompressVBA(data[at:])
		if len(out) == 0 || !s.spend(len(out), where) {
			continue
		}
		s.bytesOf(out, where)
		s.printable(out, where)
		at += used - 1
	}
}

// decompressVBA decodes a compressed container ([MS-OVBA] 2.4.1.3) and reports
// how many bytes of it were read.
func decompressVBA(b []byte) ([]byte, int) {
	var out []byte
	at := 1
	for at+2 <= len(b) {
		h := int(binary.LittleEndian.Uint16(b[at:]))
		if h&0x7000 != 0x3000 {
			break
		}
		end := min(at+(h&0x0FFF)+3, len(b))
		at += 2
		if h&0x8000 == 0 {
			out = append(out, b[at:end]...)
			at = end
			continue
		}
		start := len(out)
		for at < end {
			flags := b[at]
			at++
			for bit := 0; bit < 8 && at < end; bit++ {
				if flags&(1<<bit) == 0 {
					out = append(out, b[at])
					at++
					continue
				}
				if at+2 > end {
					return out, at
				}
				token := int(binary.LittleEndian.Uint16(b[at:]))
				at += 2
				bits := 4
				for 1<<bits < len(out)-start {
					bits++
				}
				length := token&(0xFFFF>>bits) + 3
				offset := token>>(16-bits) + 1
				if offset > len(out) || len(out)-start+length > 4096 {
					return out, at
				}
				for range length {
					out = append(out, out[len(out)-offset])
				}
			}
		}
	}
	return out, at
}

func (s *search) inflated(data []byte, where string, depth int) {
	out := zipio.InflatePrefix(data, min(s.lim.MaxPartSize, max(s.budget, 0)))
	if s.spend(len(out), where) {
		s.walk(out, where, depth+1)
	}
}

// png inflates the compressed text chunks of a picture (PNG 11.3.3).
func (s *search) png(blob []byte, where string, depth int) {
	for at := 8; at+8 <= len(blob); {
		n := int(binary.BigEndian.Uint32(blob[at:]))
		if n < 0 || n > len(blob)-at-8 {
			return
		}
		kind, body := string(blob[at+4:at+8]), blob[at+8:at+8+n]
		var packed []byte
		switch kind {
		case "zTXt", "iCCP":
			if i := bytes.IndexByte(body, 0); i >= 0 && i+2 <= len(body) {
				packed = body[i+2:]
			}
		case "iTXt":
			if i := bytes.IndexByte(body, 0); i >= 0 && i+3 <= len(body) && body[i+1] == 1 {
				if f := bytes.SplitN(body[i+3:], []byte{0}, 3); len(f) == 3 {
					packed = f[2]
				}
			}
		}
		if len(packed) > 2 {
			s.inflated(packed[2:], join(where, kind), depth)
		}
		at += 12 + n
	}
}

// gzip reads a gzip member (RFC 1952), the form of compressed metafiles.
func (s *search) gzip(blob []byte, where string, depth int) {
	if len(blob) < 10 {
		return
	}
	flags, at := blob[3], 10
	if flags&4 != 0 && at+2 <= len(blob) {
		at += 2 + int(binary.LittleEndian.Uint16(blob[at:]))
	}
	for _, bit := range []byte{8, 16} {
		if flags&bit != 0 && at < len(blob) {
			at += bytes.IndexByte(blob[at:], 0) + 1
		}
	}
	if flags&2 != 0 {
		at += 2
	}
	if at < len(blob) {
		s.inflated(blob[at:], join(where, "gzip"), depth)
	}
}

var (
	base64Run = regexp.MustCompile(`[A-Za-z0-9+/]{12,}={0,2}`)
	hexRun    = regexp.MustCompile(`(?:[0-9A-Fa-f]{2}){4,}`)
	rtfHex    = regexp.MustCompile(`\\'[0-9a-fA-F]{2}`)
	rtfMarks  = regexp.MustCompile(`\\[a-z]+-?\d* ?|[{}\r\n]`)
	tags      = regexp.MustCompile(`<[^>]*>`)
)

// wrapped reports text that is nothing but base64 and white space.
func wrapped(blob []byte) bool {
	for _, c := range blob {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.IndexByte("+/= \t\r\n", c) >= 0) {
			return false
		}
	}
	return true
}

// decoded undoes the encodings bytes are commonly carried in.
func (s *search) decoded(blob []byte, where string, depth int) {
	// Base64 is often broken into lines, in XML and in mail-like chunks.
	if bytes.IndexByte(blob, '\n') >= 0 && (wrapped(blob) || bytes.Contains(blob, []byte("base64"))) {
		s.decoded(bytes.Join(bytes.Fields(blob), nil), where, depth)
	}
	for _, m := range base64Run.FindAll(blob, -1) {
		m = bytes.TrimRight(m, "=")
		for shift := range 4 {
			part := m[min(shift, len(m)):]
			if len(part)%4 == 1 {
				part = part[:len(part)-1]
			}
			if len(part) < 8 {
				continue
			}
			out := make([]byte, base64.RawStdEncoding.DecodedLen(len(part)))
			n, err := base64.RawStdEncoding.Decode(out, part)
			if err != nil {
				continue
			}
			out = out[:n]
			s.bytesOf(out, where)
			if shift == 0 && (bytes.HasPrefix(out, zipLocal) || bytes.HasPrefix(out, []byte(cfbio.Magic))) {
				s.walk(out, join(where, "base64"), depth+1)
			}
		}
	}
	for _, m := range hexRun.FindAll(blob, -1) {
		out := make([]byte, len(m)/2)
		if _, err := hex.Decode(out, m); err == nil {
			s.bytesOf(out, where)
		}
	}
	if bytes.IndexByte(blob, '%') >= 0 {
		if u, err := url.PathUnescape(string(blob)); err == nil {
			s.bytesOf([]byte(u), where)
		} else {
			s.bytesOf(percent(blob), where)
		}
	}
	if bytes.Contains(blob, []byte("=3D")) || bytes.Contains(blob, []byte("=\r\n")) || bytes.Contains(blob, []byte("=\n")) {
		q := quotedPrintable(blob)
		s.bytesOf(q, where)
		s.text(html.UnescapeString(tags.ReplaceAllString(string(q), "")), where)
	}
	if bytes.Contains(blob, []byte(`{\rtf`)) {
		plain := rtfHex.ReplaceAllFunc(blob, func(m []byte) []byte {
			v, _ := strconv.ParseUint(string(m[2:]), 16, 8)
			return []byte{byte(v)}
		})
		s.bytesOf(plain, where)
		s.text(string(rtfMarks.ReplaceAll(plain, nil)), where)
	}
}

func percent(b []byte) []byte {
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] == '%' && i+2 < len(b) {
			if v, err := strconv.ParseUint(string(b[i+1:i+3]), 16, 8); err == nil {
				out = append(out, byte(v))
				i += 2
				continue
			}
		}
		out = append(out, b[i])
	}
	return out
}

// quotedPrintable decodes RFC 2045 6.7, leniently.
func quotedPrintable(b []byte) []byte {
	b = bytes.ReplaceAll(bytes.ReplaceAll(b, []byte("=\r\n"), nil), []byte("=\n"), nil)
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] == '=' && i+2 < len(b) {
			if v, err := strconv.ParseUint(string(b[i+1:i+3]), 16, 8); err == nil {
				out = append(out, byte(v))
				i += 2
				continue
			}
		}
		out = append(out, b[i])
	}
	return out
}
