package document

import (
	"encoding/base64"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/databind"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/internal/imagehead"
	"recursiveai.org/go/onedocument/internal/xpath"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// coreStore is the store item id that stands for the core properties of the
// package ([MS-OI29500] 17.5.2.6).
const coreStore = "{6C3C8BC8-F283-45AE-878A-BAB7291924A1}"

const nsDataStore = "http://schemas.openxmlformats.org/officeDocument/2006/customXml"

// maxBindingSteps bounds the work of evaluating one binding.
const maxBindingSteps = 10_000_000

// DataStore is a custom XML part that content controls can be bound to
// (ECMA-376 Part 1, 22.5).
type DataStore struct {
	// ItemID is the id a [Binding] names the part by, "" if it has none.
	ItemID string
	// RootNamespace is the namespace of the document element.
	RootNamespace string
	// Schemas are the namespaces the part says it follows.
	Schemas []string
	// Part holds the XML.
	Part *opc.Part
}

// DataStores returns the custom XML parts of the document.
func (d *Document) DataStores() []DataStore {
	rels, err := d.main.Relationships()
	if err != nil {
		return nil
	}
	var out []DataStore
	for r := range rels.ByType(relBase + "customXml") {
		item := rels.Part(r)
		if item == nil {
			continue
		}
		s := DataStore{Part: item}
		if root := d.root(item, ""); !root.IsZero() {
			s.RootNamespace = root.NamespaceURI()
		}
		if own, err := item.Relationships(); err == nil {
			for p := range own.ByType(relBase + "customXmlProps") {
				props := d.root(own.Part(p), "")
				if id, ok := anyAttr(props, "itemID"); ok {
					s.ItemID = id
				}
				for ref := range props.Child(nsDataStore, "schemaRefs").Elements() {
					if uri, ok := anyAttr(ref, "uri"); ok {
						s.Schemas = append(s.Schemas, uri)
					}
				}
			}
		}
		out = append(out, s)
	}
	return out
}

// BindingStatus says what the path of a binding leads to.
type BindingStatus uint8

// The statuses.
const (
	BindingResolved        BindingStatus = iota + 1 // to a node
	BindingNoMatch                                  // to nothing
	BindingStoreNotFound                            // the data part is not there
	BindingUnsupportedPath                          // to a value that is not a node
	BindingInvalid                                  // the path cannot be read
)

// String returns "resolved", "noMatch", "storeNotFound", "unsupportedPath" or
// "invalid".
func (s BindingStatus) String() string {
	return [...]string{"", "resolved", "noMatch", "storeNotFound", "unsupportedPath", "invalid"}[min(s, BindingInvalid)]
}

// prefixMappings reads declarations such as xmlns:ns0='urn:example'.
func prefixMappings(s string) map[string]string {
	out := map[string]string{}
	for {
		_, after, ok := strings.Cut(s, "xmlns:")
		if !ok {
			return out
		}
		prefix, value, ok := strings.Cut(after, "=")
		value = strings.TrimSpace(value)
		if !ok || len(value) < 2 {
			return out
		}
		uri, tail, ok := strings.Cut(value[1:], value[:1])
		if !ok {
			return out
		}
		out[strings.TrimSpace(prefix)], s = markup.Canonical(uri), tail
	}
}

type xpathTooLong struct{}

// find evaluates an XPath 1.0 expression over a document.
func find(x *xpath.Document, expr string, prefixes map[string]string) (refs []xpath.Ref, status BindingStatus) {
	steps := 0
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(xpathTooLong); !ok {
				panic(r)
			}
			refs, status = nil, BindingUnsupportedPath
		}
	}()
	refs, err := x.Find(expr, prefixes, func(n int) {
		if steps += n; steps > maxBindingSteps {
			panic(xpathTooLong{})
		}
	})
	switch {
	case err == xpath.ErrType:
		return nil, BindingUnsupportedPath
	case err != nil:
		return nil, BindingInvalid
	case len(refs) == 0:
		return nil, BindingNoMatch
	}
	return refs, BindingResolved
}

