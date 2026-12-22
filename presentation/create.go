package presentation

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

const colorMapXML = `<p:clrMap bg1="lt1" tx1="dk1" bg2="lt2" tx2="dk2" accent1="accent1" accent2="accent2" accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" hlink="hlink" folHlink="folHlink"/>`

// levels writes the nine paragraph levels of a list style. font is the theme
// font prefix, "+mn" or "+mj".
func levels(size int, font string) string {
	var b strings.Builder
	for i := range 9 {
		fmt.Fprintf(&b, `<a:lvl%dpPr marL="%d" algn="l" defTabSz="914400" rtl="0" eaLnBrk="1" latinLnBrk="0" hangingPunct="1">`+
			`<a:defRPr sz="%d" kern="1200"><a:solidFill><a:schemeClr val="tx1"/></a:solidFill>`+
			`<a:latin typeface="%[4]s-lt"/><a:ea typeface="%[4]s-ea"/><a:cs typeface="%[4]s-cs"/></a:defRPr></a:lvl%[1]dpPr>`,
			i+1, i*457200, size, font)
	}
	return b.String()
}

// themeXML is the theme of a new master.
func (p *Presentation) themeXML() []byte {
	if !p.pkg.Strict() {
		return drawing.DefaultTheme()
	}
	theme := bytes.ReplaceAll(drawing.DefaultTheme(), []byte(nsA), []byte(p.namespace(nsA)))
	return p.percentages(theme)
}

// percentValue finds the percentages of a theme.
var percentValue = regexp.MustCompile(`(<a:(?:tint|shade|satMod|lumMod|lumOff|alpha) val="|<a:gs pos="|<a:miter lim=")([0-9]+)"`)

// percentages rewrites the percentages of a theme in the form of the package.
func (p *Presentation) percentages(theme []byte) []byte {
	return percentValue.ReplaceAllFunc(theme, func(m []byte) []byte {
		s := percentValue.FindSubmatch(m)
		v, _ := strconv.Atoi(string(s[2]))
		return []byte(string(s[1]) + p.percent(v) + `"`)
	})
}

// percent writes a percentage given in 1,000ths of a percent. The Strict
// schemas write it with a percent sign (ECMA-376 Part 1, 22.9.2.9).
func (p *Presentation) percent(v int) string {
	if p.pkg.Strict() {
		return strconv.FormatFloat(float64(v)/1000, 'f', -1, 64) + "%"
	}
	return strconv.Itoa(v)
}

// The boxes of the built-in design, on a slide of 12192000 by 6858000.
var (
	titleBox  = [4]int64{838200, 365125, 10515600, 1325563}
	bodyBox   = [4]int64{838200, 1825625, 10515600, 4351338}
	dateBox   = [4]int64{838200, 6356350, 2743200, 365125}
	footerBox = [4]int64{4038600, 6356350, 4114800, 365125}
	numberBox = [4]int64{8610600, 6356350, 2743200, 365125}
)

type builtin struct {
	name, typ string
	shapes    []builtinShape
}

type builtinShape struct {
	name, ph string
	box      *[4]int64 // nil to take the master's
}

var builtinLayouts = []builtin{
	{"Title Slide", "title", []builtinShape{
		{"Title 1", ` type="ctrTitle"`, &[4]int64{1524000, 1122363, 9144000, 2387600}},
		{"Subtitle 2", ` type="subTitle" idx="1"`, &[4]int64{1524000, 3602038, 9144000, 1655762}},
	}},
	{"Title and Content", "obj", []builtinShape{{"Title 1", ` type="title"`, nil}, {"Content Placeholder 2", ` idx="1"`, nil}}},
	{"Section Header", "secHead", []builtinShape{
		{"Title 1", ` type="title"`, &[4]int64{831850, 1709738, 10515600, 2852737}},
		{"Text Placeholder 2", ` type="body" idx="1"`, &[4]int64{831850, 4589463, 10515600, 1500187}},
	}},
	{"Two Content", "twoObj", []builtinShape{
		{"Title 1", ` type="title"`, nil},
		{"Content Placeholder 2", ` sz="half" idx="1"`, &[4]int64{838200, 1825625, 5181600, 4351338}},
		{"Content Placeholder 3", ` sz="half" idx="2"`, &[4]int64{6172200, 1825625, 5181600, 4351338}},
	}},
	{"Title Only", "titleOnly", []builtinShape{{"Title 1", ` type="title"`, nil}}},
	{"Blank", "blank", nil},
}

var builtinFooters = []builtinShape{
	{"Date Placeholder 3", ` type="dt" sz="half" idx="10"`, &dateBox},
	{"Footer Placeholder 4", ` type="ftr" sz="quarter" idx="11"`, &footerBox},
	{"Slide Number Placeholder 5", ` type="sldNum" sz="quarter" idx="12"`, &numberBox},
}

func builtinTree(size drawing.Size, shapes []builtinShape) string {
	var b strings.Builder
	b.WriteString("<p:spTree>" + groupProperties)
	for i, s := range shapes {
		fmt.Fprintf(&b, `<p:sp><p:nvSpPr><p:cNvPr id="%d" name="%s"/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr><p:ph%s/></p:nvPr></p:nvSpPr><p:spPr>`, i+2, markup.Escape(s.name), s.ph)
		if s.box != nil {
			x := func(v int64) int64 { return v * int64(size.CX) / 12192000 }
			y := func(v int64) int64 { return v * int64(size.CY) / 6858000 }
			fmt.Fprintf(&b, `<a:xfrm><a:off x="%d" y="%d"/><a:ext cx="%d" cy="%d"/></a:xfrm>`, x(s.box[0]), y(s.box[1]), x(s.box[2]), y(s.box[3]))
		}
		b.WriteString(`</p:spPr><p:txBody><a:bodyPr/><a:lstStyle/><a:p/></p:txBody></p:sp>`)
	}
	b.WriteString("</p:spTree>")
	return b.String()
}

