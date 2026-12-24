package ods

import (
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/internal/numstyle"
	"recursiveai.org/go/onedocument/spreadsheet"
)

const cellFamily = "table-cell"

// styleBook turns the cell styles of a file into those of a workbook, each
// once however many cells use it.
type styleBook struct {
	set      *odf.StyleSet
	data     numstyle.Reader
	faces    map[string]string
	into     *spreadsheet.Styles
	base     spreadsheet.Style
	ids      map[string]int
	variants map[variant]int
	named    map[string]string // style:name of a common style to its name in the workbook
	// lose records what the workbook cannot hold.
	lose func(code, message string)
}

// variant is a cell style with another number format.
type variant struct {
	style  int
	format string
}

// property returns a property along the chain of a style, leaving out the
// family's default style when own is set.
func (b *styleBook) property(chain []odf.Style, element, space, local string) (string, bool) {
	for _, c := range chain {
		if v, ok := c.Node.Child(odf.NSStyle, element).Attr(space, local); ok {
			return v, true
		}
	}
	return "", false
}

func (b *styleBook) chain(st odf.Style) []odf.Style {
	chain, _ := b.set.Chain(st)
	// Each property is looked for along the whole chain, so a style that states
	// nothing is left out: a file may hang thousands of styles under others.
	chain = slices.DeleteFunc(chain, func(c odf.Style) bool {
		_, data := c.Node.Attr(odf.NSStyle, "data-style-name")
		return !data && c.Node.FirstElement().IsZero()
	})
	if d, ok := b.set.Default(st.Family); ok {
		chain = append(chain, odf.Style{Node: d, Family: st.Family})
	}
	return chain
}

// id returns the index in the workbook of the cell style of a name.
func (b *styleBook) id(name string) (id int, found bool, err error) {
	if name == "" || name == "Default" {
		return 0, true, nil
	}
	if id, ok := b.ids[name]; ok {
		return id, true, nil
	}
	st, ok := b.set.Find(cellFamily, name)
	if !ok {
		return 0, false, nil
	}
	s := b.style(b.chain(st))
	// The named style is the nearest one that is not automatic.
	chain, _ := b.set.Chain(st)
	for _, c := range chain {
		if n, ok := b.named[c.Name]; ok && !c.Automatic {
			s.Name = n
			break
		}
	}
	if id, err = b.into.Add(s); err != nil {
		return 0, true, err
	}
	b.ids[name] = id
	return id, true, nil
}

// code is the format code of a data style, "" for one too long to be written.
func (b *styleBook) code(name string) string {
	code := b.data.Code(name)
	if !limits.FormatFits(code, limits.NumberFormatLength) {
		b.lose("number-format", "a number format of more than 254 characters is left out")
		return ""
	}
	return code
}

// formatted returns the style id with another number format.
func (b *styleBook) formatted(id int, code string) (int, error) {
	key := variant{id, code}
	if v, ok := b.variants[key]; ok {
		return v, nil
	}
	s := b.into.Style(id)
	s.NumberFormat = code
	v, err := b.into.Add(s)
	if err == nil {
		b.variants[key] = v
	}
	return v, err
}

// addNamed makes a named style of each common cell style.
func (b *styleBook) addNamed() {
	for st := range b.set.All() {
		if st.Family != cellFamily || st.Name == "Default" || len(b.named) >= 1000 {
			continue
		}
		if err := b.into.AddNamedStyle(st.DisplayName, b.style(b.chain(st))); err == nil {
			b.named[st.Name] = st.DisplayName
		}
	}
}

func parseColor(s string) (spreadsheet.Color, bool) {
	if len(s) != 7 || s[0] != '#' {
		return spreadsheet.Color{}, false
	}
	v, err := strconv.ParseUint(s[1:], 16, 32)
	if err != nil {
		return spreadsheet.Color{}, false
	}
	return spreadsheet.RGB(uint32(v)), true
}

// border reads fo:border and its kin: a width, a line style and a color.
func border(s string) spreadsheet.BorderLine {
	var width float64
	var kind string
	var color spreadsheet.Color
	for _, w := range strings.Fields(s) {
		if c, ok := parseColor(w); ok {
			color = c
		} else if v, ok := odf.ParseLength(w); ok {
			width = v
		} else {
			kind = w
		}
	}
	line := ""
	switch kind {
	case "none", "hidden", "":
		return spreadsheet.BorderLine{}
	case "double", "double-thin":
		line = "double"
	case "dotted":
		line = "dotted"
	case "fine-dashed":
		line = "hair"
	case "dashed", "dash-dot", "dash-dot-dot":
		line = map[string]string{"dashed": "dashed", "dash-dot": "dashDot", "dash-dot-dot": "dashDotDot"}[kind]
		if width >= 1.2 {
			line = "medium" + strings.ToUpper(line[:1]) + line[1:]
		}
	default:
		switch {
		case width > 0 && width < 0.5:
			line = "hair"
		case width < 1.3:
			line = "thin"
		case width < 2.2:
			line = "medium"
		default:
			line = "thick"
		}
	}
	return spreadsheet.BorderLine{Style: line, Color: color}
}

