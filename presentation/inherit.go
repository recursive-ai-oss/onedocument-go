package presentation

// parents returns the surface followed by those it inherits from, the nearest
// first.
func (s *surface) parents() []*surface {
	chain := []*surface{s}
	switch self := s.self.(type) {
	case *Slide:
		if l := self.Layout(); l != nil {
			chain = append(chain, l.surface)
			if m := l.Master(); m != nil {
				chain = append(chain, m.surface)
			}
		}
	case *Layout:
		if m := self.Master(); m != nil {
			chain = append(chain, m.surface)
		}
	case *Notes:
		if m := s.p.NotesMaster(); m != nil {
			chain = append(chain, m.surface)
		}
	}
	return chain
}

// ShowsMasterShapes reports whether the shapes of the layout, for a slide, or of
// the master, for a layout, that are not placeholders are drawn behind its own
// (ECMA-376 Part 1, 19.3.1.38, showMasterSp).
func (s *surface) ShowsMasterShapes() bool { return boolAttr(s.Node(), "showMasterSp", true) }

// HeaderFooterFlags is p:hf of a master or layout: which of the header and
// footer placeholders are in use (ECMA-376 Part 1, 19.3.1.25).
type HeaderFooterFlags struct {
	SlideNumber, Header, Footer, Date bool
}

// HeaderFooterFlags returns the p:hf of the surface or of the nearest parent
// that has one. Where there is none, everything is false; where there is one,
// each flag is true unless it says otherwise.
func (s *surface) HeaderFooterFlags() HeaderFooterFlags {
	for _, c := range s.parents() {
		if n := c.Node().Child(nsP, "hf"); !n.IsZero() {
			return HeaderFooterFlags{boolAttr(n, "sldNum", true), boolAttr(n, "hdr", true), boolAttr(n, "ftr", true), boolAttr(n, "dt", true)}
		}
	}
	return HeaderFooterFlags{}
}
