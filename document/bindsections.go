package document

import (
	"encoding/base64"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/binddata"
	"recursiveai.org/go/onedocument/markup"
)

// Limits on the data and the repeating sections of one binding.
const (
	maxBoundItems    = 100_000
	maxBoundControls = 1_000_000
)

// BindReport says what [Document.BindControls] could not do.
type BindReport struct {
	// Updated is the number of bound controls given a value of the data, and
	// SectionItems the number of items the bound repeating sections then hold.
	Updated, SectionItems int
	// Defects have codes beginning "binding.".
	Defects []diag.Defect
}

func (r *BindReport) add(c *ContentControl, code string, severity diag.Severity, message string) {
	if r == nil || len(r.Defects) >= 1000 {
		return
	}
	loc := diag.Location{Part: c.story.part.Name()}
	if at := c.node.Offset(); at >= 0 {
		loc = diag.At(loc.Part, at)
	}
	if x, ok := c.Binding(); ok {
		message += ": " + x.XPath
	}
	r.Defects = append(r.Defects, diag.Defect{Code: code, Severity: severity, Message: message, Location: loc})
}

// lookup reads a path as a path into data: the name of the root element is not
// matched, names ignore case, [n] takes the n-th of a list, and a list may
// stand for the element that holds a repeated one. A last step without a
// position gives everything of its name.
func lookup(data binddata.Value, steps []pathStep) (binddata.Value, bool, error) {
	v := data
	for i := 1; i < len(steps); i++ {
		s := steps[i]
		if v.Kind == binddata.List {
			// The list stood for the element before this one, so this step
			// picks from it.
			if s.index == 0 && i == len(steps)-1 {
				return v, true, nil
			}
			n := max(s.index, 1)
			if n > v.Len() {
				return binddata.Value{}, false, nil
			}
			item, err := v.Index(n - 1)
			if err != nil {
				return item, false, err
			}
			v = item
			continue
		}
		if s.index > 1 && v.Kind != binddata.Object {
			return binddata.Value{}, false, nil
		}
		next, ok, err := v.Field(s.name.Local)
		if !ok || err != nil {
			return next, false, err
		}
		v = next
		if v.Kind != binddata.List || s.index == 0 && i == len(steps)-1 {
			continue
		}
		if i+1 < len(steps) && !steps[i+1].attribute && s.index <= 1 {
			holds := false
			if v.Len() > 0 {
				first, err := v.Index(0)
				if err != nil {
					return first, false, err
				}
				if _, holds, err = first.Field(steps[i+1].name.Local); err != nil {
					return first, false, err
				}
			}
			if !holds {
				continue
			}
		}
		n := max(s.index, 1)
		if n > v.Len() {
			return binddata.Value{}, false, nil
		}
		if v, err = v.Index(n - 1); err != nil {
			return v, false, err
		}
	}
	return v, true, nil
}

// boundText returns a value of the data as a control takes it.
func boundText(v binddata.Value) (string, bool) {
	switch v.Kind {
	case binddata.Null, binddata.List:
		return "", false
	case binddata.Bool:
		return strconv.FormatBool(v.Bool), true
	case binddata.Bytes:
		return base64.StdEncoding.EncodeToString(v.Bytes), true
	case binddata.Object:
		// An XML element with attributes and text of its own is its text.
		return "", false
	}
	return v.String(), true
}

