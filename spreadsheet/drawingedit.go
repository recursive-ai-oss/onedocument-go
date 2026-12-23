package spreadsheet

import "recursiveai.org/go/onedocument/markup"

// editDrawings calls f with the root element (xdr:wsDr) of each drawing of the
// sheet, the pictures, shapes and charts that lie over its cells. When f
// reports that it changed the tree, the drawing is written again; otherwise the
// part stays as it was. A sheet without drawings does not call f.
func (s *Sheet) editDrawings(f func(root markup.Node) (changed bool)) error {
	if err := s.Load(); err != nil {
		return err
	}
	for _, part := range s.related(relDrawing) {
		x, err := s.wb.xml(part)
		if err != nil {
			return err
		}
		if f(x.root()) {
			x.touch()
		}
	}
	return nil
}
