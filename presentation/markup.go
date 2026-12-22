package presentation

// EmbedPicture makes a picture part of the presentation, or finds the one with
// the same bytes, and returns the id of the surface's relationship to it, for
// markup given to [Slide.SetShapeTree]. The data is as for AddPicture.
func (s *surface) EmbedPicture(data []byte) (string, error) {
	if err := s.writable(); err != nil {
		return "", err
	}
	return s.embed(data)
}

// SetShapeTree replaces the p:spTree element of the surface with xml, which may
// use the namespace prefixes declared where the old element stood. It is for
// callers that rebuild shapes as markup; the other methods are safer.
//
// Animations and connectors of shapes that are no longer there are removed,
// as are relationships, with the parts only they reach, that the old shapes
// named and nothing names now. Nodes and shapes taken from the old tree must
// not be used again.
func (s *surface) SetShapeTree(xml string) error {
	if err := s.writable(); err != nil {
		return err
	}
	tree := s.tree()
	if tree.IsZero() {
		return s.p.invalid("pptx.no-shape-tree", "the part has no shape tree")
	}
	old := relationshipIDs(tree)
	shapes := map[string]bool{}
	for n := range tree.Descendants() {
		if n.Is(nsP, "cNvPr") {
			shapes[attr(n, "id")] = true
		}
	}
	if _, err := tree.ReplaceXML(xml); err != nil {
		return err
	}
	if err := s.forget(shapes); err != nil {
		return err
	}
	return s.release(old)
}
