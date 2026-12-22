package equation

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// prefixes are the namespace prefixes in scope at a place, with the
// declarations a new element needs for those that are not.
type prefixes struct{ m, w, decl string }

func prefixesAt(n markup.Node) prefixes {
	var p prefixes
	find := func(space, strict, def string) string {
		for _, uri := range []string{space, strict} {
			if prefix, ok := n.LookupPrefix(uri); ok && prefix != "" {
				return prefix
			}
		}
		p.decl += " xmlns:" + def + `="` + space + `"`
		return def
	}
	p.m = find(nsM, "http://purl.oclc.org/ooxml/officeDocument/math", "m")
	p.w = find(nsW, "http://purl.oclc.org/ooxml/wordprocessingml/main", "w")
	return p
}

func missing(what string) error {
	return diag.NewError(diag.ErrInvalid, "math.missing", diag.Location{}, "there is no "+what+" to edit")
}

// setChild writes, replaces or removes the math element name of a property
// container whose elements come in the given order.
func setChild(parent markup.Node, order []string, name, value string, present bool) error {
	old := child(parent, name)
	if !present {
		if old.IsZero() {
			return nil
		}
		return old.Remove()
	}
	p := prefixesAt(parent)
	fragment := "<" + p.m + ":" + name + p.decl + " " + p.m + `:val="` + markup.Escape(clean(value)) + `"/>`
	if !old.IsZero() {
		_, err := old.ReplaceXML(fragment)
		return err
	}
	return insert(parent, order, name, fragment)
}

func insert(parent markup.Node, order []string, name, fragment string) error {
	rank := slices.Index(order, name)
	for c := range parent.Elements() {
		if c.Name().Space == nsM && (c.LocalName() == "ctrlPr" || slices.Index(order, c.LocalName()) > rank) {
			_, err := c.InsertXMLBefore(fragment)
			return err
		}
	}
	_, err := parent.AppendXML(fragment)
	return err
}

// The elements of every property element, in the order of the schema.
var propertyOrder = map[Kind][]string{
	Accent:         {"chr"},
	Bar:            {"pos"},
	Box:            {"opEmu", "noBreak", "diff", "brk", "aln"},
	BorderBox:      {"hideTop", "hideBot", "hideLeft", "hideRight", "strikeH", "strikeV", "strikeBLTR", "strikeTLBR"},
	Delimiter:      {"begChr", "sepChr", "endChr", "grow", "shp"},
	EquationArray:  {"baseJc", "maxDist", "objDist", "rSpRule", "rSp"},
	Fraction:       {"type"},
	GroupChar:      {"chr", "pos", "vertJc"},
	Matrix:         {"baseJc", "plcHide", "rSpRule", "cGpRule", "rSp", "cSp", "cGp", "mcs"},
	Nary:           {"chr", "limLoc", "grow", "subHide", "supHide"},
	Phantom:        {"show", "zeroWid", "zeroAsc", "zeroDesc", "transp"},
	Radical:        {"degHide"},
	SubSuperscript: {"alnScr"},
}

type setting struct {
	value   string
	present bool
}

func (p Properties) values() map[string]setting {
	flag := func(b bool) setting {
		if b {
			return setting{"1", true}
		}
		return setting{"0", true}
	}
	choose := func(c Choice) setting { return setting{c.Value, c.Set} }
	text := func(s string) setting { return setting{s, s != ""} }
	n := func(v int) setting { return setting{strconv.Itoa(v), true} }
	return map[string]setting{
		"chr": choose(p.Char), "begChr": choose(p.BeginChar), "sepChr": choose(p.SeparatorChar), "endChr": choose(p.EndChar),
		"pos": choose(p.Position), "vertJc": choose(p.VerticalJustification), "baseJc": choose(p.BaseJustification),
		"type": text(p.FractionType), "grow": flag(p.Grow), "shp": text(p.Shape), "limLoc": text(p.LimitLocation),
		"subHide": flag(p.HideSubscript), "supHide": flag(p.HideSuperscript), "degHide": flag(p.HideDegree),
		"opEmu": flag(p.OperatorEmulator), "noBreak": flag(p.NoBreak), "diff": flag(p.Differential),
		"hideTop": flag(p.HideTop), "hideBot": flag(p.HideBottom), "hideLeft": flag(p.HideLeft),
		"hideRight": flag(p.HideRight), "strikeH": flag(p.StrikeHorizontal), "strikeV": flag(p.StrikeVertical),
		"strikeBLTR": flag(p.StrikeBottomLeftToTopRight), "strikeTLBR": flag(p.StrikeTopLeftToBottomRight),
		"rSpRule": n(p.RowSpacingRule), "rSp": n(p.RowSpacing), "cGpRule": n(p.ColumnGapRule), "cGp": n(p.ColumnGap),
		"cSp": n(p.ColumnSpacing), "plcHide": flag(p.HidePlaceholders), "maxDist": flag(p.MaxDistribution),
		"objDist": flag(p.ObjectDistribution), "show": flag(p.Show), "zeroWid": flag(p.ZeroWidth),
		"zeroAsc": flag(p.ZeroAscent), "zeroDesc": flag(p.ZeroDescent), "transp": flag(p.Transparent),
		"alnScr": flag(p.AlignScripts),
	}
}

