package main

import (
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"recursiveai.org/go/onedocument/schema"
)

const maxFileSize = 300 << 10

type generator struct {
	m       *model
	views   map[name]string // Go name of a view type, within its package
	enums   map[name]string // Go name of an enumeration type
	taken   map[string]map[string]bool
	byPkg   map[string][]name // types, grouped by namespace
	enumsOf map[string][]name
	spaces  map[string]map[string]bool // namespaces each package writes about
	imports map[string]bool            // of the file being written
	// untyped lists references left as plain nodes or strings because the
	// packages may not depend on each other.
	untyped map[string]bool
}

func pkgOf(t name) string { return namespaces[t.Space].pkg }

func findPkg(n string) pkg {
	return packages[slices.IndexFunc(packages, func(p pkg) bool { return p.name == n })]
}

func (g *generator) allowed(from, to string) bool {
	return from == to || to == "schema" || slices.Contains(findPkg(from).uses, to)
}

// camel makes an exported Go name of an XML name.
func camel(s string) string {
	var b strings.Builder
	for _, word := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if word == "id" {
			word = "ID"
		}
		r := []rune(word)
		r[0] = unicode.ToUpper(r[0])
		b.WriteString(string(r))
	}
	return b.String()
}

// unused returns want, or want followed by the first number that makes it new,
// and takes it.
func unused(taken map[string]bool, want string) string {
	n := want
	for i := 2; taken[n]; i++ {
		n = want + strconv.Itoa(i)
	}
	taken[n] = true
	return n
}

func stripKind(s string) string {
	for _, p := range []string{"CT_", "ST_", "EG_", "AG_"} {
		s = strings.TrimPrefix(s, p)
	}
	return s
}

func newGenerator(m *model) *generator {
	g := &generator{m: m, views: map[name]string{}, enums: map[name]string{},
		taken: map[string]map[string]bool{}, byPkg: map[string][]name{}, enumsOf: map[string][]name{},
		spaces: map[string]map[string]bool{}, untyped: map[string]bool{}}
	for _, p := range packages {
		g.taken[p.name] = map[string]bool{"Schema": true, "NS": true}
		g.spaces[p.name] = map[string]bool{}
	}
	// The runtime package has names of its own.
	for _, n := range []string{"Type", "Set", "Root", "Element", "Attribute", "Unit", "Twips", "HalfPoints",
		"CentiPoints", "EMU", "Angle", "Percent", "NumberOrPercent", "StringElement", "BoolElement",
		"IntElement", "FloatElement", "EnumElement"} {
		g.taken["schema"][n] = true
	}
	for _, ns := range namespaces {
		g.taken[ns.pkg]["NS"+camel(ns.prefix)] = true
		if ns.tag != "" {
			g.taken[ns.pkg]["NS"+ns.tag] = true
		}
	}
	sorted := slices.Clone(m.order)
	slices.SortStableFunc(sorted, func(a, b name) int { return strings.Compare(a.Space, b.Space) })
	for _, key := range sorted {
		p := pkgOf(key)
		g.byPkg[p] = append(g.byPkg[p], key)
		g.views[key] = unused(g.taken[p], g.viewName(key))
		m.types[key].view = g.views[key]
	}
	var enums []name
	for _, key := range m.lib.order["simpleType"] {
		if _, ok := namespaces[key.Space]; ok && m.kind(key, 0).k == "enum" {
			enums = append(enums, key)
		}
	}
	slices.SortStableFunc(enums, func(a, b name) int { return strings.Compare(a.Space, b.Space) })
	for _, key := range enums {
		p := pkgOf(key)
		g.enumsOf[p] = append(g.enumsOf[p], key)
		want := namespaces[key.Space].tag + camel(stripKind(key.Local))
		if g.taken[p][want] {
			want += "Value"
		}
		g.enums[key] = unused(g.taken[p], want)
	}
	return g
}

