package leak

import (
	"html"
	"io"
	"regexp"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// What a piece of text is, which decides the readings it belongs to.
const (
	deleted uint8 = 1 << iota
	inserted
	instruction
	choice
	fallback
	hidden
	ruby // the phonetic guide above Word text
)

// readings are the ways a paragraph can be read: a reading leaves out the
// pieces that carry one of its flags.
var readings = []uint8{
	fallback, choice,
	fallback | deleted | instruction, choice | deleted | instruction,
	fallback | deleted | instruction | hidden,
	fallback | inserted | instruction,
	fallback | ruby | instruction, fallback | ruby | deleted | instruction | hidden,
}

type piece struct {
	text  string
	flags uint8
}

type unit struct {
	pieces []piece
}

type frame struct {
	name   string
	flags  uint8
	unit   *unit // set on the element that opens a unit
	direct strings.Builder
}

var headerCodes = regexp.MustCompile(`&"[^"]*"|&\d+|&K[0-9A-Fa-f]{6}|&K\d\d[+-]\d{3}|&[A-Za-z+\-]`)

func unitName(name string) bool {
	switch name {
	case "p", "si", "is", "text", "rPh":
		return true
	}
	return false
}

// markup searches XML as a reader has it: references resolved, and the text of
// a paragraph or string joined across runs, fields and revisions.
func (s *search) markup(data []byte, where string, depth int) {
	s.bytesOf(data, where)
	r := markup.NewBytesReader(data, markup.WithLimits(s.lim))
	root := &frame{unit: &unit{}}
	stack := []*frame{root}
	units := []*unit{root.unit}
	var everything strings.Builder
	value := func(v string) {
		s.text(v, where)
		if len(v) >= 8 {
			s.decoded([]byte(v), where, depth)
		}
	}
	add := func(t string, flags uint8) {
		u := units[len(units)-1]
		u.pieces = append(u.pieces, piece{t, flags})
	}
	close := func(f *frame) {
		if t := f.direct.String(); t != "" {
			value(t)
			if strings.HasSuffix(f.name, "Header") || strings.HasSuffix(f.name, "Footer") {
				s.text(headerCodes.ReplaceAllString(t, ""), where)
			}
		}
		if f.unit != nil {
			s.unit(f.unit, where)
		}
	}
	for {
		event, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			// Not well-formed: read it as leniently as a consumer might.
			lenient := html.UnescapeString(string(data))
			s.text(lenient, where)
			s.text(tags.ReplaceAllString(lenient, ""), where)
			s.decoded(data, where, depth)
			if !looksHTML(data) {
				s.gap(where, "markup that is not well-formed")
			}
			break
		}
		switch event {
		case markup.StartElement:
			qname := string(r.QName())
			s.text(qname, where)
			name := qname[strings.IndexByte(qname, ':')+1:]
			parent := stack[len(stack)-1]
			f := &frame{name: name, flags: parent.flags}
			switch name {
			case "del", "moveFrom", "delText":
				f.flags |= deleted
			case "ins", "moveTo":
				f.flags |= inserted
			case "instrText":
				f.flags |= instruction
			case "delInstrText":
				f.flags |= instruction | deleted
			case "Choice":
				f.flags |= choice
			case "Fallback":
				f.flags |= fallback
			case "rt":
				f.flags |= ruby
			case "noBreakHyphen":
				if parent.name == "r" {
					add("-", parent.flags)
				}
			case "vanish", "specVanish":
				// The properties of a run come before its text, so the run is
				// marked through them.
				if len(stack) >= 2 && parent.name == "rPr" && stack[len(stack)-2].name == "r" {
					stack[len(stack)-2].flags |= hidden
				}
			case "tab", "ptab":
				if parent.name == "r" {
					add("\t", parent.flags)
				}
			case "br", "cr":
				if parent.name == "r" || parent.name == "p" {
					add("\n", parent.flags)
				}
			}
			if unitName(name) {
				f.unit = &unit{}
				units = append(units, f.unit)
			}
			stack = append(stack, f)
			for k, v := range r.Attrs() {
				s.text(string(k), where)
				value(string(v))
			}
		case markup.EndElement:
			if len(stack) > 1 {
				f := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if f.unit != nil {
					units = units[:len(units)-1]
				}
				close(f)
			}
		case markup.CharData:
			t := string(r.Text())
			f := stack[len(stack)-1]
			f.direct.WriteString(t)
			everything.WriteString(t)
			switch f.name {
			case "t", "delText", "instrText", "delInstrText", "text", "tspan", "textPath":
				flags := f.flags
				if len(stack) >= 2 {
					flags |= stack[len(stack)-2].flags
				}
				add(t, flags)
			}
		case markup.Comment, markup.ProcInst:
			value(string(r.Raw()))
		}
	}
	for _, f := range slices.Backward(stack) {
		close(f)
	}
	// Markup held as text, as in chunks of HTML.
	if all := everything.String(); strings.Contains(all, "<") {
		s.text(tags.ReplaceAllString(all, ""), where)
	}
	if looksHTML(data) {
		s.text(html.UnescapeString(tags.ReplaceAllString(string(data), "")), where)
	}
}

func looksHTML(data []byte) bool {
	head := strings.ToLower(string(data[:min(len(data), 4096)]))
	return strings.Contains(head, "<html") || strings.Contains(head, "<!doctype html")
}

func (s *search) unit(u *unit, where string) {
	seen := map[string]bool{}
	for _, without := range readings {
		var all, shown, code strings.Builder
		for _, p := range u.pieces {
			if p.flags&without != 0 {
				continue
			}
			all.WriteString(p.text)
			if p.flags&instruction != 0 {
				code.WriteString(p.text)
			} else {
				shown.WriteString(p.text)
			}
		}
		for _, t := range []string{all.String(), shown.String(), code.String()} {
			if !seen[t] {
				seen[t] = true
				s.text(t, where)
			}
		}
	}
}
