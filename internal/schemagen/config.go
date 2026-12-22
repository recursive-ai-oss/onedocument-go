package main

import "strings"

const (
	nsMain        = "http://schemas.openxmlformats.org/"
	nsOffice      = "http://schemas.microsoft.com/office/"
	nsXSD         = "http://www.w3.org/2001/XMLSchema"
	nsWML         = nsMain + "wordprocessingml/2006/main"
	nsSML         = nsMain + "spreadsheetml/2006/main"
	nsPML         = nsMain + "presentationml/2006/main"
	nsDML         = nsMain + "drawingml/2006/main"
	nsShared      = nsMain + "officeDocument/2006/sharedTypes"
	nsRelations   = nsMain + "officeDocument/2006/relationships"
	nsPackage     = nsMain + "package/2006/"
	runtimeImport = "recursiveai.org/go/onedocument/schema"
)

// pkg is one generated package.
type pkg struct {
	name string
	doc  string // completes "Package name holds typed views of ..."
	// uses lists the packages this one may refer to. A reference to any other,
	// which would close a cycle or drag in an unrelated format, is left as a
	// plain node or string.
	uses []string
}

// The packages, each after those it may use. "schema" is the runtime package,
// into which the shared simple types are generated.
var packages = []pkg{
	{name: "schema"},
	{name: "dml", doc: "DrawingML: shapes, text, fills, themes and pictures"},
	{name: "chartml", doc: "DrawingML charts and the drawings on them", uses: []string{"dml"}},
	{name: "diagramml", doc: "DrawingML diagrams (SmartArt)", uses: []string{"dml"}},
	{name: "omath", doc: "Office Math equations", uses: []string{"dml"}},
	{name: "wpdraw", doc: "the DrawingML anchors of word processing documents", uses: []string{"dml"}},
	{name: "xdr", doc: "the DrawingML anchors of spreadsheets", uses: []string{"dml"}},
	{name: "wml", doc: "WordprocessingML: Word documents", uses: []string{"dml", "omath", "wpdraw", "shared"}},
	{name: "sml", doc: "SpreadsheetML: Excel workbooks", uses: []string{"dml", "xdr"}},
	{name: "pml", doc: "PresentationML: PowerPoint presentations", uses: []string{"dml"}},
	{name: "vml", doc: "VML, the legacy drawing markup of Transitional documents"},
	{name: "shared", doc: "the parts shared by all formats: document properties, custom XML, bibliography and additional characteristics"},
	{name: "packaging", doc: "the package parts of the Open Packaging Conventions: content types, relationships, core properties and signatures"},
	{name: "dmlext", doc: "the Microsoft extensions of DrawingML", uses: []string{"dml", "diagramml", "omath"}},
	{name: "chartext", doc: "the Microsoft extensions of DrawingML charts", uses: []string{"dml", "chartml", "dmlext"}},
	{name: "wmlext", doc: "the Microsoft extensions of WordprocessingML", uses: []string{"wml", "dml", "wpdraw", "dmlext"}},
	{name: "smlext", doc: "the Microsoft extensions of SpreadsheetML", uses: []string{"sml", "dml", "xdr", "dmlext"}},
	{name: "pmlext", doc: "the Microsoft extensions of PresentationML", uses: []string{"pml", "dml", "dmlext"}},
}

// namespace places one XML namespace.
type namespace struct {
	pkg    string
	prefix string // the conventional XML prefix, used in comments and type names
	tag    string // the prefix of Go names, in packages that hold several namespaces
	part   string // the ECMA-376 part, "" for a Microsoft extension
}

const (
	part1 = "ECMA-376 Part 1"
	part2 = "ECMA-376 Part 2"
	part4 = "ECMA-376 Part 4"
)

func ecma(uri, pkg, prefix, part string) (string, namespace) {
	return uri, namespace{pkg: pkg, prefix: prefix, part: part}
}

// ext places an extension namespace, named after its conventional prefix.
func ext(pkg, prefix string) namespace {
	return namespace{pkg: pkg, prefix: prefix, tag: strings.ToUpper(prefix[:1]) + prefix[1:]}
}