// SetProperties changes the properties of an object to p. Only those that
// differ from what [Item.Properties] returns are written; what else the
// property element holds stays. The columns of a matrix are left as they are.
func (i Item) SetProperties(p Properties) error {
	order := propertyOrder[i.kind]
	if order == nil || i.IsZero() {
		return missing("object with properties")
	}
	now, want := i.Properties().values(), p.values()
	var changed []string
	for _, name := range order {
		if name != "mcs" && name != "brk" && name != "aln" && now[name] != want[name] {
			changed = append(changed, name)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	pr := child(i.node, i.propertyElement())
	if pr.IsZero() {
		x := prefixesAt(i.node)
		var err error
		if pr, err = i.node.PrependXML("<" + x.m + ":" + i.propertyElement() + x.decl + "/>"); err != nil {
			return err
		}
	}
	for _, name := range changed {
		if err := setChild(pr, order, name, want[name].value, want[name].present); err != nil {
			return err
		}
	}
	return nil
}

// SetText changes the characters of a run.
func (i Item) SetText(s string) error {
	if i.kind != Run {
		return missing("run")
	}
	s = clean(s)
	var texts []markup.Node
	for c := range i.node.Elements() {
		if name := c.Name(); name.Local == "t" && (name.Space == nsM || name.Space == nsW) {
			texts = append(texts, c)
		}
	}
	x := prefixesAt(i.node)
	fragment := textElement(x, x.decl, s)
	if len(texts) == 0 {
		_, err := i.node.AppendXML(fragment)
		return err
	}
	for _, t := range texts[1:] {
		if err := t.Remove(); err != nil {
			return err
		}
	}
	_, err := texts[0].ReplaceXML(fragment)
	return err
}

func textElement(p prefixes, decl, s string) string {
	space := ""
	if s != strings.TrimSpace(s) {
		space = ` xml:space="preserve"`
	}
	return "<" + p.m + ":t" + decl + space + ">" + markup.Escape(s) + "</" + p.m + ":t>"
}

// clean drops the characters XML cannot hold.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' || r == 0xFFFE || r == 0xFFFF {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "\uFFFD"))
}

// Remove takes the item out of its argument.
func (i Item) Remove() error {
	if i.IsZero() {
		return missing("item")
	}
	return i.node.Remove()
}

// ReplaceLinear puts what the linear form s describes in the place of the item.
func (i Item) ReplaceLinear(s string) error {
	if i.IsZero() {
		return missing("item")
	}
	fragments, err := build(s, prefixesAt(i.node.Parent()))
	if err != nil {
		return err
	}
	for _, f := range fragments {
		if _, err := i.node.InsertXMLBefore(f); err != nil {
			return err
		}
	}
	return i.node.Remove()
}

// AppendLinear adds what the linear form s describes to the end of the list. It
// fails with [diag.ErrLimit] for a form that is too long or nests too deep.
func (a Arg) AppendLinear(s string) error {
	if a.IsZero() {
		return missing("argument")
	}
	fragments, err := build(s, prefixesAt(a.node))
	if err != nil {
		return err
	}
	last := child(a.node, "ctrlPr")
	for _, f := range fragments {
		if last.IsZero() {
			_, err = a.node.AppendXML(f)
		} else {
			_, err = last.InsertXMLBefore(f)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// SetLinear replaces the items of the list by what the linear form s describes.
func (a Arg) SetLinear(s string) error {
	if a.IsZero() {
		return missing("argument")
	}
	if _, err := build(s, prefixesAt(a.node)); err != nil {
		return err
	}
	var old []markup.Node
	for c := range a.node.Elements() {
		if name := c.Name(); name.Space != nsM || !strings.HasSuffix(name.Local, "Pr") {
			old = append(old, c)
		}
	}
	for _, c := range old {
		if err := c.Remove(); err != nil {
			return err
		}
	}
	return a.AppendLinear(s)
}

// XML returns a new m:oMath element, with its namespace declarations, holding
// what the linear form s describes.
func XML(s string) (string, error) {
	p := prefixes{m: "m", w: "w"}
	fragments, err := build(s, p)
	if err != nil {
		return "", err
	}
	return `<m:oMath xmlns:m="` + nsM + `" xmlns:w="` + nsW + `">` + strings.Join(fragments, "") + "</m:oMath>", nil
}