func (g *generator) viewName(key name) string {
	ns := namespaces[key.Space]
	if key.Local == "Attributes" {
		p := ns.tag
		if p == "" {
			p = strings.ToUpper(ns.prefix[:1]) + ns.prefix[1:]
		}
		return p + "Attributes"
	}
	owner, elem, anonymous := strings.Cut(key.Local, ".")
	if !anonymous {
		return ns.tag + camel(stripKind(owner))
	}
	n := g.views[name{Space: key.Space, Local: owner}]
	if n == "" {
		n = ns.tag + camel(stripKind(owner))
	}
	for _, part := range strings.Split(elem, ".") {
		n += camel(part)
	}
	return n
}

// spaceConst returns the constant a package writes for a namespace.
func (g *generator) spaceConst(p, space string) string {
	switch space {
	case "":
		return `""`
	case "http://www.w3.org/XML/1998/namespace":
		g.imports["recursiveai.org/go/onedocument/markup"] = true
		return "markup.XMLNamespace"
	}
	g.spaces[p][space] = true
	ns := namespaces[space]
	switch {
	case ns.pkg == p && ns.tag != "":
		return "NS" + ns.tag
	case ns.pkg == p && (len(g.ownSpaces(p)) == 1 || space == mainSpace[p]):
		return "NS"
	case ns.pkg == p && p != "schema":
		return "NS" + camel(ns.prefix)
	case ns.prefix != "":
		return "ns" + camel(ns.prefix)
	}
	// A namespace no pinned schema declares, such as Dublin Core.
	return "ns" + camel(externalPrefix(space))
}

var mainSpace = map[string]string{"dml": nsDML, "chartml": nsMain + "drawingml/2006/chart", "wml": nsWML,
	"sml": nsSML, "pml": nsPML,
	"vml": "urn:schemas-microsoft-com:vml"}

func (g *generator) ownSpaces(p string) []string {
	var out []string
	for space, ns := range namespaces {
		if ns.pkg == p {
			out = append(out, space)
		}
	}
	slices.Sort(out)
	return out
}

func externalPrefix(space string) string {
	switch space {
	case "http://purl.org/dc/elements/1.1/":
		return "dc"
	case "http://purl.org/dc/terms/":
		return "dcterms"
	case "http://www.w3.org/2003/InkML":
		return "inkml"
	case "http://www.w3.org/2000/09/xmldsig#":
		return "ds"
	}
	panic("no prefix for " + space)
}

func prefixOf(space string) string {
	switch space {
	case nsXSD:
		return "xsd"
	case "http://www.w3.org/XML/1998/namespace":
		return "xml"
	}
	if ns, ok := namespaces[space]; ok {
		return ns.prefix
	}
	return externalPrefix(space)
}

func qualified(space, local string) string {
	if space == "" {
		return local
	}
	return prefixOf(space) + ":" + local
}

// goType returns how package p writes the name of a type of package to.
func (g *generator) goType(p, to, typ string) string {
	if p == to {
		return typ
	}
	if to == "schema" {
		g.imports[runtimeImport] = true
	} else {
		g.imports[runtimeImport+"/"+to] = true
	}
	return to + "." + typ
}

// literal writes a view of the given type around the node expression.
func literal(typ, node string) string {
	if strings.Contains(typ, ".") {
		return typ + "{Node: " + node + "}"
	}
	return typ + "{" + node + "}"
}

// value describes the Go form of an attribute or content of a simple type.
type value struct {
	goType string
	k      kind
}

func (g *generator) value(p string, t name) value {
	k := g.m.kind(t, 0)
	rt := func(n string) string { return g.goType(p, "schema", n) }
	switch k.k {
	case "bool":
		return value{"bool", k}
	case "int":
		return value{"int64", k}
	case "uint":
		return value{"uint64", k}
	case "float":
		return value{"float64", k}
	case "bytes":
		return value{"[]byte", k}
	case "list":
		return value{"[]string", k}
	case "measure":
		return value{rt(k.unit), k}
	case "percent":
		return value{rt("Percent"), k}
	case "numberOrPercent":
		return value{rt("NumberOrPercent"), k}
	case "enum":
		to := pkgOf(k.enum)
		if g.allowed(p, to) {
			return value{g.goType(p, to, g.enums[k.enum]), k}
		}
		g.untyped[p+": enumeration "+qualified(k.enum.Space, k.enum.Local)] = true
	}
	return value{"string", kind{k: "string"}}
}

// defaultValue writes the Go literal of a schema default, or "".
func (v value) defaultValue(def string) string {
	if def == "" {
		return ""
	}
	number := func(ok bool, n int64) string {
		if !ok {
			return ""
		}
		return v.goType + "(" + strconv.FormatInt(n, 10) + ")"
	}
	switch v.k.k {
	case "string":
		return strconv.Quote(def)
	case "enum":
		return v.goType + "(" + strconv.Quote(def) + ")"
	case "bool":
		if b, ok := schema.ParseBool(def); ok {
			return strconv.FormatBool(b)
		}
	case "int", "uint":
		if n, ok := schema.ParseInt(def); ok {
			return strconv.FormatInt(n, 10)
		}
	case "float":
		if f, ok := schema.ParseFloat(def); ok && !strings.ContainsAny(def, "Na") {
			return strconv.FormatFloat(f, 'g', -1, 64)
		}
	case "percent":
		n, ok := schema.ParsePercent(def)
		return number(ok, int64(n))
	case "measure":
		var n int64
		var ok bool
		switch v.k.unit {
		case "Twips":
			x, k := schema.ParseMeasure[schema.Twips](def)
			n, ok = int64(x), k
		case "HalfPoints":
			x, k := schema.ParseMeasure[schema.HalfPoints](def)
			n, ok = int64(x), k
		case "CentiPoints":
			x, k := schema.ParseMeasure[schema.CentiPoints](def)
			n, ok = int64(x), k
		case "EMU":
			x, k := schema.ParseMeasure[schema.EMU](def)
			n, ok = int64(x), k
		case "Angle":
			x, k := schema.ParseMeasure[schema.Angle](def)
			n, ok = int64(x), k
		}
		return number(ok, n)
	}
	return ""
}

func (g *generator) attributeMethods(w *strings.Builder, p, view string, a *attribute, method string) {
	v := g.value(p, a.typ)
	space := g.spaceConst(p, a.space)
	args := "v.Node, " + space + ", " + strconv.Quote(a.local)
	xmlName := qualified(a.space, a.local)
	def := v.defaultValue(a.def)
	note := ""
	if def != "" {
		note = fmt.Sprintf(", or %q and false when it is absent", a.def)
	}
	fmt.Fprintf(w, "// %s returns the %s attribute%s.\nfunc (v %s) %s() (%s, bool) {\n", method, xmlName, note, view, method, v.goType)
	var get, set string
	rt := func(n string) string { return g.goType(p, "schema", n) }
	switch v.k.k {
	case "string":
		get = "v.Node.Attr(" + space + ", " + strconv.Quote(a.local) + ")"
		set = rt("SetAttr") + "(" + args + ", x)"
	case "enum":
		get = rt("Enum") + "[" + v.goType + "](" + args + ")"
		set = rt("SetAttr") + "(" + args + ", string(x))"
	case "bool", "int", "uint", "float", "bytes", "list":
		n := map[string]string{"bool": "Bool", "int": "Int", "uint": "Uint", "float": "Float", "bytes": "Bytes", "list": "List"}[v.k.k]
		get = rt(n) + "(" + args + ")"
		set = rt("Set"+n) + "(" + args + ", x)"
	case "measure":
		get = rt("Measure") + "[" + v.goType + "](" + args + ")"
		set = rt("SetMeasure") + "(" + args + ", x)"
	case "percent":
		get = rt("PercentAttr") + "(" + args + ")"
		set = rt("SetPercent") + "(" + args + ", x)"
	case "numberOrPercent":
		get = rt("NumberOrPercentAttr") + "(" + args + ")"
		set = rt("SetNumberOrPercent") + "(" + args + ", x)"
	}
	if def != "" {
		fmt.Fprintf(w, "if _, ok := v.Node.Attr(%s, %q); !ok {\nreturn %s, false\n}\n", space, a.local, def)
	}
	fmt.Fprintf(w, "return %s\n}\n\n", get)
	fmt.Fprintf(w, "// Set%s sets the %s attribute.\nfunc (v %s) Set%s(x %s) error {\nreturn %s\n}\n\n",
		method, xmlName, view, method, v.goType, set)
}

