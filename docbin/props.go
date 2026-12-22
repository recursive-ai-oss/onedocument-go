package docbin

import (
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/internal/lcid"
)

// charProps is the direct character formatting of a run.
type charProps struct {
	set     xset
	style   int // the character style, or -1
	toggles [toggleCount]uint8

	special, data, ole2, object bool
	picture                     int
	hasPicture                  bool
	symbolFont, symbol          int

	inserted, deleted    bool
	insAuthor, delAuthor int
	insDate, delDate     uint32

	// Where the change of properties is tracked, before holds the list as it
	// was.
	changed      bool
	changeAuthor int
	changeDate   uint32
	wall         bool
	before       *charProps
}

// The toggle properties (ToggleOperand, 2.9.327).
const (
	togBold = iota
	togBoldCS
	togItalic
	togItalicCS
	togCaps
	togSmallCaps
	togStrike
	togDStrike
	togOutline
	togShadow
	togEmboss
	togImprint
	togVanish
	togRTL
	toggleCount
)

var toggleNames = [toggleCount]string{"b", "bCs", "i", "iCs", "caps", "smallCaps", "strike", "dstrike", "outline",
	"shadow", "emboss", "imprint", "vanish", "rtl"}

var toggleCodes = map[uint16]int{0x0835: togBold, 0x085C: togBoldCS, 0x0836: togItalic, 0x085D: togItalicCS,
	0x083B: togCaps, 0x083A: togSmallCaps, 0x0837: togStrike, 0x2A53: togDStrike, 0x0838: togOutline,
	0x0839: togShadow, 0x0858: togEmboss, 0x0854: togImprint, 0x083C: togVanish, 0x085A: togRTL}

// A toggle that is not set, and the two operands that refer to the style.
const (
	tUnset    = 0xFF
	tStyle    = 0x80
	tNotStyle = 0x81
)

func newCharProps() *charProps {
	p := &charProps{style: -1}
	for i := range p.toggles {
		p.toggles[i] = tUnset
	}
	return p
}

var underlines = map[int]string{0: "none", 1: "single", 2: "words", 3: "double", 4: "dotted", 6: "thick", 7: "dash",
	9: "dotDash", 10: "dotDotDash", 11: "wave", 20: "dottedHeavy", 23: "dashedHeavy", 25: "dashDotHeavy",
	26: "dashDotDotHeavy", 27: "wavyHeavy", 39: "dashLong", 43: "wavyDouble", 55: "dashLongHeavy"}

var effects = []string{"none", "lights", "blinkBackground", "sparkle", "antsBlack", "antsRed", "shimmer"}

var emphasis = []string{"none", "dot", "comma", "circle", "underDot"}

// ignored are modifiers that change nothing a reader of the document sees:
// revision save identifiers, caches and hints.
var ignored = map[uint16]bool{
	0x6815: true, 0x6816: true, 0x6817: true, // sprmCRsidProp, sprmCRsidText, sprmCRsidRMDel
	0x6467: true, 0x6645: true, 0x646A: true, // sprmPRsid, sprmPTableProps companions
	0x7479: true, 0x703A: true, // sprmTRsid, sprmSRsid
	0x286F: true, 0x484E: true, // sprmCIdctHint, sprmCHresi
	0x4807: true, 0x4867: true, // sprmCIdslRMark and its deletion
	0xCA85: true, 0xC666: true, // cached conditional formatting
	0x0802: true, // sprmCFFldVanish
	0x2A33: true, // sprmCPlain
}