// EvaluateXPath evaluates an XPath 1.0 expression, as bindings do, over the XML
// document data, with prefixes naming namespaces. The value is that of the
// first node selected.
func EvaluateXPath(data []byte, expr string, prefixes map[string]string) (string, BindingStatus) {
	x, err := xpath.Parse(data)
	if err != nil {
		return "", BindingInvalid
	}
	if prefixes == nil {
		prefixes = map[string]string{}
	}
	refs, status := find(x, expr, prefixes)
	if status != BindingResolved {
		return "", status
	}
	return refs[0].Value, status
}

// bindings resolves the bindings of one operation, reading each data part once.
type bindings struct {
	d      *Document
	stores []DataStore
	read   map[*opc.Part]*xpath.Document
}

func (d *Document) bindings() *bindings {
	return &bindings{d: d, stores: d.DataStores(), read: map[*opc.Part]*xpath.Document{}}
}

// parts returns the parts a binding may lead into: the one it names, or every
// one where it names none (ECMA-376 Part 1, 17.5.2.6).
func (b *bindings) parts(id string) []*opc.Part {
	var out []*opc.Part
	for _, s := range b.stores {
		if id == "" || strings.EqualFold(s.ItemID, id) {
			out = append(out, s.Part)
		}
	}
	return out
}

// selected is a node a binding leads to.
type selected struct {
	part *opc.Part
	refs []xpath.Ref
}

func (b *bindings) evaluate(x Binding) (selected, BindingStatus) {
	parts := b.parts(x.StoreItemID)
	if len(parts) == 0 {
		return selected{}, BindingStoreNotFound
	}
	var prefixes map[string]string
	if x.PrefixMappings != "" {
		prefixes = prefixMappings(x.PrefixMappings)
	}
	for _, p := range parts {
		tree := b.read[p]
		if tree == nil {
			root := b.d.root(p, "")
			if root.IsZero() {
				continue
			}
			tree = xpath.FromNode(root)
			b.read[p] = tree
		}
		refs, status := find(tree, x.XPath, prefixes)
		switch status {
		case BindingResolved:
			return selected{p, refs}, status
		case BindingNoMatch:
		default:
			return selected{}, status
		}
	}
	return selected{}, BindingNoMatch
}

// coreField returns the core property a binding leads to.
func coreField(b Binding) (docprops.Field, bool) {
	if !strings.EqualFold(b.StoreItemID, coreStore) {
		return 0, false
	}
	step := b.XPath[strings.LastIndexByte(b.XPath, '/')+1:]
	step, _, _ = strings.Cut(step, "[")
	if _, local, ok := strings.Cut(step, ":"); ok {
		step = local
	}
	for f := docprops.Title; f <= docprops.LastPrinted; f++ {
		if f.String() == step {
			return f, true
		}
	}
	return 0, false
}

func (b *bindings) value(x Binding) (string, BindingStatus) {
	if f, core := coreField(x); core {
		props, err := b.d.Properties()
		if err != nil {
			return "", BindingStoreNotFound
		}
		if v, ok := props.Get(f); ok {
			return v, BindingResolved
		}
		return "", BindingNoMatch
	}
	at, status := b.evaluate(x)
	if status != BindingResolved {
		return "", status
	}
	return at.refs[0].Value, status
}

// EvaluateBinding returns what the data the control is bound to holds, and what
// its path, which is XPath 1.0, led to. It changes nothing. A control that is
// not bound reports [BindingInvalid].
func (c *ContentControl) EvaluateBinding() (string, BindingStatus) {
	x, ok := c.Binding()
	if !ok {
		return "", BindingInvalid
	}
	return c.d.bindings().value(x)
}

// BoundValue returns what the data the control is bound to holds. It reports
// false for a control that is not bound, or whose binding leads nowhere.
func (c *ContentControl) BoundValue() (string, bool) {
	v, status := c.EvaluateBinding()
	return v, status == BindingResolved
}

// pathStep is a step of the paths data is written along: a child element,
// possibly by position, or at the end an attribute.
type pathStep struct {
	name      markup.Name
	index     int // from 1; 0 where none is written
	attribute bool
}