// childType returns the view type of a child element, "" when it is left as a
// node.
func (g *generator) childType(p string, e *element) string {
	switch e.class {
	case complexType:
		to := pkgOf(e.typ)
		if g.allowed(p, to) {
			return g.goType(p, to, g.views[e.typ])
		}
		g.untyped[p+": "+qualified(e.space, e.local)+" of "+qualified(e.typ.Space, e.typ.Local)] = true
	case simpleType:
		v := g.value(p, e.typ)
		rt := func(n string) string { return g.goType(p, "schema", n) }
		switch v.k.k {
		case "bool":
			return rt("BoolElement")
		case "int":
			return rt("IntElement")
		case "float":
			return rt("FloatElement")
		case "enum":
			return rt("EnumElement") + "[" + v.goType + "]"
		}
		return rt("StringElement")
	}
	return ""
}

// pick claims the first free set of method names made from base.
func pick(taken map[string]bool, base, suffix string, forms ...string) string {
	for i := 0; ; i++ {
		n := base
		if i > 0 {
			n += suffix
		}
		if i > 1 {
			n += strconv.Itoa(i)
		}
		if !slices.ContainsFunc(forms, func(f string) bool { return taken[fmt.Sprintf(f, n)] }) {
			for _, f := range forms {
				taken[fmt.Sprintf(f, n)] = true
			}
			return n
		}
	}
}

