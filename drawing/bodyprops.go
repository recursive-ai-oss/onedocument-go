package drawing

import "recursiveai.org/go/onedocument/markup"

// Autofit says how text and its box adjust to each other.
type Autofit struct {
	Kind AutofitKind
	// FontScale and LineSpacingReduction are what a:normAutofit records the
	// last application to have used.
	FontScale            Percentage
	LineSpacingReduction Percentage
}

// AutofitKind is the kind of an [Autofit].
type AutofitKind uint8

// The kinds: a:noAutofit, a:normAutofit (shrink the text) and a:spAutoFit
// (resize the shape).
const (
	AutofitNone AutofitKind = iota
	AutofitShrink
	AutofitShape
)

// BodyProperties is how text sits in its box: a:bodyPr or wps:bodyPr.
type BodyProperties struct {
	Rotation                    Opt[Angle]
	SpaceFirstLast              Opt[bool] // apply spacing before the first and after the last paragraph
	VerticalOverflow            Opt[string]
	HorizontalOverflow          Opt[string]
	Vertical                    Opt[string] // "horz", "vert", "vert270", "eaVert", …
	Wrap                        Opt[string] // "square" or "none"
	InsetLeft, InsetTop         Opt[EMU]
	InsetRight, InsetBottom     Opt[EMU]
	Columns                     Opt[int]
	ColumnSpacing               Opt[EMU]
	RightToLeftColumns          Opt[bool]
	Anchor                      Opt[string] // "t", "ctr", "b", "just", "dist"
	AnchorCenter                Opt[bool]
	Upright                     Opt[bool]
	FromWordArt, ForceAntialias Opt[bool]
	CompatibleLineSpacing       Opt[bool]
	Autofit                     Opt[Autofit]
	// Warp is the preset of a:prstTxWarp, such as "textArchUp".
	Warp Opt[string]
}

// ParseBodyProperties reads a body properties element.
func ParseBodyProperties(n markup.Node) BodyProperties {
	p := BodyProperties{
		Rotation: angleAttr(n, "rot"), SpaceFirstLast: boolAttr(n, "spcFirstLastPara"),
		VerticalOverflow: str(n, "vertOverflow"), HorizontalOverflow: str(n, "horzOverflow"),
		Vertical: str(n, "vert"), Wrap: str(n, "wrap"),
		InsetLeft: emuAttr(n, "lIns"), InsetTop: emuAttr(n, "tIns"), InsetRight: emuAttr(n, "rIns"), InsetBottom: emuAttr(n, "bIns"),
		Columns: intAttr(n, "numCol"), ColumnSpacing: emuAttr(n, "spcCol"), RightToLeftColumns: boolAttr(n, "rtlCol"),
		Anchor: str(n, "anchor"), AnchorCenter: boolAttr(n, "anchorCtr"), Upright: boolAttr(n, "upright"),
		FromWordArt: boolAttr(n, "fromWordArt"), ForceAntialias: boolAttr(n, "forceAA"),
		CompatibleLineSpacing: boolAttr(n, "compatLnSpc"),
	}
	for c := range consumer.Children(n) {
		switch dmlName(c) {
		case "noAutofit":
			p.Autofit = Some(Autofit{Kind: AutofitNone})
		case "normAutofit":
			p.Autofit = Some(Autofit{AutofitShrink, pctAttr(c, "fontScale").Or(Percent100), pctAttr(c, "lnSpcReduction").Value})
		case "spAutoFit":
			p.Autofit = Some(Autofit{Kind: AutofitShape})
		case "prstTxWarp":
			p.Warp = str(c, "prst")
		}
	}
	return p
}