// character applies a modifier to the properties of a run. names tells the
// font of an index. It reports false for a modifier it has no counterpart for.
func (p *charProps) apply(s Sprm, fonts []Font) bool {
	if t, ok := toggleCodes[s.Code]; ok {
		p.toggles[t] = uint8(s.u8())
		return true
	}
	set := &p.set
	font := func(attr string) {
		if i := s.i16(); i >= 0 && i < len(fonts) && fonts[i].Name != "" {
			set.el("rFonts").attr(attr, fonts[i].Name)
		}
	}
	lang := func(attr string) {
		switch tag := lcid.Tag(s.u16()); {
		case s.u16() == 0x0400:
			set.reset("noProof")
		case tag != "":
			set.el("lang").attr(attr, tag)
		}
	}
	switch s.Code {
	case 0x4A30: // sprmCIstd
		p.style = s.u16()
	case 0x0855: // sprmCFSpec
		p.special = s.u8() != 0
	case 0x6A03: // sprmCPicLocation
		p.picture, p.hasPicture = int(int32(s.u32())), true
	case 0x0806:
		p.data = s.u8() != 0
	case 0x080A:
		p.ole2 = s.u8() != 0
	case 0x0856:
		p.object = s.u8() != 0
	case 0x6A09: // sprmCSymbol
		if len(s.Operand) >= 4 {
			p.symbolFont, p.symbol = int(int16(le.Uint16(s.Operand))), int(le.Uint16(s.Operand[2:]))
		}
	case 0x0801:
		p.inserted = s.u8() != 0
	case 0x0800:
		p.deleted = s.u8() != 0
	case 0x4804:
		p.insAuthor = s.i16()
	case 0x4863:
		p.delAuthor = s.i16()
	case 0x6805:
		p.insDate = s.u32()
	case 0x6864:
		p.delDate = s.u32()
	case 0x2A83: // sprmCWall
		if s.u8() != 0 && !p.wall {
			old := *p
			old.set, old.before = p.set.clone(), nil
			p.before, p.wall = &old, true
		}
	case 0xCA89, 0xCA57: // sprmCPropRMark
		if len(s.Operand) >= 8 && s.Operand[1] != 0 {
			p.changed, p.changeAuthor, p.changeDate = true, int(int16(le.Uint16(s.Operand[2:]))), le.Uint32(s.Operand[4:])
		}
	case 0x2A3E: // sprmCKul
		u, ok := underlines[s.u8()]
		if !ok {
			return false
		}
		set.el("u").attr("val", u)
	case 0x6877: // sprmCCvUl
		set.el("u").attr("color", colorRef(s.u32()))
	case 0x2A42: // sprmCIco
		set.val("color", icoColor(s.u8()))
	case 0x6870: // sprmCCv
		set.val("color", colorRef(s.u32()))
	case 0x4A43: // sprmCHps
		set.num("sz", s.u16())
	case 0x4A61:
		set.num("szCs", s.u16())
	case 0x484B:
		set.num("kern", s.u16())
	case 0x4845:
		set.num("position", s.i16())
	case 0x8840:
		set.num("spacing", s.i16())
	case 0x4852:
		if v := s.u16(); v >= 1 && v <= 600 {
			set.num("w", v)
		}
	case 0x2A48: // sprmCIss
		set.val("vertAlign", []string{"baseline", "superscript", "subscript"}[min(s.u8(), 2)])
	case 0x2A0C:
		if i := s.u8(); i < len(highlights) {
			set.val("highlight", highlights[i])
		}
	case 0x2859:
		set.val("effect", effects[min(s.u8(), len(effects)-1)])
	case 0x2A34: // sprmCKcd
		set.val("em", emphasis[min(s.u8(), len(emphasis)-1)])
	case 0x6865: // sprmCBrc80
		if b, ok := brc80(s.Operand); ok {
			set.border("bdr", b)
		}
	case 0xCA72:
		if b, ok := brc(s.body()); ok {
			set.border("bdr", b)
		}
	case 0x4866:
		set.shade(shd80(s.u16()))
	case 0xCA71:
		set.shade(shd(s.body()))
	case 0x4A4F:
		font("ascii")
	case 0x4A50:
		font("eastAsia")
	case 0x4A51:
		font("hAnsi")
	case 0x4A5E:
		font("cs")
	case 0x486D, 0x4873:
		lang("val")
	case 0x486E, 0x4874:
		lang("eastAsia")
	case 0x485F:
		lang("bidi")
	case 0x0875:
		set.onOff("noProof", s.u8() != 0)
	case 0x0811:
		set.onOff("webHidden", s.u8() != 0)
	case 0x0818:
		set.onOff("specVanish", s.u8() != 0)
	case 0x0882:
		set.onOff("cs", s.u8() != 0)
	case 0xCA76: // sprmCFitText
		if b := s.body(); len(b) >= 8 {
			set.reset("fitText").attr("val", itoa(max(int(int32(le.Uint32(b))), 0))).attr("id", itoa(int(int32(le.Uint32(b[4:])))))
		}
	case 0xCA78: // sprmCFELayout
		if b := s.body(); len(b) >= 6 {
			flags := le.Uint16(b)
			e := set.reset("eastAsianLayout").attr("id", itoa(int(int32(le.Uint32(b[2:])))))
			if flags&1 != 0 {
				e.attr("vert", "1")
			}
			if flags&2 != 0 {
				e.attr("combine", "1")
			}
			if flags&0x1000 != 0 {
				e.attr("vertCompress", "1")
			}
		}
	case 0x4A60: // sprmCIcoBi: the schema has no color of its own for complex scripts
	case 0x2879: // sprmCLbcCRJ: the clearing of line breaks
	case 0xC81A: // sprmCFMathPr
	default:
		return ignored[s.Code]
	}
	return true
}