// emitType writes one view type with its descriptor and methods.
func (g *generator) emitType(w *strings.Builder, p string, t *ctype) {
	view := g.views[t.name]
	owner := namespaces[t.name.Space]
	taken := map[string]bool{"Node": true}

	// The descriptor.
	schemaName := func(n name) string {
		return "Space: " + g.spaceConst(p, n.Space) + ", Local: " + strconv.Quote(n.Local)
	}
	typeRef := func(n name) string {
		if n.Space == nsXSD {
			return `"xsd:` + n.Local + `"`
		}
		return strconv.Quote(qualified(n.Space, n.Local))
	}
	mk := func() { g.imports["recursiveai.org/go/onedocument/markup"] = true }
	mk()
	st := g.goType(p, "schema", "Type")
	fmt.Fprintf(w, "var t%s = %s{Name: markup.Name{%s}, View: %q,\n", view, st, schemaName(t.name), view)
	if len(t.attrs) > 0 {
		fmt.Fprintf(w, "Attributes: []%s{\n", g.goType(p, "schema", "Attribute"))
		for _, a := range t.attrs {
			w.WriteString("{")
			if a.space != "" {
				fmt.Fprintf(w, "Space: %s, ", g.spaceConst(p, a.space))
			}
			fmt.Fprintf(w, "Local: %q, Type: %s", a.local, typeRef(a.typ))
			if a.required {
				w.WriteString(", Required: true")
			}
			if a.def != "" {
				fmt.Fprintf(w, ", Default: %q", a.def)
			}
			w.WriteString("},\n")
		}
		w.WriteString("},\n")
	}
	if len(t.elems) > 0 {
		fmt.Fprintf(w, "Children: []%s{\n", g.goType(p, "schema", "Element"))
		for _, e := range t.elems {
			fmt.Fprintf(w, "{Space: %s, Local: %q", g.spaceConst(p, e.space), e.local)
			if e.class != unknownType {
				if e.typ.Space == nsXSD {
					fmt.Fprintf(w, ", TypeName: %s", typeRef(e.typ))
				} else {
					fmt.Fprintf(w, ", TypeSpace: %s, TypeName: %q", g.spaceConst(p, e.typ.Space), e.typ.Local)
				}
			}
			if e.rank != 0 {
				fmt.Fprintf(w, ", Rank: %d", e.rank)
			}
			if e.choice != 0 && e.choice < 256 && e.alt < 256 {
				fmt.Fprintf(w, ", Choice: %d, Alternative: %d", e.choice, e.alt)
			}
			if e.many {
				w.WriteString(", Many: true")
			}
			w.WriteString("},\n")
		}
		w.WriteString("},\n")
	}
	if t.text.Local != "" {
		fmt.Fprintf(w, "Text: %s,\n", typeRef(t.text))
	}
	if t.anyElem {
		w.WriteString("AnyElement: true,\n")
	}
	if t.anyAttr {
		w.WriteString("AnyAttribute: true,\n")
	}
	w.WriteString("}\n\n")

	// The type.
	what := fmt.Sprintf("the schema's %s", qualified(t.name.Space, t.name.Local))
	if t.used != "" {
		what += ", the type of " + t.used
	}
	part := owner.part
	if part == "" {
		part = "a Microsoft extension"
	}
	fmt.Fprintf(w, "// %s is a view of an element of %s\n// (%s, %s).\ntype %s struct{ Node markup.Node }\n\n",
		view, what, part, t.source, view)

	// Character content claims its names first, then attributes, then children.
	if t.text.Local != "" {
		v := g.value(p, t.text)
		rt := func(n string) string { return g.goType(p, "schema", n) }
		m := pick(taken, "Value", "Text", "%s", "Set%s")
		get, ret, set := "", "(string)", ""
		goType := v.goType
		switch v.k.k {
		case "int":
			get, ret, set = rt("ParseInt")+"(v.Node.Text())", "(int64, bool)", "strconv.FormatInt(x, 10)"
		case "uint":
			get, ret, set = rt("ParseUint")+"(v.Node.Text())", "(uint64, bool)", "strconv.FormatUint(x, 10)"
		case "float":
			get, ret, set = rt("ParseFloat")+"(v.Node.Text())", "(float64, bool)", rt("FormatFloat")+"(x)"
		case "bool":
			get, ret, set = rt("ParseBool")+"(v.Node.Text())", "(bool, bool)", rt("FormatBool")+"(x)"
		case "enum":
			get, ret, set = goType+"(v.Node.Text())", goType, "string(x)"
		default:
			get, ret, set, goType = "v.Node.Text()", "string", "x", "string"
		}
		if strings.HasPrefix(set, "strconv.") {
			g.imports["strconv"] = true
		}
		fmt.Fprintf(w, "// %s returns the character content.\nfunc (v %s) %s() %s {\nreturn %s\n}\n\n", m, view, m, ret, get)
		fmt.Fprintf(w, "// Set%s replaces the character content.\nfunc (v %s) Set%s(x %s) error {\nreturn %s(v.Node, %s)\n}\n\n",
			m, view, m, goType, rt("SetText"), set)
	}
	for _, a := range t.attrs {
		base := camel(a.local)
		if a.space != "" && a.space != t.name.Space {
			pre := prefixOf(a.space)
			if pre == "xml" {
				pre = "XML"
			} else {
				pre = strings.ToUpper(pre[:1]) + pre[1:]
			}
			base = pre + base
		}
		g.attributeMethods(w, p, view, a, pick(taken, base, "Attr", "%s", "Set%s"))
	}
	// A child of the type's own namespace has first call on its local name.
	children := slices.Clone(t.elems)
	slices.SortStableFunc(children, func(a, b *element) int {
		rank := func(e *element) int {
			if e.space == t.name.Space {
				return 0
			}
			return 1
		}
		return rank(a) - rank(b)
	})
	for _, e := range children {
		g.childMethods(w, p, view, t, e, taken)
	}
}