var namespaces = func() map[string]namespace {
	m := map[string]namespace{}
	add := func(uri string, n namespace) { m[uri] = n }
	add(ecma(nsDML, "dml", "a", part1))
	add(ecma(nsMain+"drawingml/2006/picture", "dml", "pic", part1))
	add(ecma(nsMain+"drawingml/2006/lockedCanvas", "dml", "lc", part1))
	add(ecma(nsMain+"drawingml/2006/chart", "chartml", "c", part1))
	add(ecma(nsMain+"drawingml/2006/chartDrawing", "chartml", "cdr", part1))
	add(ecma(nsMain+"drawingml/2006/diagram", "diagramml", "dgm", part1))
	add(ecma(nsMain+"officeDocument/2006/math", "omath", "m", part1))
	add(ecma(nsMain+"drawingml/2006/wordprocessingDrawing", "wpdraw", "wp", part1))
	add(ecma(nsMain+"drawingml/2006/spreadsheetDrawing", "xdr", "xdr", part1))
	add(ecma(nsWML, "wml", "w", part1))
	add(ecma(nsSML, "sml", "x", part1))
	add(ecma(nsPML, "pml", "p", part1))
	add(ecma(nsShared, "schema", "s", part1))
	add(ecma(nsRelations, "schema", "r", part1))
	for uri, prefix := range map[string]string{
		nsMain + "officeDocument/2006/characteristics":     "ac",
		nsMain + "officeDocument/2006/bibliography":        "b",
		nsMain + "officeDocument/2006/customXml":           "ds",
		nsMain + "schemaLibrary/2006/main":                 "sl",
		nsMain + "officeDocument/2006/custom-properties":   "cust",
		nsMain + "officeDocument/2006/extended-properties": "ep",
		nsMain + "officeDocument/2006/docPropsVTypes":      "vt",
	} {
		// These share a package and have types of the same names.
		m[uri] = namespace{pkg: "shared", prefix: prefix, part: part1}
	}
	for uri, prefix := range map[string]string{
		"urn:schemas-microsoft-com:vml":               "v",
		"urn:schemas-microsoft-com:office:office":     "o",
		"urn:schemas-microsoft-com:office:excel":      "x",
		"urn:schemas-microsoft-com:office:word":       "w10",
		"urn:schemas-microsoft-com:office:powerpoint": "pvml",
	} {
		n := namespace{pkg: "vml", prefix: prefix, part: part4}
		switch prefix {
		case "o":
			n.tag = "Office"
		case "x":
			n.tag = "Excel"
		case "w10":
			n.tag = "Word"
		case "pvml":
			n.tag = "PowerPoint"
		}
		m[uri] = n
	}
	add(ecma(nsPackage+"content-types", "packaging", "ct", part2))
	add(ecma(nsPackage+"relationships", "packaging", "pr", part2))
	add(ecma(nsPackage+"metadata/core-properties", "packaging", "cp", part2))
	add(ecma(nsPackage+"digital-signature", "packaging", "mdssi", part2))

	for pkgName, list := range map[string][][2]string{
		"wmlext": {
			{"word/2006/wordml", "wne"}, {"word/2010/wordml", "w14"}, {"word/2012/wordml", "w15"},
			{"word/2015/wordml/symex", "w16se"}, {"word/2016/wordml/cid", "w16cid"}, {"word/2018/wordml", "w16"},
			{"word/2018/wordml/cex", "w16cex"}, {"word/2020/wordml/sdtdatahash", "w16sdtdh"},
			{"word/2023/wordml/word16du", "w16du"}, {"word/2024/wordml/sdtformatlock", "w16sdtfl"},
			{"word/2026/wordml/cei", "w16cei"}, {"word/2010/wordprocessingShape", "wps"},
			{"word/2010/wordprocessingGroup", "wpg"}, {"word/2010/wordprocessingCanvas", "wpc"},
			{"word/2010/wordprocessingDrawing", "wp14"}, {"word/2012/wordprocessingDrawing", "wp15"},
			{"word/2020/oembed", "woe"},
		},
		"smlext": {
			{"excel/2006/main", "xm"}, {"excel/2008/2/main", "xne"}, {"spreadsheetml/2009/9/main", "x14"},
			{"spreadsheetml/2009/9/ac", "x14ac"}, {"spreadsheetml/2010/11/main", "x15"},
			{"spreadsheetml/2010/11/ac", "x15ac"}, {"spreadsheetml/2011/1/ac", "x12ac"},
			{"spreadsheetml/2014/11/main", "x16"}, {"spreadsheetml/2015/02/main", "x16r2"},
			{"spreadsheetml/2014/revision", "xr"}, {"spreadsheetml/2015/revision2", "xr2"},
			{"spreadsheetml/2016/revision3", "xr3"}, {"spreadsheetml/2016/revision5", "xr5"},
			{"spreadsheetml/2016/revision6", "xr6"}, {"spreadsheetml/2016/revision9", "xr9"},
			{"spreadsheetml/2016/revision10", "xr10"}, {"spreadsheetml/2016/pivotdefaultlayout", "xpdl"},
			{"spreadsheetml/2017/richdata", "xlrd"}, {"spreadsheetml/2017/richdata2", "xlrd2"},
			{"spreadsheetml/2017/dynamicarray", "xda"}, {"spreadsheetml/2018/calcfeatures", "xcalcf"},
			{"spreadsheetml/2018/threadedcomments", "xltc"}, {"spreadsheetml/2018/08/main", "x1808"},
			{"spreadsheetml/2019/namedsheetviews", "xnsv"}, {"spreadsheetml/2019/extlinksprops", "xxlnp"},
			{"spreadsheetml/2020/richdatawebimage", "xlrdwi"}, {"spreadsheetml/2020/pivotNov2020", "xpn"},
			{"spreadsheetml/2020/threadedcomments2", "xltc2"}, {"spreadsheetml/2020/richvaluerefresh", "xlrvr"},
			{"spreadsheetml/2021/extlinks2021", "xxl21"}, {"spreadsheetml/2022/pivotVersionInfo", "xpvi"},
			{"spreadsheetml/2022/pivotRichData", "xprd"}, {"spreadsheetml/2022/richvaluerel", "xlrvrel"},
			{"spreadsheetml/2022/featurepropertybag", "xfpb"}, {"spreadsheetml/2023/msForms", "xmsf"},
			{"spreadsheetml/2023/externalCodeService", "xecs"}, {"spreadsheetml/2023/python", "xlpy"},
			{"spreadsheetml/2023/pivot2023Calculation", "xpcalc"}, {"spreadsheetml/2024/pivotAutoRefresh", "xpar"},
			{"spreadsheetml/2024/workbookCompatibilityVersion", "xcv"},
			{"spreadsheetml/2023/showDataTypeIcons", "xsdti"}, {"spreadsheetml/2025/externalCodeService2", "xecs2"},
			{"spreadsheetml/2025/pivotDataSource", "xpds"}, {"excel/2010/spreadsheetDrawing", "xdr14"},
			{"drawing/2010/slicer", "sle"}, {"drawing/2012/timeslicer", "tsle"},
		},
		"pmlext": {
			{"powerpoint/2010/main", "p14"}, {"powerpoint/2012/main", "p15"}, {"powerpoint/2013/main/command", "pc"},
			{"powerpoint/2014/inkAction", "iact"}, {"powerpoint/2015/main", "p1510"}, {"powerpoint/2015/09/main", "p159"},
			{"powerpoint/2015/10/main", "p1510a"}, {"powerpoint/2016/6/main", "p166"},
			{"powerpoint/2016/sectionzoom", "psez"}, {"powerpoint/2016/slidezoom", "pslz"},
			{"powerpoint/2016/summaryzoom", "psuz"}, {"powerpoint/2017/3/main", "p173"},
			{"powerpoint/2017/10/main", "p1710"}, {"powerpoint/2018/4/main", "p184"},
			{"powerpoint/2018/8/main", "p188"}, {"powerpoint/2019/9/main/command", "pc226"},
			{"powerpoint/2020/02/main", "p202"}, {"powerpoint/2022/03/main", "p223"},
			{"powerpoint/2022/06/main/command", "pc2"}, {"powerpoint/2022/08/main", "p228"},
			{"powerpoint/2023/02/main", "p232"},
		},
		"chartext": {
			{"drawing/2007/8/2/chart", "c14"}, {"drawing/2010/chartDrawing", "cdr14"}, {"drawing/2012/chart", "c15"},
			{"drawing/2012/chartStyle", "cs"}, {"drawing/2014/chart", "c16"}, {"drawing/2014/chart/ac", "c16ac"},
			{"drawing/2014/chartex", "cx"}, {"drawing/2015/06/chart", "c15a"}, {"drawing/2017/03/chart", "c173"},
		},
		"dmlext": {
			{"drawing/2008/diagram", "dsp"}, {"drawing/2010/main", "a14"}, {"drawing/2010/picture", "pic14"},
			{"drawing/2010/diagram", "dgm14"}, {"drawing/2012/main", "a15"}, {"thememl/2012/main", "thm15"},
			{"drawing/2013/main/command", "oac"}, {"drawing/2014/main", "a16"}, {"drawing/2016/SVG/main", "asvg"},
			{"drawing/2016/11/main", "a1611"}, {"drawing/2016/11/diagram", "dgm1611"},
			{"drawing/2016/12/diagram", "dgm1612"}, {"drawing/2016/ink", "aink"}, {"drawing/2017/model3d", "am3d"},
			{"drawing/2017/decorative", "adec"}, {"drawing/2018/hyperlinkcolor", "ahyp"},
			{"drawing/2018/animation", "aanim"}, {"drawing/2018/animation/model3d", "an3d"},
			{"drawing/2018/sketchyshapes", "ask"}, {"drawing/2020/classificationShape", "aclsh"},
			{"drawing/2021/scriptlink", "asl"}, {"drawing/2021/livefeed", "alf"},
			{"drawing/2022/imageformula", "aif"},
		},
	} {
		for _, e := range list {
			m[nsOffice+e[0]] = ext(pkgName, e[1])
		}
	}
	m["http://schemas.microsoft.com/ink/2010/main"] = ext("dmlext", "msink")
	return m
}()