// paraProps is the direct formatting of a paragraph.
type paraProps struct {
	set     xset
	borders xset
	frame   xset // the single element framePr

	jc, jc80                                     int // -1 unset
	left, right, first, left80, right80, first80 *int
	ilfo, ilvl                                   int // -1 unset
	bidi                                         bool
	tabs                                         []tabStop
	clearedTabs                                  []int

	changed      bool
	changeAuthor int
	changeDate   uint32
	wall         bool
	before       *paraProps
}

type tabStop struct{ pos, jc, leader int }

// maxTabs bounds the tab stops of a paragraph; Word allows 64.
const maxTabs = 64

func newParaProps() *paraProps { return &paraProps{jc: -1, jc80: -1, ilfo: -1, ilvl: -1} }

var alignments = []string{"left", "center", "right", "both", "distribute", "mediumKashida", "", "highKashida",
	"lowKashida", "thaiDistribute"}

var paraBorders = map[uint16]string{0x6424: "top", 0x6425: "left", 0x6426: "bottom", 0x6427: "right",
	0x6428: "between", 0x6629: "bar", 0xC64E: "top", 0xC64F: "left", 0xC650: "bottom", 0xC651: "right",
	0xC652: "between", 0xC653: "bar"}

var paraOnOff = map[uint16]string{0x2405: "keepLines", 0x2406: "keepNext", 0x2407: "pageBreakBefore",
	0x2431: "widowControl", 0x240C: "suppressLineNumbers", 0x242A: "suppressAutoHyphens", 0x2433: "kinsoku",
	0x2434: "wordWrap", 0x2435: "overflowPunct", 0x2436: "topLinePunct", 0x2437: "autoSpaceDE",
	0x2438: "autoSpaceDN", 0x2448: "adjustRightInd", 0x2447: "snapToGrid", 0x246D: "contextualSpacing",
	0x2470: "mirrorIndents", 0x2462: "suppressOverlap"}

// spacing attributes by modifier: the attribute and whether it is a flag.
var spacingCodes = map[uint16]struct {
	attr string
	flag bool
}{0xA413: {"before", false}, 0xA414: {"after", false}, 0x4458: {"beforeLines", false}, 0x4459: {"afterLines", false},
	0x245B: {"beforeAutospacing", true}, 0x245C: {"afterAutospacing", true}}

func (p *paraProps) frameElement() *xel { return p.frame.el("framePr") }