// New returns a presentation with no slides, one master and the layouts "Title
// Slide", "Title and Content", "Section Header", "Two Content", "Title Only"
// and "Blank".
func New(opts ...Option) (*Presentation, error) {
	c := newConfig(opts)
	p := wrap(opc.New(opc.WithLimits(c.lim)), c)
	if err := p.build(c.size); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *Presentation) build(size drawing.Size) error {
	var failed error
	add := func(name, contentType string, data []byte) *opc.Part {
		part, err := p.pkg.Add(name, contentType, data)
		if err != nil && failed == nil {
			failed = err
		}
		return part
	}
	relate := func(from *opc.Part, typ string, to *opc.Part) string {
		if failed != nil {
			return ""
		}
		rels, err := from.Relationships()
		if err != nil {
			failed = err
			return ""
		}
		return rels.Add(typ, to).ID
	}

	var layoutList strings.Builder
	master := add("/ppt/slideMasters/slideMaster1.xml", ctMaster, nil)
	if failed != nil {
		return failed
	}
	for i, l := range builtinLayouts {
		shapes := append(l.shapes[:len(l.shapes):len(l.shapes)], builtinFooters...)
		for j := len(l.shapes); j < len(shapes); j++ {
			shapes[j].box = nil
		}
		layout := add(fmt.Sprintf("/ppt/slideLayouts/slideLayout%d.xml", i+1), ctLayout,
			p.partXML("sldLayout", ` type="`+l.typ+`" preserve="1"`, `<p:cSld name="`+l.name+`">`+builtinTree(size, shapes)+
				"</p:cSld><p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr>"))
		if failed != nil {
			return failed
		}
		relate(layout, relMaster, master)
		fmt.Fprintf(&layoutList, `<p:sldLayoutId id="%d" r:id="%s"/>`, int64(1<<31)+int64(i)+1, relate(master, relLayout, layout))
	}
	theme := add("/ppt/theme/theme1.xml", drawing.ThemeContentType, p.themeXML())
	relate(master, relTheme, theme)
	if failed != nil {
		return failed
	}
	masterShapes := append([]builtinShape{{"Title Placeholder 1", ` type="title"`, &titleBox}, {"Text Placeholder 2", ` type="body" idx="1"`, &bodyBox}}, builtinFooters...)
	bodyStyle := strings.ReplaceAll(levels(2000, "+mn"), `algn="l"`, `indent="-228600" algn="l"`)
	bodyStyle = strings.ReplaceAll(bodyStyle, `<a:defRPr`, `<a:buFont typeface="Arial"/><a:buChar char="&#8226;"/><a:defRPr`)
	for i := range 9 {
		bodyStyle = strings.Replace(bodyStyle, fmt.Sprintf(`<a:lvl%dpPr marL="%d"`, i+1, i*457200), fmt.Sprintf(`<a:lvl%dpPr marL="%d"`, i+1, i*457200+228600), 1)
	}
	master.SetData(p.partXML("sldMaster", "", `<p:cSld><p:bg><p:bgRef idx="1001"><a:schemeClr val="bg1"/></p:bgRef></p:bg>`+
		builtinTree(size, masterShapes)+"</p:cSld>"+colorMapXML+"<p:sldLayoutIdLst>"+layoutList.String()+"</p:sldLayoutIdLst>"+
		"<p:txStyles><p:titleStyle>"+levels(4400, "+mj")+"</p:titleStyle><p:bodyStyle>"+bodyStyle+
		"</p:bodyStyle><p:otherStyle>"+levels(1800, "+mn")+"</p:otherStyle></p:txStyles>"))

	presProps := add("/ppt/presProps.xml", ctPresProps, p.partXML("presentationPr", "", ""))
	viewProps := add("/ppt/viewProps.xml", ctViewProps, p.partXML("viewPr", "", ""))
	tableStyles := add("/ppt/tableStyles.xml", ctTableStyles,
		[]byte(xmlDeclaration+`<a:tblStyleLst xmlns:a="`+nsA+`" def="{5C22544A-7EE6-4342-B048-85BDC9FD1C3A}"/>`))
	main := add("/ppt/presentation.xml", mainTypes[0].ct, nil)
	if failed != nil {
		return failed
	}
	p.main = main
	masterID := relate(main, relMaster, master)
	relate(main, relPresProps, presProps)
	relate(main, relViewProps, viewProps)
	relate(main, relTheme, theme)
	relate(main, relTableStyles, tableStyles)
	notes := drawing.Size{CX: 6858000, CY: 9144000}
	main.SetData(p.partXML("presentation", "", fmt.Sprintf(`<p:sldMasterIdLst><p:sldMasterId id="%d" r:id="%s"/></p:sldMasterIdLst>`+
		`<p:sldSz cx="%d" cy="%d"/><p:notesSz cx="%d" cy="%d"/><p:defaultTextStyle>%s</p:defaultTextStyle>`,
		int64(1<<31), masterID, size.CX, size.CY, notes.CX, notes.CY, levels(1800, "+mn"))))
	p.pkg.Relationships().Add(relOfficeDocument, main)
	if failed == nil && len(p.pkg.Defects()) > 0 {
		failed = diag.NewError(diag.ErrInvalid, "pptx.create", diag.Location{}, "the new package is inconsistent")
	}
	return failed
}