func (g *generator) childMethods(w *strings.Builder, p, view string, t *ctype, e *element, taken map[string]bool) {
	i := slices.Index(t.elems, e)
	typ := g.childType(p, e)
	node := typ == ""
	if node {
		g.imports["recursiveai.org/go/onedocument/markup"] = true
		typ = "markup.Node"
	}
	wrap := func(expr string) string {
		if node {
			return expr
		}
		return literal(typ, expr)
	}
	base := camel(e.local)
	suffix := "Elem"
	if e.space != t.name.Space && e.space != "" {
		if pre := prefixOf(e.space); pre != "" && taken[base] {
			suffix = strings.ToUpper(pre[:1]) + pre[1:]
		}
	}
	forms := []string{"%s", "Ensure%s"}
	if e.many {
		forms = []string{"%s", "Ensure%s", "Add%s", "Each%s"}
	}
	m := pick(taken, base, suffix, forms...)
	space := g.spaceConst(p, e.space)
	xmlName := qualified(e.space, e.local)
	rt := func(n string) string { return g.goType(p, "schema", n) }
	fmt.Fprintf(w, "// %s returns the first %s child, zero if there is none.\nfunc (v %s) %s() %s {\nreturn %s\n}\n\n",
		m, xmlName, view, m, typ, wrap(fmt.Sprintf("v.Node.Child(%s, %q)", space, e.local)))
	insert := func(verb, fn, does string) {
		fmt.Fprintf(w, "// %s%s %s.\nfunc (v %s) %s%s() (%s, error) {\n", verb, m, does, view, verb, m, typ)
		fmt.Fprintf(w, "n, err := %s(v.Node, &t%s, %d)\nreturn %s, err\n}\n\n", rt(fn), view, i, wrap("n"))
	}
	insert("Ensure", "Ensure", "returns the first "+xmlName+" child, inserting one if there is none")
	if !e.many {
		return
	}
	insert("Add", "Insert", "inserts a new "+xmlName+" child after those there are")
	g.imports["iter"] = true
	each := rt("Views") + "[" + typ + "]"
	if node {
		each = rt("Each")
	}
	fmt.Fprintf(w, "// Each%s iterates over the %s children.\nfunc (v %s) Each%s() iter.Seq[%s] {\nreturn %s(v.Node, %s, %q)\n}\n\n",
		m, xmlName, view, m, typ, each, space, e.local)
}

func (g *generator) emitEnum(w *strings.Builder, p string, key name) {
	t := g.enums[key]
	values := g.m.enumValues(key)
	fmt.Fprintf(w, "// %s is the enumeration %s.\ntype %s string\n\n// The values of [%s].\nconst (\n", t, qualified(key.Space, key.Local), t, t)
	for _, v := range values {
		fmt.Fprintf(w, "%s %s = %q\n", unused(g.taken[p], t+constName(v)), t, v)
	}
	w.WriteString(")\n\n")
}

func constName(v string) string {
	if v == "" {
		return "Empty"
	}
	if rest, ok := strings.CutPrefix(v, "-"); ok {
		v = "Minus " + rest
	}
	v = strings.NewReplacer("+", " Plus ", "%", " Percent ", "<", " Less ", ">", " Greater ", "=", " Equal ",
		"!", " Not ", "*", " Star ", "/", " Slash ", "#", " Hash ", "&", " And ").Replace(v)
	if n := camel(v); n != "" {
		return n
	}
	return "Value"
}