// properties are what a style states, over a style to start from.
func (b *styleBook) style(chain []odf.Style) spreadsheet.Style {
	s := b.base
	s.Name = ""
	cell := func(space, local string) string {
		v, _ := b.property(chain, "table-cell-properties", space, local)
		return v
	}
	for _, c := range chain {
		if n := attr(c.Node, odf.NSStyle, "data-style-name"); n != "" {
			if code := b.code(n); code != "" {
				s.NumberFormat = code
				if code == "General" {
					s.NumberFormat = ""
				}
			}
			break
		}
	}
	b.font(chain, &s.Font)
	if c, ok := parseColor(cell(odf.NSFO, "background-color")); ok {
		s.Fill = spreadsheet.Fill{Pattern: "solid", Foreground: c, Background: spreadsheet.Indexed(64)}
	} else if cell(odf.NSFO, "background-color") == "transparent" {
		s.Fill = spreadsheet.Fill{}
	}
	// A border of all four sides and one of a single side are two properties;
	// the nearest style that states either decides.
	for _, side := range [...]struct {
		name string
		line *spreadsheet.BorderLine
	}{{"left", &s.Border.Left}, {"right", &s.Border.Right}, {"top", &s.Border.Top}, {"bottom", &s.Border.Bottom}} {
		for _, c := range chain {
			p := c.Node.Child(odf.NSStyle, "table-cell-properties")
			v, ok := p.Attr(odf.NSFO, "border-"+side.name)
			if !ok {
				v, ok = p.Attr(odf.NSFO, "border")
			}
			if ok {
				*side.line = border(v)
				break
			}
		}
	}
	if v := cell(odf.NSStyle, "diagonal-bl-tr"); v != "" && v != "none" {
		s.Border.DiagonalUp, s.Border.Diagonal = true, border(v)
	}
	if v := cell(odf.NSStyle, "diagonal-tl-br"); v != "" && v != "none" {
		s.Border.DiagonalDown, s.Border.Diagonal = true, border(v)
	}
	switch cell(odf.NSStyle, "vertical-align") {
	case "top":
		s.Alignment.Vertical = "top"
	case "middle":
		s.Alignment.Vertical = "center"
	}
	s.Alignment.WrapText = cell(odf.NSFO, "wrap-option") == "wrap"
	s.Alignment.ShrinkToFit = cell(odf.NSStyle, "shrink-to-fit") == "true"
	if a, err := strconv.ParseFloat(strings.TrimSuffix(cell(odf.NSStyle, "rotation-angle"), "deg"), 64); err == nil {
		// Excel turns text up by 0 to 90 degrees and down by 91 to 180.
		d := int(math.Mod(math.Round(a), 360)+360) % 360
		switch {
		case d <= 90:
			s.Alignment.Rotation = d
		case d >= 270:
			s.Alignment.Rotation = 90 + 360 - d
		}
	}
	if cell(odf.NSStyle, "direction") == "ttb" {
		s.Alignment.Rotation = 255
	}
	if v := cell(odf.NSStyle, "cell-protect"); v != "" {
		s.Unlocked = v == "none" || v == "formula-hidden"
		s.FormulaHidden = strings.Contains(v, "formula-hidden") || v == "hidden-and-protected"
	}
	paragraph := func(local string) string {
		v, _ := b.property(chain, "paragraph-properties", odf.NSFO, local)
		return v
	}
	if cell(odf.NSStyle, "repeat-content") == "true" {
		s.Alignment.Horizontal = "fill"
	} else if cell(odf.NSStyle, "text-align-source") != "value-type" {
		switch paragraph("text-align") {
		case "start", "left":
			s.Alignment.Horizontal = "left"
		case "end", "right":
			s.Alignment.Horizontal = "right"
		case "center":
			s.Alignment.Horizontal = "center"
		case "justify":
			s.Alignment.Horizontal = "justify"
		}
	}
	// One step of indent is about ten points.
	if v, ok := odf.ParseLength(paragraph("margin-left")); ok && v > 0 {
		s.Alignment.Indent = max(1, min(250, int(math.Round(v/10))))
		if s.Alignment.Horizontal == "" {
			s.Alignment.Horizontal = "left"
		}
	}
	return s
}