// BindControls writes data into the custom XML parts, and into the core
// properties, and shows it in the bound controls. A bound repeating section
// gets one item for each value the data has.
//
// The path of each binding is read as a path into data: the name of the root
// element is not matched, names ignore case, [n] takes the n-th of a list, and
// a list may stand for the element that holds a repeated one. data is a map,
// a struct, JSON as a json.RawMessage, XML read by [XML], or any value package
// template takes as data. Controls the data says nothing about keep their
// content, and are reported.
func (d *Document) BindControls(data any) (*BindReport, error) {
	v, err := binddata.Of(data, maxBoundItems)
	if err != nil {
		return nil, err
	}
	report, err := d.expandSections(&v)
	if err != nil {
		return nil, err
	}
	controls, err := d.ContentControls()
	if err != nil {
		return nil, err
	}
	b := d.bindings()
	for _, c := range controls {
		x, ok := c.Binding()
		kind := c.Type()
		if !ok || kind == RepeatingSectionControl || kind == RepeatingSectionItemControl {
			continue
		}
		switch kind {
		case GroupControl, EquationControl, BibliographyControl, CitationControl, BuildingBlockGalleryControl, BuildingBlockListControl:
			report.add(c, "binding.unsupported-control", diag.Dropped, "a "+kind.String()+" control holds no value")
			continue
		}
		if c.Level() == RowControl {
			report.add(c, "binding.unsupported-control", diag.Dropped, "a control around rows holds no value")
			continue
		}
		var steps []pathStep
		if f, core := coreField(x); core {
			steps = []pathStep{{}, {name: markup.Name{Local: f.String()}}}
		} else {
			parts := b.parts(x.StoreItemID)
			if len(parts) == 0 {
				report.add(c, "binding.store-not-found", diag.Dropped, "the data part is not there")
				continue
			}
			var ok bool
			if steps, ok = pathSteps(x, d.root(parts[0], "")); !ok {
				report.add(c, "binding.unsupported-path", diag.Dropped, "data cannot be written along the path")
				continue
			}
		}
		found, ok, err := lookup(v, steps)
		if err != nil {
			return nil, err
		}
		text, has := boundText(found)
		if !ok || !has {
			report.add(c, "binding.no-data", diag.Dropped, "the data has no value for the path")
			continue
		}
		write, err := c.display(text)
		switch err {
		case nil:
			report.Updated++
			err = b.push(c, write, true)
		case errValueNotListed:
			report.add(c, "binding.value-not-in-list", diag.Repaired, "the list has no item "+text)
			err = nil
		case errCannotShow:
			report.add(c, "binding.unsupported-control", diag.Dropped, "the control has nothing to show the value in")
			err = nil
		}
		if err != nil {
			return nil, err
		}
	}
	return report, nil
}

// items returns the items of a repeating section, in order.
func (c *ContentControl) sectionItems() []*ContentControl {
	var out []*ContentControl
	var stack []markup.Node
	push := func(n markup.Node) {
		mark := len(stack)
		for e := range n.Elements() {
			stack = append(stack, e)
		}
		slices.Reverse(stack[mark:])
	}
	push(c.content())
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if isW(n, "sdt") {
			item := &ContentControl{c.d, c.story, n}
			if item.Type() == RepeatingSectionItemControl {
				out = append(out, item)
			}
			continue
		}
		// Items of a table section stand around rows, inside the table.
		push(n)
	}
	return out
}

// expandSections gives every bound repeating section as many items as the data
// has, or, with no data given, as many as its data part holds, outer sections
// first.
func (d *Document) expandSections(data *binddata.Value) (*BindReport, error) {
	report := &BindReport{}
	done := map[markup.Node]bool{}
	total := 0
	var ids *controlIDs
	for {
		controls, err := d.ContentControls()
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(controls, func(c *ContentControl) bool {
			_, bound := c.Binding()
			return bound && !done[c.node] && c.Type() == RepeatingSectionControl
		})
		if i < 0 {
			return report, nil
		}
		c := controls[i]
		done[c.node] = true
		x, _ := c.Binding()
		b := d.bindings()
		parts := b.parts(x.StoreItemID)
		if len(parts) == 0 {
			if data != nil {
				report.add(c, "binding.store-not-found", diag.Dropped, "the data part is not there")
			}
			continue
		}
		var steps []pathStep
		var root markup.Node
		for _, p := range parts {
			r := d.root(p, "")
			s, ok := pathSteps(x, r)
			if ok && !r.IsZero() && r.Name() == s[0].name && len(s) > 1 && !s[len(s)-1].attribute {
				steps, root = s, r
				break
			}
		}
		if steps == nil {
			if data != nil {
				report.add(c, "binding.unsupported-path", diag.Dropped, "data cannot be written along the path")
			}
			continue
		}
		var count int
		if data == nil {
			count = len(nodes(root, steps))
			// A section whose data is nowhere keeps what it has.
			if count == 0 {
				continue
			}
		} else {
			v, ok, err := lookup(*data, steps)
			if err != nil {
				return nil, err
			}
			switch {
			case !ok:
				report.add(c, "binding.no-data", diag.Dropped, "the data has no value for the path")
				continue
			case v.Kind == binddata.List:
				count = v.Len()
			case v.Kind != binddata.Null:
				count = 1
			}
		}
		items := c.sectionItems()
		if len(items) == 0 {
			if count > 0 {
				report.add(c, "binding.no-template-item", diag.Dropped, "the repeating section has no item to copy")
			}
			continue
		}
		if total += count; total > maxBoundControls {
			return nil, &diag.LimitError{Limit: "MaxBoundItems", Max: maxBoundControls}
		}
		if data != nil {
			all := steps
			all[len(all)-1].index = 0
			if have := nodes(root, all); len(have) > count {
				for _, n := range have[count:] {
					if err := n.Remove(); err != nil {
						return nil, err
					}
				}
			}
		}
		for len(items) > count {
			last := items[len(items)-1]
			if err := d.removeNode(c.story.part, last.node); err != nil {
				return nil, err
			}
			items = items[:len(items)-1]
		}
		if count > len(items) {
			if ids == nil {
				ids = d.controlIDs(controls)
			}
			pattern := string(items[0].node.XML())
			for len(items) < count {
				added, err := items[len(items)-1].node.InsertXMLAfter(pattern)
				if err != nil {
					return nil, err
				}
				if err := ids.renew(added); err != nil {
					return nil, err
				}
				items = append(items, &ContentControl{d, c.story, added})
				if total += len(pattern) / 1024; total > maxBoundControls {
					return nil, &diag.LimitError{Limit: "MaxBoundItems", Max: maxBoundControls}
				}
			}
		}
		report.SectionItems += len(items)
		for i, item := range items {
			if err := reindex(item, steps, i+1); err != nil {
				return nil, err
			}
		}
	}
}