// Inherit returns p with its unset properties taken from base.
func (p BodyProperties) Inherit(base BodyProperties) BodyProperties {
	inherit(&p.Rotation, base.Rotation)
	inherit(&p.SpaceFirstLast, base.SpaceFirstLast)
	inherit(&p.VerticalOverflow, base.VerticalOverflow)
	inherit(&p.HorizontalOverflow, base.HorizontalOverflow)
	inherit(&p.Vertical, base.Vertical)
	inherit(&p.Wrap, base.Wrap)
	inherit(&p.InsetLeft, base.InsetLeft)
	inherit(&p.InsetTop, base.InsetTop)
	inherit(&p.InsetRight, base.InsetRight)
	inherit(&p.InsetBottom, base.InsetBottom)
	inherit(&p.Columns, base.Columns)
	inherit(&p.ColumnSpacing, base.ColumnSpacing)
	inherit(&p.RightToLeftColumns, base.RightToLeftColumns)
	inherit(&p.Anchor, base.Anchor)
	inherit(&p.AnchorCenter, base.AnchorCenter)
	inherit(&p.Upright, base.Upright)
	inherit(&p.FromWordArt, base.FromWordArt)
	inherit(&p.ForceAntialias, base.ForceAntialias)
	inherit(&p.CompatibleLineSpacing, base.CompatibleLineSpacing)
	inherit(&p.Autofit, base.Autofit)
	inherit(&p.Warp, base.Warp)
	return p
}

// DefaultBodyProperties is what ECMA-376 Part 1, 21.1.2.1.1 gives the
// properties that nothing sets: insets of a tenth of an inch at the sides and
// half that above and below, wrapped horizontal text anchored at the top.
var DefaultBodyProperties = BodyProperties{
	Rotation: Some(Angle(0)), SpaceFirstLast: Some(false), VerticalOverflow: Some("overflow"),
	HorizontalOverflow: Some("overflow"), Vertical: Some("horz"), Wrap: Some("square"),
	InsetLeft: Some(EMU(91440)), InsetTop: Some(EMU(45720)), InsetRight: Some(EMU(91440)),
	InsetBottom: Some(EMU(45720)), Columns: Some(1), ColumnSpacing: Some(EMU(0)),
	RightToLeftColumns: Some(false), Anchor: Some("t"), AnchorCenter: Some(false), Upright: Some(false),
}

func (p BodyProperties) attrs() []string {
	return []string{"rot", optItoa(p.Rotation), "spcFirstLastPara", optBool(p.SpaceFirstLast),
		"vertOverflow", p.VerticalOverflow.Value, "horzOverflow", p.HorizontalOverflow.Value, "vert", p.Vertical.Value,
		"wrap", p.Wrap.Value, "lIns", optItoa(p.InsetLeft), "tIns", optItoa(p.InsetTop), "rIns", optItoa(p.InsetRight),
		"bIns", optItoa(p.InsetBottom), "numCol", optItoa(p.Columns), "spcCol", optItoa(p.ColumnSpacing),
		"rtlCol", optBool(p.RightToLeftColumns), "fromWordArt", optBool(p.FromWordArt), "anchor", p.Anchor.Value,
		"anchorCtr", optBool(p.AnchorCenter), "forceAA", optBool(p.ForceAntialias), "upright", optBool(p.Upright),
		"compatLnSpc", optBool(p.CompatibleLineSpacing)}
}

var bodySlots = slots{"prstTxWarp", "noAutofit normAutofit spAutoFit", "scene3d", "sp3d flatTx"}

// SetBodyProperties writes p to a body properties element, keeping what the
// value does not model. An unset Warp leaves a:prstTxWarp as it is.
func SetBodyProperties(n markup.Node, p BodyProperties) error {
	if n.IsZero() {
		return errNoNode
	}
	was := ParseBodyProperties(n)
	if err := setChanged(n, was.attrs(), p.attrs()); err != nil {
		return err
	}
	if p.Warp.Set && was.Warp != p.Warp {
		var w xw
		w.start("prstTxWarp", "prst", p.Warp.Value)
		w.leaf("avLst")
		w.end()
		if err := bodySlots.replace(n, 0, w.String()); err != nil {
			return err
		}
	}
	if was.Autofit == p.Autofit {
		return nil
	}
	var w xw
	if a := p.Autofit; a.Set {
		switch a.Value.Kind {
		case AutofitNone:
			w.leaf("noAutofit")
		case AutofitShrink:
			w.leaf("normAutofit", "fontScale", unless(a.Value.FontScale, Percent100),
				"lnSpcReduction", unless(a.Value.LineSpacingReduction, 0))
		case AutofitShape:
			w.leaf("spAutoFit")
		}
	}
	return bodySlots.replace(n, 1, w.String())
}
