package document

import (
	"reflect"
)

// Source is the level of the style hierarchy a resolved property comes from.
type Source uint8

// The sources, lowest first. NoSource is that of a property nothing sets.
const (
	NoSource Source = iota
	FromDocDefaults
	FromTableStyle
	FromNumbering
	FromParagraphStyle
	FromCharacterStyle
	FromDirect
)

var sourceNames = [...]string{"", "docDefaults", "tableStyle", "numbering", "paragraphStyle", "characterStyle", "direct"}

// String returns "docDefaults", "tableStyle", "numbering", "paragraphStyle",
// "characterStyle", "direct", or "" for NoSource.
func (s Source) String() string {
	if int(s) < len(sourceNames) {
		return sourceNames[s]
	}
	return ""
}

// Origin says where a resolved property comes from.
type Origin struct {
	Source Source
	// StyleID is the style that states the property, when a style does.
	StyleID string
}

// states reports whether the field of a properties struct is set; ok is false
// for a name that is not an [Opt] field of it.
func states(properties any, field string) (set, ok bool) {
	v := reflect.ValueOf(properties).Elem().FieldByName(field)
	if !v.IsValid() || !v.CanInterface() {
		return false, false
	}
	opt, ok := v.Interface().(interface{ IsSet() bool })
	return ok && opt.IsSet(), ok
}

func unknownProperty(field string) error {
	return invalid("docx.property", "not a property: "+field)
}

// styleStating returns the id of the style, the given one or one it is based
// on, that states the property itself.
func (d *Document) styleStating(def *styleDef, has func(*styleDef) bool) (string, bool) {
	if def == nil {
		return "", false
	}
	for _, s := range d.lineage(def) {
		if has(s) {
			return s.id, true
		}
	}
	return "", false
}

// tableStyleStating is styleStating for the style of the table around p.
func (p Paragraph) tableStyleStating(has func(*chain) bool) (string, bool) {
	layers := p.tableLayers()
	if layers == nil || !has(layers) {
		return "", false
	}
	for n := p.node.Parent(); !n.IsZero(); n = n.Parent() {
		if isW(n, "tbl") {
			t := Table{d: p.d, part: p.part, node: n}
			if def := p.d.styleRef(t.Direct().Style.Value, TableStyle); def != nil {
				return def.id, true
			}
			break
		}
	}
	return "", true
}

// Origin says which level of the hierarchy gives the paragraph the property
// named by a field of [ParagraphProperties], such as "Alignment" or
// "SpaceAfter". It fails with [diag.ErrInvalid] for any other name.
func (p Paragraph) Origin(field string) (Origin, error) {
	if _, ok := states(&ParagraphProperties{}, field); !ok {
		return Origin{}, unknownProperty(field)
	}
	has := func(props ParagraphProperties) bool {
		set, _ := states(&props, field)
		return set
	}
	direct := p.Direct()
	if has(direct) {
		return Origin{Source: FromDirect}, nil
	}
	style, numID, level, fromStyle := p.styled(&direct)
	listed := false
	if numID != 0 {
		if lv := p.d.lists().level(numID, level); lv != nil {
			listed = has(lv.Paragraph)
		}
	}
	// A list the paragraph names itself outranks its style, and one the style
	// supplies does not.
	if listed && !fromStyle {
		return Origin{Source: FromNumbering}, nil
	}
	if id, ok := p.d.styleStating(style, func(s *styleDef) bool { return has(s.para) }); ok {
		return Origin{FromParagraphStyle, id}, nil
	}
	if listed {
		return Origin{Source: FromNumbering}, nil
	}
	if id, ok := p.tableStyleStating(func(c *chain) bool { return has(c.para) }); ok {
		return Origin{FromTableStyle, id}, nil
	}
	if has(p.d.sheet().docPara) {
		return Origin{Source: FromDocDefaults}, nil
	}
	return Origin{}, nil
}

// Origin is [Paragraph.Origin] for a property of the run, named by a field of
// [RunProperties] such as "Bold" or "Size". For a toggle property that several
// styles set, it is the highest of them.
func (r Run) Origin(field string) (Origin, error) {
	if _, ok := states(&RunProperties{}, field); !ok {
		return Origin{}, unknownProperty(field)
	}
	has := func(props RunProperties) bool {
		set, _ := states(&props, field)
		return set
	}
	direct := r.Direct()
	if has(direct) {
		return Origin{Source: FromDirect}, nil
	}
	p := r.p
	styled := func(s *styleDef) bool { return has(s.run) }
	if id, ok := p.d.styleStating(p.d.styleRef(direct.Style.Value, CharacterStyle), styled); ok {
		return Origin{FromCharacterStyle, id}, nil
	}
	if id, ok := p.d.styleStating(p.d.sheet().byID[p.format().StyleID], styled); ok {
		return Origin{FromParagraphStyle, id}, nil
	}
	if id, ok := p.tableStyleStating(func(c *chain) bool { return has(c.run) }); ok {
		return Origin{FromTableStyle, id}, nil
	}
	if has(p.d.sheet().docRun) {
		return Origin{Source: FromDocDefaults}, nil
	}
	return Origin{}, nil
}
