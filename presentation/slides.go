package presentation

import (
	"bytes"
	"context"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/officecrypt"
	"strconv"

	"recursiveai.org/go/onedocument/opc"
)

// SlideFormatting says which design a slide from another presentation takes.
type SlideFormatting uint8

// The two choices.
const (
	// KeepSourceFormatting brings the slide's master, layouts and theme along,
	// or reuses an identical master that is already there.
	KeepSourceFormatting SlideFormatting = iota
	// UseDestinationFormatting puts the slide on the layout of this
	// presentation with the same name, else the same type, else the first.
	UseDestinationFormatting
)

func (p *Presentation) matchingLayout(from *Layout) *Layout {
	var first, sameType *Layout
	for m := range p.Masters() {
		for l := range m.Layouts() {
			if first == nil {
				first = l
			}
			if from == nil {
				return first
			}
			if l.Name() == from.Name() {
				return l
			}
			if sameType == nil && l.Type() == from.Type() {
				sameType = l
			}
		}
	}
	if sameType != nil {
		return sameType
	}
	return first
}

// InsertSlides adds copies of slides, in the order given, so that the first
// lands at position at; a negative at appends. The slides are all of one
// presentation: of this one, they are duplicated with their own layouts and
// formatting is ignored. The result says what was added; after an error it
// says what had been added by then.
func (p *Presentation) InsertSlides(slides []*Slide, at int, formatting SlideFormatting) (out Insertion, err error) {
	if at < 0 {
		at = p.SlideCount()
	}
	if at > p.SlideCount() {
		return out, p.invalid("pptx.slide-index", "there is no slide position "+strconv.Itoa(at))
	}
	for _, s := range slides {
		if s == nil || s.p != slides[0].p {
			return out, p.invalid("pptx.import-source", "the slides are not of one presentation")
		}
	}
	before := p.carried()
	out.Slides = make([]*Slide, 0, len(slides))
	defer func() {
		after := p.carried()
		out.Masters, out.Layouts, out.Images = after.Masters-before.Masters, after.Layouts-before.Layouts, after.Images-before.Images
	}()
	for i, s := range slides {
		var n *Slide
		var err error
		switch {
		case s.p == p:
			n, err = p.CopySlide(s)
		case formatting == UseDestinationFormatting:
			n, err = p.ImportSlide(s, p.matchingLayout(s.Layout()))
		default:
			n, err = p.ImportSlide(s, nil)
		}
		if err != nil {
			return out, err
		}
		if err := p.MoveSlide(n, at+i); err != nil {
			return out, err
		}
		out.Slides = append(out.Slides, n)
	}
	return out, nil
}

// ExtractSlides returns a new presentation that holds count slides from start,
// with the masters they use and nothing of the other slides. This presentation
// is not changed.
func (p *Presentation) ExtractSlides(start, count int) (*Presentation, error) {
	if start < 0 || count < 1 || start > p.SlideCount()-count {
		return nil, p.invalid("pptx.slide-index", "there are no such slides")
	}
	var buf bytes.Buffer
	if _, err := p.WriteToContext(context.Background(), &buf, officecrypt.WithoutEncryption()); err != nil {
		return nil, err
	}
	out, err := OpenBytes(buf.Bytes(), WithLimits(p.lim))
	if err != nil {
		return nil, err
	}
	all := out.listSlides()
	for i := len(all) - 1; i >= 0; i-- {
		if i < start || i >= start+count {
			if err := out.RemoveSlide(all[i]); err != nil {
				return nil, err
			}
		}
	}
	out.protection = p.protection
	return out, out.pruneMasters()
}

// SplitEvery returns the presentation cut into pieces of n slides, the last one
// with what is left; see [Presentation.ExtractSlides].
func (p *Presentation) SplitEvery(n int) ([]*Presentation, error) {
	return p.SplitEveryContext(context.Background(), n)
}

// SplitEveryContext is [Presentation.SplitEvery], abandoned between pieces
// with the error of ctx when ctx is done, without any pieces. p is not
// changed.
func (p *Presentation) SplitEveryContext(ctx context.Context, n int) ([]*Presentation, error) {
	if n < 1 {
		return nil, p.invalid("pptx.slide-index", "a piece needs a slide")
	}
	var out []*Presentation
	total := p.SlideCount()
	check := stop.New(ctx)
	for at := 0; at < total; at += n {
		if err := check.Err(); err != nil {
			return nil, err
		}
		piece, err := p.ExtractSlides(at, min(n, total-at))
		if err != nil {
			return nil, err
		}
		out = append(out, piece)
	}
	if err := check.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// pruneMasters removes the masters that no slide uses, keeping at least one.
func (p *Presentation) pruneMasters() error {
	used := map[*opc.Part]bool{}
	for _, s := range p.listSlides() {
		if l := s.Layout(); l != nil {
			if m := l.Master(); m != nil {
				used[m.part] = true
			}
		}
	}
	if len(used) == 0 {
		return nil
	}
	rels, err := p.main.Relationships()
	if err != nil {
		return err
	}
	var gone []*opc.Part
	list := p.Node().Child(nsP, "sldMasterIdLst")
	for e := range list.Elements() {
		for rel := range rels.All() {
			if t := rels.Part(rel); rel.ID == relID(e) && t != nil && !used[t] {
				gone = append(gone, t)
				rels.Remove(rel.ID)
				if err := e.Remove(); err != nil {
					return err
				}
				break
			}
		}
	}
	if len(gone) == 0 {
		return nil
	}
	var roots []*opc.Part
	for rel := range p.pkg.Relationships().All() {
		roots = append(roots, p.pkg.Relationships().Part(rel))
	}
	keep := reachable(roots, nil)
	candidates := reachable(gone, nil)
	var doomed []*opc.Part
	for part := range p.pkg.Parts() {
		if candidates[part] && !keep[part] {
			doomed = append(doomed, part)
		}
	}
	for _, part := range doomed {
		p.drop(part)
	}
	p.relist()
	return nil
}
