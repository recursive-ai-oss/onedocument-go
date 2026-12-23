package document

import (
	"encoding/hex"
	"maps"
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
	// SplitPageBreak puts the mark of a paragraph that ends in a page break on
	// the next page, as an empty line (w:splitPgBreakAndParaMark). Without it
	// the mark stays with the break.
	SplitPageBreak bool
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
		SplitPageBreak:      onChild(compat, "splitPgBreakAndParaMark"),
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

// FontDescription is what the font table says about a font the document names
// (ECMA-376 Part 1, 17.8.3).
type FontDescription struct {
	Family string
	// Class is the w:family value: "roman", "swiss", "modern", "script",
	// "decorative", "auto" or "".
	Class string
	// Panose is the PANOSE number as stored, or "".
	Panose string
}

// maxFontDescriptions bounds the fonts described.
const maxFontDescriptions = 4096

// FontDescriptions returns the fonts of the font table, in its order, at most
// 4096 of them.
func (d *Document) FontDescriptions() []FontDescription {
	root := d.root(d.related("fontTable"), "fonts")
	if root.IsZero() {
		return nil
	}
	var out []FontDescription
	for font := range kids(root) {
		if !isW(font, "font") || len(out) >= maxFontDescriptions {
			continue
		}
		f := FontDescription{}
		f.Family, _ = font.Attr(font.NamespaceURI(), "name")
		for c := range kids(font) {
			switch wName(c) {
			case "family":
				f.Class, _ = c.Attr(c.NamespaceURI(), "val")
			case "panose1":
				f.Panose, _ = c.Attr(c.NamespaceURI(), "val")
			}
		}
		out = append(out, f)
	}
	return out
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

// NoteSeparator returns the note that is drawn between the text and the notes
// of one kind, or with continuation the one drawn above a note carried over
// from the page before (ECMA-376 Part 1, 17.11.23). The kind is [FootnoteStory]
// or [EndnoteStory]; ok is false where the document has no such note.
func (d *Document) NoteSeparator(kind StoryKind, continuation bool) (*Story, bool) {
	rel, local := "footnotes", "footnote"
	if kind == EndnoteStory {
		rel, local = "endnotes", "endnote"
	}
	want := "separator"
	if continuation {
		want = "continuationSeparator"
	}
	p := d.related(rel)
	for c := range kids(d.root(p, rel)) {
		if isW(c, local) && attrS(c, "type") == want {
			id, _ := intAttr(c, "id")
			return &Story{container{d, p, c}, kind, id}, true
		}
	}
	return nil, false
}

// DetachedParagraphs reads paragraphs written as the WordprocessingML content of
// a body, with the prefix w, and resolves their formatting against the styles of
// the document as if they stood in it. They are not part of the document: it is
// not changed, and editing them changes nothing that is saved. Layout uses this
// for content it builds itself, such as a table of contents.
func (d *Document) DetachedParagraphs(content string) ([]Paragraph, error) {
	doc, err := markup.Parse([]byte(`<w:body xmlns:w="` + nsW + `">` + content + `</w:body>`))
	if err != nil {
		return nil, err
	}
	// A view of the document with its own cache, so that what is resolved for
	// these paragraphs goes when they do.
	d.mu.Lock()
	view := &Document{pkg: d.pkg, main: d.main, lim: d.lim, log: d.log, trees: maps.Clone(d.trees), parsed: slices.Clone(d.parsed)}
	d.mu.Unlock()
	var out []Paragraph
	for c := range kids(doc.Root()) {
		if isW(c, "p") {
			out = append(out, Paragraph{view, d.main, c})
		}
	}
	return out, nil
}
