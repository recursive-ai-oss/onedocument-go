package main

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/schema"
	"recursiveai.org/go/onedocument/schema/chartext"
	"recursiveai.org/go/onedocument/schema/chartml"
	"recursiveai.org/go/onedocument/schema/diagramml"
	"recursiveai.org/go/onedocument/schema/dml"
	"recursiveai.org/go/onedocument/schema/dmlext"
	"recursiveai.org/go/onedocument/schema/omath"
	"recursiveai.org/go/onedocument/schema/packaging"
	"recursiveai.org/go/onedocument/schema/pml"
	"recursiveai.org/go/onedocument/schema/pmlext"
	"recursiveai.org/go/onedocument/schema/shared"
	"recursiveai.org/go/onedocument/schema/sml"
	"recursiveai.org/go/onedocument/schema/smlext"
	"recursiveai.org/go/onedocument/schema/vml"
	"recursiveai.org/go/onedocument/schema/wml"
	"recursiveai.org/go/onedocument/schema/wmlext"
	"recursiveai.org/go/onedocument/schema/wpdraw"
	"recursiveai.org/go/onedocument/schema/xdr"
)

var sets = map[string]*schema.Set{
	"chartext": chartext.Schema(), "chartml": chartml.Schema(),
	"diagramml": diagramml.Schema(), "dml": dml.Schema(), "dmlext": dmlext.Schema(), "omath": omath.Schema(),
	"packaging": packaging.Schema(), "pml": pml.Schema(), "pmlext": pmlext.Schema(), "shared": shared.Schema(),
	"sml": sml.Schema(), "smlext": smlext.Schema(), "vml": vml.Schema(), "wml": wml.Schema(),
	"wmlext": wmlext.Schema(), "wpdraw": wpdraw.Schema(), "xdr": xdr.Schema(),
}

const committed = "../../schema"

func generated(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasPrefix(d.Name(), "zz_") {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		files[rel], err = os.ReadFile(p)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestRegeneratingChangesNothing(t *testing.T) {
	g, err := generate("xsd")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := g.output(dir); err != nil {
		t.Fatal(err)
	}
	want, got := generated(t, committed), generated(t, dir)
	for name, data := range got {
		if !bytes.Equal(want[name], data) {
			t.Errorf("%s differs from the committed file", name)
		}
	}
	for name, data := range want {
		if got[name] == nil {
			t.Errorf("%s is no longer generated", name)
		}
		if len(data) > 1<<20 {
			t.Errorf("%s is over 1 MB", name)
		}
	}
}

// TestEveryDeclarationHasAView walks the schemas on its own, without the
// generator's model, and looks each element and attribute up in the generated
// data.
func TestEveryDeclarationHasAView(t *testing.T) {
	lib, err := load("xsd")
	if err != nil {
		t.Fatal(err)
	}
	types := map[name]*schema.Type{}
	elements, attributes := map[name]bool{}, map[name]bool{}
	for _, set := range sets {
		for _, typ := range set.Types {
			types[typ.Name] = typ
			for _, e := range typ.Children {
				elements[name{Space: e.Space, Local: e.Local}] = true
			}
			for _, a := range typ.Attributes {
				attributes[name{Space: a.Space, Local: a.Local}] = true
			}
		}
		for _, r := range set.Roots {
			elements[r.Name] = true
		}
	}

	declarations, inTypes := map[string]int{}, 0
	for _, x := range lib.schemas {
		top := lib.roots[x]
		for n := range top.Descendants() {
			local := attr(n, "name")
			if local == "" || !is(n, "element") && !is(n, "attribute") {
				continue
			}
			declarations[n.LocalName()]++
			key := name{Space: x.target, Local: local}
			global := n.Parent() == top
			switch {
			case is(n, "element"):
				if !global && !x.qualifiedElements && attr(n, "form") != "qualified" {
					key.Space = ""
				}
				if !elements[key] {
					t.Errorf("%s: element %s has no view", x.file, local)
				}
			default:
				if !global && attr(n, "form") != "qualified" && (attr(n, "form") != "" || !x.qualifiedAttrs) {
					key.Space = ""
				}
				if !attributes[key] {
					t.Errorf("%s: attribute %s has no view", x.file, local)
				}
			}
		}

		// Type by type: each named complex type holds all it declares, through
		// its groups and base types.
		for c := range top.Elements() {
			if !is(c, "complexType") {
				continue
			}
			typ := types[name{Space: x.target, Local: attr(c, "name")}]
			if typ == nil {
				t.Errorf("%s: type %s has no view", x.file, attr(c, "name"))
				continue
			}
			var walk func(n markup.Node, x *xsd, depth int)
			walk = func(n markup.Node, x *xsd, depth int) {
				if depth > 40 {
					return
				}
				for m := range n.Elements() {
					kind := m.LocalName()
					ref := attr(m, "ref")
					switch {
					case kind == "element" || kind == "attribute":
						local := attr(m, "name")
						if ref != "" {
							local = qname(m, x, ref).Local
						}
						found := false
						if kind == "element" {
							found = slices.ContainsFunc(typ.Children, func(e schema.Element) bool { return e.Local == local })
						} else {
							found = attr(m, "use") == "prohibited" ||
								slices.ContainsFunc(typ.Attributes, func(a schema.Attribute) bool { return a.Local == local })
						}
						inTypes++
						if !found {
							t.Errorf("%s: %s lacks %s %s", x.file, typ.Name.Local, kind, local)
						}
						continue
					case (kind == "group" || kind == "attributeGroup") && ref != "":
						if d, ok := lib.find(kind, qname(m, x, ref), x); ok {
							walk(d.node, d.schema, depth+1)
						}
					case kind == "extension":
						if d, ok := lib.find("complexType", qname(m, x, attr(m, "base")), x); ok {
							walk(d.node, d.schema, depth+1)
						}
					}
					walk(m, x, depth+1)
				}
			}
			walk(c, x, 0)
		}
	}
	t.Logf("%d schema files, %d element and %d attribute declarations, %d uses inside named types",
		len(lib.schemas), declarations["element"], declarations["attribute"], inTypes)
}

// TestEveryDescribedMemberHasMethods reads the generated source: each view
// mentions every child and attribute its description lists.
func TestEveryDescribedMemberHasMethods(t *testing.T) {
	for pkg, set := range sets {
		dir := filepath.Join(committed, pkg)
		if pkg == "schema" {
			dir = committed
		}
		files, err := filepath.Glob(filepath.Join(dir, "zz_*.go"))
		if err != nil {
			t.Fatal(err)
		}
		literals := map[string]map[string]bool{} // by receiver
		for _, f := range files {
			parsed, err := parser.ParseFile(token.NewFileSet(), f, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range parsed.Decls {
				fn, ok := d.(*ast.FuncDecl)
				if !ok || fn.Recv == nil {
					continue
				}
				recv := fn.Recv.List[0].Type.(*ast.Ident).Name
				if literals[recv] == nil {
					literals[recv] = map[string]bool{}
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						s, _ := strconv.Unquote(lit.Value)
						literals[recv][s] = true
					}
					return true
				})
			}
		}
		for _, typ := range set.Types {
			for _, e := range typ.Children {
				if !literals[typ.View][e.Local] {
					t.Errorf("%s.%s has no method for child %s", pkg, typ.View, e.Local)
				}
			}
			for _, a := range typ.Attributes {
				if !literals[typ.View][a.Local] {
					t.Errorf("%s.%s has no method for attribute %s", pkg, typ.View, a.Local)
				}
			}
		}
	}
}
