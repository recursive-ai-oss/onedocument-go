package odp

import (
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
)

const emuPerPoint = 12700

// cascade is the styles that apply to something, the nearest first. A property
// is the value of the first that states it (Part 3, 16.2).
type cascade []markup.Node

func (c cascade) get(element, space, local string) (string, bool) {
	for _, n := range c {
		for e := range n.Elements() {
			if e.LocalName() != element {
				continue
			}
			if v, ok := e.Attr(space, local); ok {
				return v, true
			}
		}
	}
	return "", false
}

func (c cascade) graphic(space, local string) string {
	v, _ := c.get("graphic-properties", space, local)
	return v
}

func (c cascade) draw(local string) string { return c.graphic(odf.NSDraw, local) }

func (c cascade) page(space, local string) string {
	v, _ := c.get("drawing-page-properties", space, local)
	return v
}

func (c cascade) para(space, local string) string {
	v, _ := c.get("paragraph-properties", space, local)
	return v
}

func (c cascade) text(space, local string) string {
	v, _ := c.get("text-properties", space, local)
	return v
}

// styles finds the styles of a file and the named things they refer to.
type styles struct {
	set *odf.StyleSet
	// named holds draw:gradient, draw:marker and their kin of office:styles by
	// element and draw:name.
	named map[[2]string]markup.Node
	faces map[string]string
}

func readStyles(p *odf.Package) (*styles, error) {
	set, err := p.Styles()
	if err != nil {
		return nil, err
	}
	s := &styles{set: set, named: map[[2]string]markup.Node{}, faces: map[string]string{}}
	common, err := p.Elements("styles")
	if err != nil {
		return nil, err
	}
	for _, section := range common {
		for n := range section.Elements() {
			if name, ok := n.Attr(odf.NSDraw, "name"); ok && n.NamespaceURI() == odf.NSDraw {
				s.named[[2]string{n.LocalName(), name}] = n
			}
		}
	}
	decls, err := p.Elements("font-face-decls")
	if err != nil {
		return nil, err
	}
	for _, section := range decls {
		for n := range section.Elements() {
			name, _ := n.Attr(odf.NSStyle, "name")
			family, _ := n.Attr(odf.NSSVG, "font-family")
			if name != "" && family != "" {
				s.faces[name] = unquote(family)
			}
		}
	}
	return s, nil
}

func unquote(family string) string {
	family, _, _ = strings.Cut(family, ",")
	return strings.Trim(strings.TrimSpace(family), `'"`)
}

// chain is a style and its parents. master says whether the style is named by
// styles.xml, whose automatic styles are its own.
func (s *styles) chain(family, name string, master bool) cascade {
	if name == "" {
		return nil
	}
	var st odf.Style
	var ok bool
	if master {
		st, ok = s.set.FindMaster(family, name)
	} else {
		st, ok = s.set.Find(family, name)
	}
	if !ok {
		return nil
	}
	list, _ := s.set.Chain(st)
	out := make(cascade, len(list))
	for i, c := range list {
		out[i] = c.Node
	}
	return out
}

func (s *styles) defaults(family string) cascade {
	if n, ok := s.set.Default(family); ok {
		return cascade{n}
	}
	return nil
}

func join(parts ...cascade) cascade {
	var out cascade
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// lengthEMU reads a length; it is bounded so that sums of lengths stay sound.
func lengthEMU(s string) (int64, bool) {
	pt, ok := odf.ParseLength(s)
	if !ok || math.IsNaN(pt) {
		return 0, false
	}
	const most = 1 << 40
	return int64(math.Round(max(-most, min(float64(pt*emuPerPoint), most)))), true
}

func emu(s string) int64 {
	v, _ := lengthEMU(s)
	return v
}

// percent reads "40%" as 40000, in thousandths of a percent.
func percent(s string) (int64, bool) {
	t, ok := strings.CutSuffix(strings.TrimSpace(s), "%")
	if !ok {
		return 0, false
	}
	v, err := strconv.ParseFloat(t, 64)
	if err != nil || math.IsNaN(v) {
		return 0, false
	}
	return int64(math.Round(max(-1e6, min(v, 1e6)) * 1000)), true
}

// rgb reads "#rrggbb" as RRGGBB.
func rgb(s string) (string, bool) {
	if len(s) != 7 || s[0] != '#' {
		return "", false
	}
	if _, err := strconv.ParseUint(s[1:], 16, 32); err != nil {
		return "", false
	}
	return strings.ToUpper(s[1:]), true
}

func colorXML(hex string, alpha int64) string {
	if alpha >= 0 && alpha < 100000 {
		return `<a:srgbClr val="` + hex + `"><a:alpha val="` + itoa(alpha) + `"/></a:srgbClr>`
	}
	return `<a:srgbClr val="` + hex + `"/>`
}

func solidXML(hex string, alpha int64) string {
	return "<a:solidFill>" + colorXML(hex, alpha) + "</a:solidFill>"
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }
