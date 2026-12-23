package odfchart

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/opc"
)

// Charts finds the charts of an Office package as they are asked for.
type Charts struct {
	Package *opc.Package
	found   map[string]*chart.Chart
}

// Of returns the chart that the relationship of a part points at, or nil when
// there is none that can be read.
func (c *Charts) Of(host *opc.Part, id string) *chart.Chart {
	if c.found == nil {
		c.found = map[string]*chart.Chart{}
		list, err := chart.Find(c.Package)
		if err != nil {
			return nil
		}
		for _, e := range list {
			c.found[e.Part.Name()] = e.Chart
		}
	}
	rels, err := host.Relationships()
	if err != nil {
		return nil
	}
	rel, ok := rels.ByID(id)
	if !ok || rel.External || rels.Part(rel) == nil {
		return nil
	}
	return c.found[rels.Part(rel).Name()]
}

// Reference is the draw:object element that shows the n-th chart object of a
// package (OpenDocument 1.3 Part 3, 10.4.6.2).
func Reference(n int, o *Object) string {
	return element("draw:object", "", "xlink:href", "./"+folder(n), "xlink:type", "simple", "xlink:show", "embed",
		"xlink:actuate", "onLoad", "draw:notify-on-update-of-ranges", strings.Join(o.Ranges, " "))
}

func folder(n int) string { return "Object " + strconv.Itoa(n) }

// Store adds the chart object to the package as its n-th.
func Store(out *odf.Package, n int, o *Object) error {
	dir := folder(n)
	if err := out.Set(dir+"/"+odf.ContentPart, "text/xml", o.Content); err != nil {
		return err
	}
	if err := out.Set(dir+"/"+odf.StylesPart, "text/xml", o.Styles); err != nil {
		return err
	}
	return out.Set(dir+"/", MediaType, nil)
}