// apply applies a modifier to the properties of a paragraph. It reports false
// for a modifier it has no counterpart for.
func (p *paraProps) apply(s Sprm) bool {
	if name, ok := paraOnOff[s.Code]; ok {
		p.set.onOff(name, s.u8() != 0)
		return true
	}
	if name, ok := paraBorders[s.Code]; ok {
		var b border
		var set bool
		if s.Code>>13 == 3 {
			b, set = brc80(s.Operand)
		} else {
			b, set = brc(s.body())
		}
		if set {
			p.borders.border(name, b)
		} else {
			p.borders.del(name)
		}
		return true
	}
	if c, ok := spacingCodes[s.Code]; ok {
		v := s.i16()
		switch {
		case c.flag && s.u8() == 0:
			v = 0
		case c.flag:
			v = 1
		}
		if c.attr == "before" || c.attr == "after" {
			v = max(v, 0)
		}
		p.set.el("spacing").attr(c.attr, itoa(v))
		return true
	}
	ptr := func() *int { v := s.i16(); return &v }
	switch s.Code {
	case 0x4600, 0x6649, 0x664A, 0x2416, 0x2417, 0x244B, 0x244C, 0x6646, 0x646B:
		// The style and the place in tables are read elsewhere.
	case 0x2403:
		p.jc80 = s.u8()
	case 0x2461:
		p.jc = s.u8()
	case 0x2441:
		p.bidi = s.u8() != 0
		p.set.onOff("bidi", p.bidi)
	case 0x840F:
		p.left80 = ptr()
	case 0x840E:
		p.right80 = ptr()
	case 0x8411:
		p.first80 = ptr()
	case 0x845E:
		p.left = ptr()
	case 0x845D:
		p.right = ptr()
	case 0x8460:
		p.first = ptr()
	case 0x4610, 0x465F: // sprmPNest80, sprmPNest
		v := s.i16()
		if p.left != nil {
			v += *p.left
		}
		v = max(v, 0)
		p.left = &v
	case 0x4456, 0x4455, 0x4457: // the indents in characters
		attr := map[uint16]string{0x4456: "leftChars", 0x4455: "rightChars", 0x4457: "firstLineChars"}[s.Code]
		v := s.i16()
		if attr == "firstLineChars" && v < 0 {
			attr, v = "hangingChars", -v
		}
		p.set.el("ind").attr(attr, itoa(v))
	case 0x6412: // sprmPDyaLine, an LSPD (2.9.146)
		if len(s.Operand) >= 4 {
			line, multiple := int(int16(le.Uint16(s.Operand))), le.Uint16(s.Operand[2:]) != 0
			rule := "auto"
			switch {
			case multiple:
			case line < 0:
				rule, line = "exact", -line
			default:
				rule = "atLeast"
			}
			p.set.el("spacing").attr("line", itoa(line)).attr("lineRule", rule)
		}
	case 0xC60D, 0xC615:
		p.applyTabs(s)
	case 0x2640:
		if v := s.u8(); v <= 9 {
			p.set.num("outlineLvl", v)
		}
	case 0x260A:
		p.ilvl = s.u8()
	case 0x460B:
		p.ilfo = s.u16()
	case 0x442D:
		p.set.shade(shd80(s.u16()))
	case 0xC64D:
		p.set.shade(shd(s.body()))
	case 0x4439:
		p.set.val("textAlignment", []string{"top", "center", "baseline", "bottom", "auto"}[min(s.u16(), 4)])
	case 0x2471:
		p.set.val("textboxTightWrap", []string{"none", "allLines", "firstAndLastLine", "firstLineOnly", "lastLineOnly"}[min(s.u8(), 4)])
	case 0x443A: // sprmPFrameTextFlow
		if v := s.u16(); v&1 != 0 {
			p.set.val("textDirection", map[bool]string{false: "tbRl", true: "btLr"}[v&2 != 0])
		}
	case 0x8418, 0x8419: // sprmPDxaAbs, sprmPDyaAbs
		attr, align := "x", "xAlign"
		named := map[int]string{-4: "center", -8: "right", -12: "inside", -16: "outside"}
		if s.Code == 0x8419 {
			attr, align = "y", "yAlign"
			named = map[int]string{-4: "top", -8: "center", -12: "bottom", -16: "inside", -20: "outside"}
		}
		if n, ok := named[s.i16()]; ok {
			p.frameElement().attr(align, n)
		} else {
			p.frameElement().attr(attr, itoa(s.i16()))
		}
	case 0x841A:
		if v := s.u16(); v != 0 {
			p.frameElement().attr("w", itoa(v))
		}
	case 0x442B: // sprmPWHeightAbs
		if v := s.u16(); v&0x7FFF != 0 {
			p.frameElement().attr("h", itoa(v&0x7FFF)).attr("hRule", map[bool]string{false: "exact", true: "atLeast"}[v&0x8000 != 0])
		}
	case 0x261B: // sprmPPc
		v := s.u8()
		p.frameElement().attr("vAnchor", []string{"margin", "page", "text", "text"}[v>>4&3]).
			attr("hAnchor", []string{"text", "margin", "page", "text"}[v>>6&3])
	case 0x2423:
		p.frameElement().attr("wrap", []string{"auto", "notBeside", "around", "none", "tight", "through"}[min(s.u8(), 5)])
	case 0x842F:
		p.frameElement().attr("hSpace", itoa(max(s.i16(), 0)))
	case 0x842E:
		p.frameElement().attr("vSpace", itoa(max(s.i16(), 0)))
	case 0x2430:
		if s.u8() != 0 {
			p.frameElement().attr("anchorLock", "1")
		}
	case 0x442C: // sprmPDcs
		if v := s.u16(); v&7 == 1 || v&7 == 2 {
			p.frameElement().attr("dropCap", map[int]string{1: "drop", 2: "margin"}[v&7]).attr("lines", itoa(v>>3&0x1F))
		}
	case 0x2664: // sprmPWall
		if s.u8() != 0 && !p.wall {
			old := *p
			old.set, old.borders, old.frame, old.before = p.set.clone(), p.borders.clone(), p.frame.clone(), nil
			p.before, p.wall = &old, true
		}
	case 0xC66F: // sprmPPropRMark
		if len(s.Operand) >= 8 && s.Operand[1] != 0 {
			p.changed, p.changeAuthor, p.changeDate = true, int(int16(le.Uint16(s.Operand[2:]))), le.Uint32(s.Operand[4:])
		}
	case 0x6654, 0xC645, 0xC63E: // numbering as it was, and autonumbers of older versions
	default:
		return ignored[s.Code]
	}
	return true
}

