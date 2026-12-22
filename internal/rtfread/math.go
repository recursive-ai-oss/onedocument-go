package rtfread

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/internal/rtftext"
	"recursiveai.org/go/onedocument/rtf"
)

// mathElements are the elements of Office Math (ECMA-376 Part 1, 22.1) by the
// RTF word that stands for each.
var mathElements = func() map[string]string {
	m := map[string]string{"moMath": "oMath", "moMathPara": "oMathPara"}
	for _, n := range strings.Fields(`acc accPr aln alnScr argPr argSz bar barPr baseJc begChr borderBox borderBoxPr box boxPr
		brk brkBin brkBinSub cGp cGpRule chr count cSp ctrlPr d deg degHide den diff dPr e endChr eqArr eqArrPr f fName fPr
		func funcPr groupChr groupChrPr grow hideBot hideLeft hideRight hideTop jc lim limLoc limLow limLowPr limUpp limUppPr
		lit m maxDist mc mcJc mcPr mcs mPr mr nary naryPr noBreak nor num objDist oMathParaPr opEmu phant phantPr plcHide pos
		r rad radPr rPr rSp rSpRule scr sepChr show shp sPre sPrePr sSub sSubPr sSubSup sSubSupPr sSup sSupPr strikeBLTR
		strikeH strikeTLBR strikeV sty sub subHide sup supHide transp type vertJc zeroAsc zeroDesc zeroWid`) {
		m["m"+n] = n
	}
	return m
}()

// MathWord returns the RTF word of an Office Math element.
func MathWord(element string) (string, bool) {
	for w, e := range mathElements {
		if e == element {
			return w, true
		}
	}
	return "", false
}

const maxMathDepth = 64

var xmlText = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")

// math reads \mmath, whose groups are those of Office Math element for element
// (RTF 1.9.1, "Mathematics").
func (r *reader) math(g *rtf.Group, st state) {
	for _, n := range g.Nodes {
		if n.Group == nil {
			continue
		}
		switch name, _ := n.Group.Destination(); name {
		case "moMath", "moMathPara":
			var xml, plain strings.Builder
			r.mathElement(&xml, &plain, n.Group, r.codePage(&st), 0)
			r.add(&st, Inline{Kind: Math, Text: xml.String(), Plain: plain.String()})
		}
	}
}

func (r *reader) mathElement(xml, plain *strings.Builder, g *rtf.Group, cp, depth int) {
	name, _ := g.Destination()
	element := mathElements[name]
	if element == "" || depth > maxMathDepth {
		return
	}
	var own []rtf.Node
	groups, param, hasParam := false, int32(0), false
	for i, n := range g.Nodes {
		if n.Group != nil {
			if sub, _ := n.Group.Destination(); mathElements[sub] != "" {
				groups = true
			} else {
				own = append(own, g.Nodes[i])
			}
			continue
		}
		if n.Token.Kind == rtf.ControlWord && n.Token.Name == name {
			param, hasParam = n.Token.Param, n.Token.HasParam
			continue
		}
		own = append(own, n)
	}
	var b rtftext.Buffer
	r.collect(&b, own, cp, 1)
	text := b.Flush()
	xml.WriteString("<m:" + element)
	switch {
	case element == "r":
		xml.WriteString(">")
		for _, n := range g.Nodes {
			if n.Group != nil {
				if sub, _ := n.Group.Destination(); sub == "mrPr" {
					r.mathElement(xml, plain, n.Group, cp, depth+1)
				}
			}
		}
		plain.WriteString(text)
		xml.WriteString(`<m:t xml:space="preserve">` + xmlText.Replace(text) + "</m:t></m:r>")
	case groups:
		xml.WriteString(">")
		for _, n := range g.Nodes {
			if n.Group != nil {
				r.mathElement(xml, plain, n.Group, cp, depth+1)
			}
		}
		xml.WriteString("</m:" + element + ">")
	case text != "":
		xml.WriteString(` m:val="` + xmlText.Replace(text) + `"/>`)
	case hasParam:
		xml.WriteString(` m:val="`)
		xml.WriteString(strconv.Itoa(int(param)))
		xml.WriteString(`"/>`)
	default:
		xml.WriteString("/>")
	}
}
