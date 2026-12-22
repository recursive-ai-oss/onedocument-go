package document

import (
	"encoding/hex"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// What laying a document out needs beyond its content.

// LayoutSettings are the document settings that change where text goes.
type LayoutSettings struct {
	// CompatibilityMode is the version of Word whose layout the document asks
	// for, 12 when it names none ([MS-DOCX] 2.3.5).
	CompatibilityMode int
	// MirrorMargins swaps the left and right margins on even pages.
	MirrorMargins bool
	// GutterAtTop puts the gutter at the top of the page instead of the side.
	GutterAtTop bool
	// NoExpandBeforeBreak leaves a justified line that ends in a line break
	// unspread (w:doNotExpandShiftReturn).
	NoExpandBeforeBreak bool
}

// LayoutSettings returns the settings that change layout.
func (d *Document) LayoutSettings() LayoutSettings {
	root := d.secondary("settings", "settings")
	compat := child(root, "compat")
	s := LayoutSettings{
		CompatibilityMode:   12,
		MirrorMargins:       onChild(root, "mirrorMargins"),
		GutterAtTop:         onChild(root, "gutterAtTop"),
		NoExpandBeforeBreak: onChild(compat, "doNotExpandShiftReturn"),
	}
	for c := range kids(compat) {
		if isW(c, "compatSetting") && attrS(c, "name") == "compatibilityMode" {
			if v, ok := intAttr(c, "val"); ok && v > 0 {
				s.CompatibilityMode = v
			}
		}
	}
	return s
}

// StatedMargins returns the cell margins that the table style, the table or the
// cell states. [Cell.Format] fills the others with the values of the standard;
// Word uses none where nothing states them.
func (c Cell) StatedMargins() Margins {
	ti := c.t.info()
	table := ti.props
	row := c.node.Parent()
	for row.Kind() == markup.ElementNode && !isW(row, "tr") {
		row = row.Parent()
	}
	table.overlay(parseTableProperties(child(row, "tblPrEx")))
	var cell CellProperties
	cell.overlay(ti.style.base.cell)
	for _, i := range ti.cells[c.node].conditions {
		if l := ti.style.parts[i]; l != nil {
			cell.overlay(l.cell)
		}
	}
	cell.overlay(c.Direct())
	m := table.CellMargins
	m.overlay(cell.Margins)
	return m
}

// EmbeddedFont is a font stored in the document.
type EmbeddedFont struct {
	// Family is the name the document uses for it.
	Family       string
	Bold, Italic bool
	// Data is the font file, with the obfuscation of the package removed.
	Data []byte
}

// EmbeddedFonts returns the fonts the font table embeds. One that cannot be
// read is a defect and is left out.
func (d *Document) EmbeddedFonts() []EmbeddedFont {
	table := d.related("fontTable")
	root := d.root(table, "fonts")
	if root.IsZero() {
		return nil
	}
	rels, err := table.Relationships()
	if err != nil {
		d.once("docx.relationships-unreadable", table.Name(), err.Error())
		return nil
	}
	var out []EmbeddedFont
	total := 0
	for font := range kids(root) {
		if !isW(font, "font") {
			continue
		}
		for c := range kids(font) {
			name := wName(c)
			switch name {
			case "embedRegular", "embedBold", "embedItalic", "embedBoldItalic":
			default:
				continue
			}
			id, _ := c.Attr(nsR, "id")
			rel, ok := rels.ByID(id)
			if !ok {
				continue
			}
			part := rels.Part(rel)
			if part == nil {
				continue
			}
			data, err := part.Data()
			if err == nil {
				if total += len(data); total > maxEmbeddedFonts {
					d.once("docx.embedded-fonts-too-large", part.Name(), "further embedded fonts are not read")
					return out
				}
				data, ok = deobfuscate(data, attrS(c, "fontKey"))
			}
			if err != nil || !ok {
				d.once("docx.embedded-font-unreadable", part.Name(), "an embedded font could not be read")
				continue
			}
			out = append(out, EmbeddedFont{
				Family: attrS(font, "name"),
				Bold:   name == "embedBold" || name == "embedBoldItalic",
				Italic: name == "embedItalic" || name == "embedBoldItalic",
				Data:   data,
			})
		}
	}
	return out
}

// maxEmbeddedFonts bounds the fonts of one document held in memory.
const maxEmbeddedFonts = 256 << 20

// deobfuscate undoes the obfuscation of an embedded font: the first 32 bytes
// are combined with the bytes of the key, last first (ECMA-376 Part 1,
// 17.8.1). An empty key is a font that is not obfuscated.
func deobfuscate(data []byte, key string) ([]byte, bool) {
	if key == "" {
		return data, true
	}
	b, err := hex.DecodeString(strings.ReplaceAll(strings.Trim(key, "{}"), "-", ""))
	if err != nil || len(b) != 16 || len(data) < 32 {
		return nil, false
	}
	slices.Reverse(b)
	out := slices.Clone(data)
	for i := range 32 {
		out[i] ^= b[i%16]
	}
	return out, true
}
