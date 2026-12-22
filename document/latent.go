package document

import "recursiveai.org/go/onedocument/markup"

// LatentStyle is what the styles part says of a built-in style the document
// may not define (ECMA-376 Part 1, 17.7.4.5): how applications list it. A
// property that is not set takes that of [LatentStyles.Defaults].
type LatentStyle struct {
	Name                                        string
	UIPriority                                  Opt[int]
	SemiHidden, UnhideWhenUsed, QFormat, Locked Opt[bool]
}

// LatentStyles is the w:latentStyles element of the styles part.
type LatentStyles struct {
	// Defaults holds what applies to built-in styles without an exception; its
	// Name is empty.
	Defaults LatentStyle
	// Count is the number of built-in styles the writer knew.
	Count int
	// Exceptions are the styles listed, as written.
	Exceptions []LatentStyle
}

func parseLatent(n markup.Node, prefix string, priority string) LatentStyle {
	flag := func(name string) Opt[bool] {
		if v, ok := attr(n, prefix+name); ok {
			return Set(onOff(v))
		}
		return Opt[bool]{}
	}
	l := LatentStyle{SemiHidden: flag("SemiHidden"), UnhideWhenUsed: flag("UnhideWhenUsed"), QFormat: flag("QFormat")}
	if v, ok := intAttr(n, priority); ok {
		l.UIPriority = Set(v)
	}
	return l
}

// Latent returns the latent styles, empty for a document without any.
func (s Styles) Latent() LatentStyles {
	n := child(s.d.sheet().root, "latentStyles")
	var out LatentStyles
	if n.IsZero() {
		return out
	}
	out.Count, _ = intAttr(n, "count")
	out.Defaults = parseLatent(n, "def", "defUIPriority")
	if v, ok := attr(n, "defLockedState"); ok {
		out.Defaults.Locked = Set(onOff(v))
	}
	for c := range kids(n) {
		if !isW(c, "lsdException") {
			continue
		}
		l := LatentStyle{Name: attrS(c, "name")}
		flag := func(name string, dst *Opt[bool]) {
			if v, ok := attr(c, name); ok {
				*dst = Set(onOff(v))
			}
		}
		flag("semiHidden", &l.SemiHidden)
		flag("unhideWhenUsed", &l.UnhideWhenUsed)
		flag("qFormat", &l.QFormat)
		flag("locked", &l.Locked)
		if v, ok := intAttr(c, "uiPriority"); ok {
			l.UIPriority = Set(v)
		}
		out.Exceptions = append(out.Exceptions, l)
	}
	return out
}

// SetLatent adds the exception for a built-in style, or replaces the one there
// is, creating the styles part if the document has none.
func (s Styles) SetLatent(l LatentStyle) error {
	if l.Name == "" {
		return invalid("docx.style", "a latent style needs a name")
	}
	root, err := s.d.ensurePart("styles", "")
	if err != nil {
		return err
	}
	latent, err := ensure(root, order("docDefaults latentStyles style"), "latentStyles")
	if err != nil {
		return err
	}
	t := writer(latent)
	a := []string{"name", l.Name}
	if v, ok := l.UIPriority.Get(); ok {
		a = append(a, "uiPriority", itoa(v))
	}
	for _, x := range []struct {
		name string
		v    Opt[bool]
	}{{"semiHidden", l.SemiHidden}, {"unhideWhenUsed", l.UnhideWhenUsed}, {"qFormat", l.QFormat}, {"locked", l.Locked}} {
		if v, ok := x.v.Get(); ok {
			bit := "0"
			if v {
				bit = "1"
			}
			a = append(a, x.name, bit)
		}
	}
	fragment := t.el("lsdException", "", a...)
	for c := range latent.Elements() {
		if isW(c, "lsdException") && attrS(c, "name") == l.Name {
			_, err = c.ReplaceXML(fragment)
			return err
		}
	}
	_, err = latent.AppendXML(fragment)
	return err
}