func header(sources []string) string {
	slices.Sort(sources)
	sources = slices.Compact(sources)
	var ecma, microsoft bool
	for _, s := range sources {
		if strings.HasPrefix(s, "microsoft/") {
			microsoft = true
		} else {
			ecma = true
		}
	}
	h := "// Code generated by schemagen. DO NOT EDIT.\n//\n// Generated from:\n"
	for _, s := range sources {
		h += "//   " + s + "\n"
	}
	if ecma {
		h += "// The ECMA-376 schemas are copyright Ecma International.\n"
	}
	if microsoft {
		h += "// The extension schemas are copyright Microsoft Corporation.\n"
	}
	return h + "// See THIRD-PARTY-NOTICES.md.\n\n"
}

// output writes the packages below dir, returning the files written.
func (g *generator) output(dir string) error {
	for _, p := range packages {
		if err := g.emitPackage(dir, p); err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
	}
	return nil
}

func (g *generator) emitPackage(dir string, p pkg) error {
	out := filepath.Join(dir, p.name)
	if p.name == "schema" {
		out = dir
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	old, err := filepath.Glob(filepath.Join(out, "zz_*.go"))
	if err != nil {
		return err
	}
	for _, f := range old {
		if err := os.Remove(f); err != nil {
			return err
		}
	}
	var body strings.Builder
	var sources []string
	g.imports = map[string]bool{}
	parts, stem := map[string]int{}, ""
	flush := func() error {
		if body.Len() == 0 {
			return nil
		}
		var f strings.Builder
		f.WriteString(header(sources))
		f.WriteString("package " + p.name + "\n\n")
		if len(g.imports) > 0 {
			var list []string
			for imp := range g.imports {
				list = append(list, imp)
			}
			slices.Sort(list)
			f.WriteString("import (\n")
			for _, imp := range list {
				fmt.Fprintf(&f, "%q\n", imp)
			}
			f.WriteString(")\n\n")
		}
		f.WriteString(body.String())
		parts[stem]++
		file := fmt.Sprintf("zz_%s_%d.go", stem, parts[stem])
		if err := writeGo(filepath.Join(out, file), f.String()); err != nil {
			return err
		}
		body.Reset()
		sources = nil
		g.imports = map[string]bool{}
		return nil
	}
	start := func(space string) error {
		n := namespaces[space].prefix
		if n != stem {
			if err := flush(); err != nil {
				return err
			}
			stem = n
		} else if body.Len() > maxFileSize {
			return flush()
		}
		return nil
	}
	var roots []root
	for _, key := range g.byPkg[p.name] {
		if err := start(key.Space); err != nil {
			return err
		}
		t := g.m.types[key]
		sources = append(sources, t.source)
		g.emitType(&body, p.name, t)
	}
	for _, key := range g.enumsOf[p.name] {
		if err := start(key.Space); err != nil {
			return err
		}
		sources = append(sources, g.m.lib.defs["simpleType"][key][0].schema.file)
		g.emitEnum(&body, p.name, key)
	}
	if err := flush(); err != nil {
		return err
	}

	// The set, then the package clause with its namespaces.
	for _, r := range g.m.roots {
		if pkgOf(r.name) == p.name {
			roots = append(roots, r)
		}
	}
	slices.SortStableFunc(roots, func(a, b root) int { return strings.Compare(a.name.Space, b.name.Space) })
	var set strings.Builder
	g.imports = map[string]bool{}
	if p.name != "schema" || len(g.byPkg[p.name]) > 0 {
		st := g.goType(p.name, "schema", "Set")
		fmt.Fprintf(&set, "var set = &%s{\n", st)
		if len(g.byPkg[p.name]) > 0 {
			fmt.Fprintf(&set, "Types: []*%s{\n", g.goType(p.name, "schema", "Type"))
			for _, key := range g.byPkg[p.name] {
				fmt.Fprintf(&set, "&t%s,\n", g.views[key])
			}
			set.WriteString("},\n")
		}
		if len(roots) > 0 {
			g.imports["recursiveai.org/go/onedocument/markup"] = true
			fmt.Fprintf(&set, "Roots: []%s{\n", g.goType(p.name, "schema", "Root"))
			for _, r := range roots {
				fmt.Fprintf(&set, "{Name: markup.Name{Space: %s, Local: %q}", g.spaceConst(p.name, r.name.Space), r.name.Local)
				switch {
				case r.class == unknownType:
				case r.typ.Space == nsXSD:
					fmt.Fprintf(&set, ", Type: markup.Name{Space: %q, Local: %q}", nsXSD, r.typ.Local)
				default:
					fmt.Fprintf(&set, ", Type: markup.Name{Space: %s, Local: %q}", g.spaceConst(p.name, r.typ.Space), r.typ.Local)
				}
				set.WriteString("},\n")
			}
			set.WriteString("},\n")
		}
		set.WriteString("}\n\n// Schema describes the types and global elements of this package.\n")
		fmt.Fprintf(&set, "func Schema() *%s { return set }\n", st)
	}

	var doc strings.Builder
	doc.WriteString("// Code generated by schemagen. DO NOT EDIT.\n\n")
	if p.name != "schema" {
		fmt.Fprintf(&doc, "// Package %s holds typed views of %s.\n//\n// The package schema describes how views work.\n", p.name, p.doc)
	}
	doc.WriteString("package " + p.name + "\n\n")
	var spaces []string
	for space := range g.spaces[p.name] {
		spaces = append(spaces, space)
	}
	slices.Sort(spaces)
	var exported, private []string
	for _, space := range g.ownSpaces(p.name) {
		c := g.spaceConst(p.name, space)
		exported = append(exported, fmt.Sprintf("%s = %q", c, space))
		spaces = slices.DeleteFunc(spaces, func(s string) bool { return s == space })
	}
	for _, space := range spaces {
		private = append(private, fmt.Sprintf("%s = %q", g.spaceConst(p.name, space), space))
	}
	if p.name != "schema" {
		fmt.Fprintf(&doc, "// The Transitional namespaces of the views.\nconst (\n%s\n)\n\n", strings.Join(exported, "\n"))
	} else {
		private = append(private, g.ownConsts()...)
	}
	if len(private) > 0 {
		fmt.Fprintf(&doc, "const (\n%s\n)\n", strings.Join(private, "\n"))
	}
	if err := writeGo(filepath.Join(out, "zz_doc.go"), doc.String()); err != nil {
		return err
	}
	if set.Len() == 0 {
		return nil
	}
	var f strings.Builder
	f.WriteString("// Code generated by schemagen. DO NOT EDIT.\n\npackage " + p.name + "\n\n")
	if len(g.imports) > 0 {
		var list []string
		for imp := range g.imports {
			list = append(list, strconv.Quote(imp))
		}
		slices.Sort(list)
		f.WriteString("import (\n" + strings.Join(list, "\n") + "\n)\n\n")
	}
	f.WriteString(set.String())
	return writeGo(filepath.Join(out, "zz_set.go"), f.String())
}

// ownConsts returns the namespace constants of the runtime package, which are
// not exported.
func (g *generator) ownConsts() []string {
	var out []string
	for space := range g.spaces["schema"] {
		if namespaces[space].pkg == "schema" {
			out = append(out, fmt.Sprintf("%s = %q", g.spaceConst("schema", space), space))
		}
	}
	slices.Sort(out)
	return out
}

func writeGo(file, src string) error {
	out, err := format.Source([]byte(src))
	if err != nil {
		_ = os.WriteFile(file+".bad", []byte(src), 0o644)
		return fmt.Errorf("%s: %w", file, err)
	}
	return os.WriteFile(file, out, 0o644)
}
