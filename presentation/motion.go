package presentation

import (
	"slices"

	"recursiveai.org/go/onedocument/markup"
)

// The timeline elements that act on one target (ECMA-376 Part 1, 19.5).
var behaviours = []string{"anim", "animClr", "animEffect", "animMotion", "animRot", "animScale", "cmd", "set", "audio", "video"}

// forget removes what on the surface points at shapes that are gone, given by
// their ids: the ends of connectors, and animations and their build steps.
func (s *surface) forget(ids map[string]bool) error {
	// A shape of another branch of alternate content may still have the id.
	for n := range s.tree().Descendants() {
		if n.Is(nsP, "cNvPr") {
			delete(ids, attr(n, "id"))
		}
	}
	if len(ids) == 0 {
		return nil
	}
	var ends, targets, builds []markup.Node
	for n := range s.Node().Descendants() {
		switch {
		case (n.Is(nsA, "stCxn") || n.Is(nsA, "endCxn")) && ids[attr(n, "id")]:
			ends = append(ends, n)
		case (n.Is(nsP, "spTgt") || n.Is(nsP, "inkTgt")) && ids[attr(n, "spid")]:
			targets = append(targets, n)
		case n.Parent().Is(nsP, "bldLst") && ids[attr(n, "spid")]:
			builds = append(builds, n)
		}
	}
	for _, n := range ends {
		if err := n.Remove(); err != nil {
			return err
		}
	}
	for _, n := range targets {
		if err := dropTarget(n); err != nil {
			return err
		}
	}
	for _, n := range builds {
		list := n.Parent()
		if err := n.Remove(); err != nil {
			return err
		}
		if list.FirstElement().IsZero() {
			if err := list.Remove(); err != nil {
				return err
			}
		}
	}
	return nil
}

func attached(n markup.Node) bool {
	for ; !n.IsZero(); n = n.Parent() {
		if n == n.Document().Root() {
			return true
		}
	}
	return false
}

// dropTarget removes the behaviour or trigger that names a target, and the
// steps of the timeline that are left with nothing to do, so that what stays is
// still valid.
func dropTarget(target markup.Node) error {
	if !attached(target) {
		return nil
	}
	n := target.Parent()
	for !n.IsZero() && !n.Is(nsP, "cond") && !(n.Name().Space == nsP && slices.Contains(behaviours, n.LocalName())) {
		n = n.Parent()
	}
	if n.IsZero() {
		return nil
	}
	up := n.Parent()
	if n.LocalName() == "cond" {
		if err := n.Remove(); err != nil {
			return err
		}
		if !up.FirstElement().IsZero() {
			return nil
		}
		// A sequence started by clicking the shape goes as a whole; an empty
		// list of conditions alone is not allowed.
		node := up.Parent()
		if up.LocalName() == "stCondLst" && attr(node, "nodeType") == "interactiveSeq" {
			return dropStep(node.Parent())
		}
		return up.Remove()
	}
	if err := n.Remove(); err != nil {
		return err
	}
	return prune(up)
}

// dropStep removes a p:par or p:seq and prunes what held it.
func dropStep(step markup.Node) error {
	up := step.Parent()
	if err := step.Remove(); err != nil {
		return err
	}
	return prune(up)
}

// prune removes a list of timeline nodes that has become empty, with the step
// whose list it was.
func prune(list markup.Node) error {
	if !(list.Is(nsP, "childTnLst") || list.Is(nsP, "subTnLst")) || !list.FirstElement().IsZero() {
		return nil
	}
	node := list.Parent()
	if err := list.Remove(); err != nil {
		return err
	}
	if !node.Is(nsP, "cTn") || attr(node, "nodeType") == "tmRoot" ||
		!node.Child(nsP, "childTnLst").IsZero() || !node.Child(nsP, "subTnLst").IsZero() {
		return nil
	}
	if step := node.Parent(); step.Is(nsP, "par") || step.Is(nsP, "seq") {
		return dropStep(step)
	}
	return nil
}

// HasTransition reports whether the slide says how it appears in the show.
func (s *Slide) HasTransition() bool { return s.hasChild("transition") }

// HasAnimations reports whether the slide has a timeline, p:timing, which holds
// its animations and the playing of its media.
func (s *Slide) HasAnimations() bool { return s.hasChild("timing") }

func (s *Slide) hasChild(local string) bool {
	for n := range consumer.Children(s.Node()) {
		if n.LocalName() == local {
			return true
		}
	}
	return false
}

// CustomShow is a named selection of slides in an order of its own.
type CustomShow struct {
	Name   string
	Slides []*Slide
}

// CustomShows returns the custom shows of the presentation. A slide may be in a
// show more than once.
func (p *Presentation) CustomShows() []CustomShow {
	slides := p.listSlides()
	var out []CustomShow
	for show := range p.Node().Child(nsP, "custShowLst").Elements() {
		c := CustomShow{Name: attr(show, "name")}
		for e := range show.Child(nsP, "sldLst").Elements() {
			part := p.byID(p.main, relID(e))
			if i := slices.IndexFunc(slides, func(s *Slide) bool { return s.part == part }); i >= 0 {
				c.Slides = append(c.Slides, slides[i])
			}
		}
		out = append(out, c)
	}
	return out
}