func (b *styleBook) font(chain []odf.Style, f *spreadsheet.Font) {
	get := func(space, local string) string {
		v, _ := b.property(chain, "text-properties", space, local)
		return v
	}
	for _, c := range chain {
		p := c.Node.Child(odf.NSStyle, "text-properties")
		if v, ok := p.Attr(odf.NSStyle, "font-name"); ok {
			if face, ok := b.faces[v]; ok {
				v = face
			}
			f.Name, f.Scheme = v, ""
			break
		}
		if v, ok := p.Attr(odf.NSFO, "font-family"); ok {
			f.Name, f.Scheme = strings.Trim(v, `'"`), ""
			break
		}
	}
	if v, ok := odf.ParseLength(get(odf.NSFO, "font-size")); ok && v > 0 && v <= 409 {
		f.SizePoints = v
	}
	if v := get(odf.NSFO, "font-weight"); v != "" {
		f.Bold = v == "bold" || v >= "6" && v <= "9"
	}
	if v := get(odf.NSFO, "font-style"); v != "" {
		f.Italic = v == "italic" || v == "oblique"
	}
	if c, ok := parseColor(get(odf.NSFO, "color")); ok {
		f.Color = c
	}
	if v := get(odf.NSStyle, "text-underline-style"); v != "" {
		f.Underline = ""
		if v != "none" {
			f.Underline = "single"
			if get(odf.NSStyle, "text-underline-type") == "double" {
				f.Underline = "double"
			}
		}
	}
	if v := get(odf.NSStyle, "text-line-through-style"); v != "" {
		f.Strike = v != "none"
	}
	if v := get(odf.NSStyle, "text-position"); v != "" {
		position := strings.Fields(v)[0]
		switch {
		case position == "super" || position != "sub" && position != "0%" && !strings.HasPrefix(position, "-"):
			f.VertAlign = "superscript"
		case position == "sub" || strings.HasPrefix(position, "-"):
			f.VertAlign = "subscript"
		default:
			f.VertAlign = ""
		}
	}
	if v := get(odf.NSStyle, "text-outline"); v != "" {
		f.Outline = v == "true"
	}
	if v := get(odf.NSFO, "text-shadow"); v != "" {
		f.Shadow = v != "none"
	}
}

// differential is what a common style states, for a conditional format.
func (b *styleBook) differential(name string) (spreadsheet.DifferentialStyle, bool) {
	var d spreadsheet.DifferentialStyle
	st, ok := b.set.Find(cellFamily, name)
	if !ok {
		return d, false
	}
	chain, _ := b.set.Chain(st)
	for len(chain) > 0 && chain[len(chain)-1].Name == "Default" {
		chain = chain[:len(chain)-1]
	}
	states := func(element string, locals ...string) bool {
		for _, c := range chain {
			for a := range c.Node.Child(odf.NSStyle, element).Attrs() {
				if slices.Contains(locals, a.Name.Local) {
					return true
				}
			}
		}
		return false
	}
	s := b.style(chain)
	if states("text-properties", "font-weight", "font-style", "color", "font-size", "font-name", "font-family",
		"text-underline-style", "text-line-through-style") {
		f := spreadsheet.Font{}
		b.font(chain, &f)
		d.Font = &f
	}
	if states("table-cell-properties", "background-color") && s.Fill.Pattern == "solid" {
		// A differential fill takes its color from the background.
		d.Fill = &spreadsheet.Fill{Pattern: "solid", Foreground: s.Fill.Foreground, Background: s.Fill.Foreground}
	}
	if states("table-cell-properties", "border", "border-left", "border-right", "border-top", "border-bottom") {
		d.Border = &s.Border
	}
	for _, c := range chain {
		if n := attr(c.Node, odf.NSStyle, "data-style-name"); n != "" {
			d.NumberFormat = b.code(n)
			break
		}
	}
	return d, true
}

// readDataStyles collects the number styles and the font faces of a file.
func readDataStyles(p *odf.Package) (numstyle.Reader, map[string]string, error) {
	d := numstyle.NewReader()
	faces := map[string]string{}
	for _, section := range [...]string{"font-face-decls", "styles", "automatic-styles"} {
		holders, err := p.Elements(section)
		if err != nil {
			return d, nil, err
		}
		for _, h := range holders {
			for n := range h.Elements() {
				name := attr(n, odf.NSStyle, "name")
				switch {
				case n.NamespaceURI() == odf.NSNumber:
					if _, ok := d.Nodes[name]; !ok {
						d.Nodes[name] = n
					}
				case n.Is(odf.NSStyle, "font-face"):
					if family := strings.Trim(attr(n, odf.NSSVG, "font-family"), `'"`); family != "" {
						faces[name] = family
					}
				}
			}
		}
	}
	return d, maps.Clone(faces), nil
}