// applyTabs reads PChgTabsPapxOperand and PChgTabsOperand (2.9.182, 2.9.183).
func (p *paraProps) applyTabs(s Sprm) {
	b := s.body()
	if len(b) < 1 {
		return
	}
	n := int(b[0])
	each := 2
	if s.Code == 0xC615 {
		each = 4
	}
	b = b[1:]
	if each*n+1 > len(b) {
		return
	}
	for i := range min(n, maxTabs-len(p.clearedTabs)) {
		pos := int(int16(le.Uint16(b[2*i:])))
		kept := p.tabs[:0:0]
		for _, t := range p.tabs {
			if t.pos != pos {
				kept = append(kept, t)
			}
		}
		p.tabs = kept
		p.clearedTabs = append(p.clearedTabs, pos)
	}
	b = b[each*n:]
	m := int(b[0])
	b = b[1:]
	if 3*m > len(b) || len(p.tabs)+m > maxTabs {
		return
	}
	for i := range m {
		t := tabStop{pos: int(int16(le.Uint16(b[2*i:]))), jc: int(b[2*m+i] & 7), leader: int(b[2*m+i] >> 3 & 7)}
		p.tabs = append(p.tabs, t)
	}
}

var tabKinds = []string{"left", "center", "right", "decimal", "bar", "left", "num", "left"}

var tabLeaders = []string{"none", "dot", "hyphen", "underscore", "heavy", "middleDot", "none", "none"}

// finish puts what takes several modifiers into the list.
func (p *paraProps) finish() {
	jc := p.jc
	if jc < 0 && p.jc80 >= 0 {
		// The older modifier names sides of the page, not of the text.
		jc = p.jc80
		if p.bidi && (jc == 0 || jc == 2) {
			jc = 2 - jc
		}
	}
	if jc >= 0 && jc < len(alignments) && alignments[jc] != "" {
		a := alignments[jc]
		if p.bidi && p.jc >= 0 && (jc == 0 || jc == 2) {
			a = []string{"start", "", "end"}[jc]
		}
		p.set.val("jc", a)
	}
	pick := func(logical, physical *int) *int {
		if logical != nil {
			return logical
		}
		return physical
	}
	left80, right80 := p.left80, p.right80
	if p.bidi {
		left80, right80 = right80, left80
	}
	if v := pick(p.left, left80); v != nil {
		p.set.el("ind").attr("left", itoa(*v))
	}
	if v := pick(p.right, right80); v != nil {
		p.set.el("ind").attr("right", itoa(*v))
	}
	if v := pick(p.first, p.first80); v != nil {
		if *v < 0 {
			p.set.el("ind").attr("hanging", itoa(-*v))
		} else {
			p.set.el("ind").attr("firstLine", itoa(*v))
		}
	}
	if !p.borders.empty() {
		s := p.borders.wrap("pBdr", order("top left bottom right between bar"))
		p.set.reset("pBdr").inner = s[len("<w:pBdr>") : len(s)-len("</w:pBdr>")]
	}
	if !p.frame.empty() {
		*p.set.reset("framePr") = *p.frame.el("framePr")
	}
	if len(p.tabs) > 0 || len(p.clearedTabs) > 0 {
		used := map[int]bool{}
		var stops []tabStop
		for _, t := range p.tabs {
			used[t.pos] = true
			stops = append(stops, t)
		}
		for _, pos := range p.clearedTabs {
			if !used[pos] {
				used[pos] = true
				stops = append(stops, tabStop{pos: pos, jc: -1})
			}
		}
		slices.SortFunc(stops, func(a, b tabStop) int { return a.pos - b.pos })
		var list strings.Builder
		for _, t := range stops {
			e := &xel{}
			if t.jc < 0 {
				e.attr("val", "clear")
			} else {
				e.attr("val", tabKinds[t.jc])
				if tabLeaders[t.leader] != "none" {
					e.attr("leader", tabLeaders[t.leader])
				}
			}
			writeElement(&list, "tab", e.attr("pos", itoa(t.pos)))
		}
		p.set.reset("tabs").inner = list.String()
	}
}
