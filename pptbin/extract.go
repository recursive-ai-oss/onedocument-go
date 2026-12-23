package pptbin

import (
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/officeart"
)

// ExtractText returns the text of the slides and their notes, in presentation
// order, each paragraph and each line break on a line of its own. The text of
// masters is not part of it, and computed characters such as slide numbers are
// left as the file has them.
func (f *File) ExtractText() (string, error) {
	var out strings.Builder
	write := func(block *textBlock) error {
		if block == nil || len(block.text) == 0 {
			return nil
		}
		s := strings.Map(func(r rune) rune {
			if r == '\r' || r == 0x0B {
				return '\n'
			}
			return r
		}, string(utf16.Decode(block.text)))
		// A text may be shown by any number of shapes.
		if int64(out.Len()+len(s)) >= f.lim.MaxTotalSize {
			return &diag.LimitError{Limit: "MaxTotalSize", Max: f.lim.MaxTotalSize}
		}
		out.WriteString(s)
		out.WriteByte('\n')
		return nil
	}
	var walk func(shapes []officeart.Shape, outline []*textBlock) error
	walk = func(shapes []officeart.Shape, outline []*textBlock) error {
		for i := range shapes {
			s := &shapes[i]
			if s.Flags&(flagBackground|officeart.FlagDeleted) != 0 {
				continue
			}
			if box, ok := officeart.Child(s.Data, officeart.ClientTextbox); ok {
				records := childRecords(box.Data)
				var block *textBlock
				for _, r := range records {
					if r.Type == rtOutlineRef && len(r.Data) >= 4 {
						if n := int(int32(le.Uint32(r.Data))); n >= 0 && n < len(outline) {
							block = outline[n]
						}
					}
				}
				if block == nil {
					if blocks := textBlocks(records); len(blocks) > 0 {
						block = blocks[0]
					}
				}
				if err := write(block); err != nil {
					return err
				}
			}
			if err := walk(s.Children, outline); err != nil {
				return err
			}
		}
		return nil
	}
	page := func(data []byte, outline []*textBlock) error {
		return walk(officeart.Shapes(child(child(data, rtDrawing), officeart.DgContainer), f.lim), outline)
	}
	notes := map[uint32]uint32{} // by identifier
	for _, n := range f.notes {
		notes[n.NotesID] = n.persistID
	}
	for _, s := range f.slides {
		if r, ok := f.object(s.persistID, rtSlide); ok {
			if err := page(r.Data, textBlocks(s.outline)); err != nil {
				return "", err
			}
		}
		if id, ok := notes[s.NotesID]; ok {
			if r, ok := f.object(id, rtNotes); ok {
				if err := page(r.Data, nil); err != nil {
					return "", err
				}
			}
		}
	}
	return strings.TrimSuffix(out.String(), "\n"), nil
}