// reindex points the bindings inside item i of a section to the i-th of the
// elements the section repeats.
func reindex(item *ContentControl, section []pathStep, i int) error {
	depth := len(section) - 1
	var controls []markup.Node
	controls = append(controls, item.node)
	for n := range item.node.Descendants() {
		if isW(n, "sdt") {
			controls = append(controls, n)
		}
	}
	for _, n := range controls {
		c := &ContentControl{item.d, item.story, n}
		x, ok := c.Binding()
		if !ok {
			continue
		}
		absolute := strings.HasPrefix(x.XPath, "/")
		parts := strings.Split(strings.TrimPrefix(x.XPath, "/"), "/")
		if len(parts) <= depth {
			continue
		}
		inside := true
		for k := 0; k <= depth; k++ {
			name, pred, _ := strings.Cut(parts[k], "[")
			if _, local, ok := strings.Cut(name, ":"); ok {
				name = local
			}
			index := 1
			if pred != "" {
				index, _ = strconv.Atoi(strings.TrimSuffix(pred, "]"))
			}
			inside = inside && name == section[k].name.Local && (k == depth || index == max(section[k].index, 1))
		}
		if !inside {
			continue
		}
		name, _, _ := strings.Cut(parts[depth], "[")
		parts[depth] = name + "[" + strconv.Itoa(i) + "]"
		path := strings.Join(parts, "/")
		if absolute {
			path = "/" + path
		}
		if path != x.XPath {
			x.XPath = path
			if err := c.SetBinding(x); err != nil {
				return err
			}
		}
	}
	return nil
}

// controlIDs numbers the copies of a repeating section item.
type controlIDs struct{ control, drawing int }

func (d *Document) controlIDs(controls []*ContentControl) *controlIDs {
	ids := &controlIDs{}
	for _, c := range controls {
		ids.control = max(ids.control, c.ID())
	}
	stories, _ := d.Stories()
	for _, s := range stories {
		for n := range s.node.Descendants() {
			if n.Kind() == markup.ElementNode && n.Is(nsWP, "docPr") {
				v, _ := n.Attr("", "id")
				id, _ := strconv.Atoi(v)
				ids.drawing = max(ids.drawing, id)
			}
		}
	}
	return ids
}

// renew gives a copy identifiers of its own and drops its bookmarks.
func (ids *controlIDs) renew(root markup.Node) error {
	var bookmarks []markup.Node
	var err error
	for n := range root.Descendants() {
		if n.Kind() != markup.ElementNode {
			continue
		}
		n.RemoveAttr(nsW14, "paraId")
		n.RemoveAttr(nsW14, "textId")
		switch {
		case n.Is(nsWP, "docPr"):
			ids.drawing++
			err = n.SetAttr("", "id", itoa(ids.drawing))
		case isW(n, "id") && isW(n.Parent(), "sdtPr"):
			ids.control++
			err = setW(n, "val", itoa(ids.control))
		case isW(n, "bookmarkStart") || isW(n, "bookmarkEnd"):
			bookmarks = append(bookmarks, n)
		}
		if err != nil {
			return err
		}
	}
	for _, n := range bookmarks {
		if err := n.Remove(); err != nil {
			return err
		}
	}
	return nil
}
