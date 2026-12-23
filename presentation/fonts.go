package presentation

import (
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/eot"
	"recursiveai.org/go/onedocument/opc"
)

// EmbeddedFont is a font stored in the presentation.
type EmbeddedFont struct {
	// Family is the name the presentation uses for it.
	Family       string
	Bold, Italic bool
	// Data is the font file, taken out of the Embedded OpenType wrapping where
	// the part has one. PowerPoint may embed only the characters in use.
	Data []byte
}

// The bounds on the embedded fonts of one presentation.
const (
	maxEmbeddedFonts = 256
	maxEmbeddedBytes = 256 << 20
)

// EmbeddedFonts returns the fonts of the embedded font list (ECMA-376 Part 1,
// 19.2.1.10), in its order, at most 256 of them and 256 MiB in all. A font part
// holds an Embedded OpenType file or a font as it is (15.2.13); one that cannot
// be read is a defect and is left out.
func (p *Presentation) EmbeddedFonts() []EmbeddedFont {
	list := p.Node().Child(nsP, "embeddedFontLst")
	if list.IsZero() {
		return nil
	}
	rels, err := p.main.Relationships()
	if err != nil {
		return nil
	}
	var out []EmbeddedFont
	total := 0
	read := map[*opc.Part][]byte{}
	for entry := range list.Elements() {
		family := attr(entry.Child(nsP, "font"), "typeface")
		if !entry.Is(nsP, "embeddedFont") || family == "" {
			continue
		}
		for _, style := range []struct {
			name         string
			bold, italic bool
		}{{"regular", false, false}, {"bold", true, false}, {"italic", false, true}, {"boldItalic", true, true}} {
			n := entry.Child(nsP, style.name)
			if n.IsZero() || len(out) >= maxEmbeddedFonts {
				continue
			}
			id, _ := n.Attr(nsR, "id")
			rel, ok := rels.ByID(id)
			if !ok {
				continue
			}
			part := rels.Part(rel)
			if part == nil {
				continue
			}
			data, seen := read[part]
			if !seen {
				if data, err = part.Data(); err == nil && eot.Is(data) {
					data, err = eot.Font(data)
				}
				if err != nil {
					p.report("pptx.font-unreadable", diag.Dropped, diag.Location{Part: part.Name()},
						"the embedded font cannot be read: "+err.Error())
					data = nil
				}
				read[part] = data
			}
			if len(data) == 0 || len(data) > maxEmbeddedBytes-total {
				continue
			}
			total += len(data)
			out = append(out, EmbeddedFont{Family: family, Bold: style.bold, Italic: style.italic, Data: data})
		}
	}
	return out
}