// pathSteps reads a path of child steps with positions, ending in an element or
// an attribute. Data cannot be written along any other. Without mappings, the
// prefixes are those declared on root.
func pathSteps(b Binding, root markup.Node) ([]pathStep, bool) {
	spaces := prefixMappings(b.PrefixMappings)
	var out []pathStep
	parts := strings.Split(strings.TrimPrefix(b.XPath, "/"), "/")
	for i, text := range parts {
		var s pathStep
		if rest, ok := strings.CutPrefix(text, "@"); ok {
			if i == 0 || i != len(parts)-1 {
				return nil, false
			}
			s.attribute, text = true, rest
		} else if base, pred, ok := strings.Cut(text, "["); ok {
			n, err := strconv.Atoi(strings.TrimSuffix(pred, "]"))
			if err != nil || n < 1 || n > 1_000_000 || !strings.HasSuffix(pred, "]") {
				return nil, false
			}
			text, s.index = base, n
		}
		prefix, local, ok := strings.Cut(text, ":")
		if !ok {
			prefix, local = "", text
		} else if space, known := spaces[prefix]; known {
			s.name.Space = space
		} else if space, known := root.LookupNamespace(prefix); known && b.PrefixMappings == "" {
			s.name.Space = markup.Canonical(space)
		} else {
			return nil, false
		}
		if local == "" || strings.ContainsAny(local, " ()*.:=<>'\"|$,+&;{}?#!%^`~\\@") || local[0] == '-' || local[0] >= '0' && local[0] <= '9' {
			return nil, false
		}
		s.name.Local = local
		out = append(out, s)
	}
	return out, len(out) > 0
}

// nodes returns the elements the steps lead to; a last step without a position
// takes all of that name.
func nodes(root markup.Node, steps []pathStep) []markup.Node {
	if root.IsZero() || len(steps) == 0 || root.Name() != steps[0].name || steps[0].index > 1 {
		return nil
	}
	at := root
	for i, s := range steps[1:] {
		index := max(s.index, 1)
		var all []markup.Node
		found := markup.Node{}
		for c := range at.Elements() {
			if c.Name() != s.name {
				continue
			}
			all = append(all, c)
			if index--; index == 0 {
				found = c
				if s.index != 0 || i < len(steps)-2 {
					break
				}
			}
		}
		if i == len(steps)-2 && s.index == 0 {
			return all
		}
		if found.IsZero() {
			return nil
		}
		at = found
	}
	return []markup.Node{at}
}

// maxCreated bounds the elements one write adds to reach its node.
const maxCreated = 10_000

// write puts value where the steps lead, making the elements and the attribute
// that are not there. It reports false where the path does not start at the
// document element.
func write(root markup.Node, steps []pathStep, value string) (bool, error) {
	if root.Name() != steps[0].name || steps[0].index > 1 {
		return false, nil
	}
	at := root
	created := 0
	for _, s := range steps[1:] {
		if s.attribute {
			return true, setData(at, s.name, value)
		}
		index := max(s.index, 1)
		var found markup.Node
		for c := range at.Elements() {
			if c.Name() == s.name {
				if index--; index == 0 {
					found = c
					break
				}
			}
		}
		for ; index > 0; index-- {
			if created++; created > maxCreated {
				return false, &diag.LimitError{Limit: "MaxBoundElements", Max: maxCreated}
			}
			var err error
			if found, err = appendElement(at, s.name); err != nil {
				return false, err
			}
		}
		at = found
	}
	if !at.FirstElement().IsZero() || at.Text() == value {
		return true, nil
	}
	return true, at.SetText(value)
}

func setData(n markup.Node, name markup.Name, value string) error {
	if old, ok := n.Attr(name.Space, name.Local); ok && old == value {
		return nil
	}
	return n.SetAttr(name.Space, name.Local, value)
}

// appendElement adds an empty child element of the given name.
func appendElement(parent markup.Node, name markup.Name) (markup.Node, error) {
	q, declare := name.Local, ""
	if name.Space == "" {
		if space, _ := parent.LookupNamespace(""); space != "" {
			declare = ` xmlns=""`
		}
	} else if prefix, ok := parent.LookupPrefix(name.Space); ok {
		if prefix != "" {
			q = prefix + ":" + q
		}
	} else {
		q = "ns:" + q
		declare = ` xmlns:ns="` + markup.Escape(name.Space) + `"`
	}
	return parent.AppendXML("<" + q + declare + "/>")
}

// stored returns a value as it is written to data: a check box keeps the
// spelling the data had.
func stored(c *ContentControl, old, value string) string {
	if c.Type() != CheckBoxControl {
		return value
	}
	on := truthy(value)
	switch strings.ToLower(old) {
	case "true", "false":
		return strconv.FormatBool(on)
	}
	if on {
		return "1"
	}
	return "0"
}

func truthy(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "on":
		return true
	}
	return false
}

// push writes a value to the data of a bound control, where its node is there.
func (c *ContentControl) push(value string) error {
	return c.d.bindings().push(c, value, false)
}

func (b *bindings) push(c *ContentControl, value string, create bool) error {
	x, ok := c.Binding()
	if !ok {
		return nil
	}
	if f, core := coreField(x); core {
		props, err := b.d.Properties()
		if err != nil {
			return err
		}
		if old, _ := props.Get(f); old == value {
			return nil
		}
		return props.Set(f, value)
	}
	at, status := b.evaluate(x)
	if status == BindingResolved {
		ref := at.refs[0]
		n := ref.Node
		if n.IsZero() {
			return nil
		}
		value = stored(c, ref.Value, value)
		if value == ref.Value {
			return nil
		}
		delete(b.read, at.part)
		if ref.Attr.Local != "" {
			return n.SetAttr(ref.Attr.Space, ref.Attr.Local, value)
		}
		if !n.FirstElement().IsZero() {
			return nil
		}
		return n.SetText(value)
	}
	if !create || status != BindingNoMatch {
		return nil
	}
	for _, p := range b.parts(x.StoreItemID) {
		root := b.d.root(p, "")
		steps, ok := pathSteps(x, root)
		if !ok || root.IsZero() {
			continue
		}
		delete(b.read, p)
		if done, err := write(root, steps, stored(c, "", value)); done || err != nil {
			return err
		}
	}
	return nil
}

// picturePart returns the image a picture control shows, and the element that
// refers to it.
func (c *ContentControl) picturePart() (*opc.Part, markup.Node) {
	for n := range c.content().Descendants() {
		if n.Kind() != markup.ElementNode || !n.Is(nsA, "blip") {
			continue
		}
		rels, err := c.story.part.Relationships()
		if err != nil {
			break
		}
		id, _ := n.Attr(nsR, "embed")
		if r, ok := rels.ByID(id); ok {
			return rels.Part(r), n
		}
		return nil, n
	}
	return nil, markup.Node{}
}

// shown returns the value the content of the control stands for.
func (c *ContentControl) shown() string {
	switch c.Type() {
	case CheckBoxControl:
		on, _ := c.Checked()
		return strconv.FormatBool(on)
	case DateControl:
		if t, ok := c.Date(); ok {
			switch v, _ := childVal(c.prChild("date"), "storeMappedDataAs"); v {
			case "date":
				return t.Format("2006-01-02")
			case "text":
				return c.Text()
			}
			v, _ := attr(c.prChild("date"), "fullDate")
			return v
		}
	case DropDownControl, ComboBoxControl:
		text := c.Text()
		items := c.Items()
		if i := slices.IndexFunc(items, func(it ListItem) bool { return it.Display == text }); i >= 0 {
			return items[i].Value
		}
	case PictureControl:
		if p, _ := c.picturePart(); p != nil {
			if data, err := p.Data(); err == nil {
				return base64.StdEncoding.EncodeToString(data)
			}
		}
		return ""
	}
	return c.Text()
}

// UpdateBoundData writes what every bound control shows into its data, making
// the nodes that are not there. Controls showing a placeholder write nothing.
func (d *Document) UpdateBoundData() error {
	controls, err := d.ContentControls()
	if err != nil {
		return err
	}
	b := d.bindings()
	for _, c := range controls {
		switch c.Type() {
		case GroupControl, RepeatingSectionControl, RepeatingSectionItemControl:
			continue
		}
		if _, ok := c.Binding(); !ok || c.ShowingPlaceholder() || c.Level() == RowControl {
			continue
		}
		value := c.shown()
		if c.Type() == PictureControl && value == "" {
			continue
		}
		if err := b.push(c, value, true); err != nil {
			return err
		}
	}
	return nil
}

// errValueNotListed reports a value a drop-down list does not offer, and
// errCannotShow a control with nothing to show a value in.
var (
	errValueNotListed = invalid("binding.value-not-in-list", "the list has no such item")
	errCannotShow     = invalid("binding.unsupported-control", "the control cannot show the value")
)

// display shows a value of the data in the content of a control and returns it
// as the data is to hold it.
func (c *ContentControl) display(value string) (string, error) {
	switch c.Type() {
	case CheckBoxControl:
		return value, c.showChecked(truthy(value))
	case DateControl:
		t, ok := parseW3CDate(value)
		if !ok {
			return value, c.show(value)
		}
		if err := c.showDate(t); err != nil {
			return value, err
		}
		switch v, _ := childVal(c.prChild("date"), "storeMappedDataAs"); v {
		case "date":
			return t.UTC().Format("2006-01-02"), nil
		case "text":
			return c.Text(), nil
		}
		return t.UTC().Format(dateLayout), nil
	case DropDownControl, ComboBoxControl:
		items := c.Items()
		i := slices.IndexFunc(items, func(it ListItem) bool { return it.Value == value })
		if i < 0 {
			i = slices.IndexFunc(items, func(it ListItem) bool { return it.Display == value })
		}
		if i < 0 {
			if c.Type() == DropDownControl {
				return value, errValueNotListed
			}
			if err := c.show(value); err != nil {
				return value, err
			}
			return value, setW(c.list(), "lastValue", value)
		}
		if err := c.show(items[i].Display); err != nil {
			return value, err
		}
		return items[i].Value, setW(c.list(), "lastValue", items[i].Value)
	case PictureControl:
		return value, c.showPicture(value)
	}
	return value, c.show(value)
}

// showPicture replaces the image of a picture control with one given in base64,
// in the same box.
func (c *ContentControl) showPicture(value string) error {
	data, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(value), ""))
	if err != nil {
		return errCannotShow
	}
	info, ok := imagehead.Read(data)
	old, blip := c.picturePart()
	if !ok || blip.IsZero() {
		return errCannotShow
	}
	if old != nil {
		if have, err := old.Data(); err == nil && string(have) == string(data) {
			return c.stopPlaceholder()
		}
	}
	var name string
	for i := 1; ; i++ {
		name = "/word/media/bound" + itoa(i) + "." + info.Ext
		if d := c.d.pkg.Part(name); d == nil {
			break
		}
	}
	part, err := c.d.pkg.Add(name, info.ContentType, data)
	if err != nil {
		return err
	}
	rels, err := c.story.part.Relationships()
	if err != nil {
		return err
	}
	if err := blip.SetAttr(nsR, "embed", rels.Add(relBase+"image", part).ID); err != nil {
		return err
	}
	return c.stopPlaceholder()
}

// RefreshControls shows in every bound control what its data holds, and gives a
// bound repeating section as many items as the data has. Controls whose binding
// leads nowhere, and groups, are left as they are.
func (d *Document) RefreshControls() error {
	if _, err := d.expandSections(nil); err != nil {
		return err
	}
	controls, err := d.ContentControls()
	if err != nil {
		return err
	}
	b := d.bindings()
	for _, c := range controls {
		switch c.Type() {
		case GroupControl, RepeatingSectionControl, RepeatingSectionItemControl:
			continue
		}
		x, ok := c.Binding()
		if !ok || c.Level() == RowControl {
			continue
		}
		value, status := b.value(x)
		if status != BindingResolved || value == c.shown() && !c.ShowingPlaceholder() {
			continue
		}
		if _, err := c.display(value); err != nil && err != errValueNotListed && err != errCannotShow {
			return err
		}
	}
	return nil
}

// Data is data read from an XML document by [XML]. It is the same type as the
// XML data of template filling and mail merge, so one value serves all three.
type Data = databind.XMLData

// XML reads data for [Document.BindControls] from an XML document, which has no
// document type definition.
func XML(data []byte) (Data, error) { return databind.XML(data) }
