package document

import (
	"crypto/sha256"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/internal/wordfield"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// ControlType is the kind of a content control.
type ControlType uint8

// The kinds of content control.
const (
	RichTextControl ControlType = iota + 1
	PlainTextControl
	PictureControl
	DateControl
	DropDownControl
	ComboBoxControl
	CheckBoxControl
	GroupControl
	CitationControl
	BibliographyControl
	EquationControl
	BuildingBlockGalleryControl
	BuildingBlockListControl
	RepeatingSectionControl
	RepeatingSectionItemControl
)

// controlTypes are the names of the kinds, and the elements of w:sdtPr that
// state them.
var controlTypes = [...]struct{ name, element string }{
	RichTextControl: {"richText", "richText"}, PlainTextControl: {"plainText", "text"},
	PictureControl: {"picture", "picture"}, DateControl: {"date", "date"},
	DropDownControl: {"dropDown", "dropDownList"}, ComboBoxControl: {"comboBox", "comboBox"},
	CheckBoxControl: {"checkbox", "checkbox"}, GroupControl: {"group", "group"},
	CitationControl: {"citation", "citation"}, BibliographyControl: {"bibliography", "bibliography"},
	EquationControl: {"equation", "equation"}, BuildingBlockGalleryControl: {"buildingBlockGallery", "docPartObj"},
	BuildingBlockListControl: {"buildingBlockList", "docPartList"}, RepeatingSectionControl: {"repeatingSection", "repeatingSection"},
	RepeatingSectionItemControl: {"repeatingSectionItem", "repeatingSectionItem"},
}

// String returns a name such as "richText", "dropDown" or "checkbox".
func (t ControlType) String() string {
	if int(t) < len(controlTypes) {
		return controlTypes[t].name
	}
	return ""
}

// ControlLevel says what a content control wraps.
type ControlLevel uint8

// The levels.
const (
	BlockControl  ControlLevel = iota + 1 // paragraphs and tables
	InlineControl                         // runs
	RowControl                            // table rows
	CellControl                           // table cells
)

// String returns "block", "inline", "row" or "cell".
func (l ControlLevel) String() string {
	return [...]string{"", "block", "inline", "row", "cell"}[min(l, CellControl)]
}

// ListItem is a choice of a drop-down list or combo box.
type ListItem struct{ Display, Value string }

// Binding ties a content control to a value of a data part (ECMA-376 Part 1,
// 17.5.2.6).
type Binding struct {
	// XPath leads to the value: child steps with positions, ending in an
	// element or an attribute, as in /ns0:order[1]/ns0:item[2]/@id.
	XPath string
	// StoreItemID names the data part.
	StoreItemID string
	// PrefixMappings declares the prefixes of XPath, as in
	// xmlns:ns0='urn:example'.
	PrefixMappings string
}

// ContentControl is a content control (w:sdt, ECMA-376 Part 1, 17.5.2).
type ContentControl struct {
	d     *Document
	story *Story
	node  markup.Node
}

// ContentControls returns the content controls of the document, story by story
// in reading order, outer controls before those inside them.
func (d *Document) ContentControls() ([]*ContentControl, error) {
	stories, err := d.Stories()
	if err != nil {
		return nil, err
	}
	var out []*ContentControl
	for _, s := range stories {
		for e := range storyElements(s.node) {
			if !e.leave && isW(e.node, "sdt") {
				out = append(out, &ContentControl{d, s, e.node})
			}
		}
	}
	return out, nil
}

// Node returns the w:sdt element.
func (c *ContentControl) Node() markup.Node { return c.node }

// Story returns the story that holds the control.
func (c *ContentControl) Story() *Story { return c.story }

// Parent returns the control this one stands in.
func (c *ContentControl) Parent() (*ContentControl, bool) {
	for n := c.node.Parent(); !n.IsZero() && n != c.story.node; n = n.Parent() {
		if isW(n, "sdt") {
			return &ContentControl{c.d, c.story, n}, true
		}
	}
	return nil, false
}

func (c *ContentControl) pr() markup.Node      { return c.node.Child(nsW, "sdtPr") }
func (c *ContentControl) content() markup.Node { return c.node.Child(nsW, "sdtContent") }

// prChild returns a property of the control by local name, whatever its
// namespace: the newer kinds are stated in Word's extension namespaces.
func (c *ContentControl) prChild(local string) markup.Node {
	for n := range kids(c.pr()) {
		if n.LocalName() == local {
			return n
		}
	}
	return markup.Node{}
}

// anyAttr returns the attribute with the local name, whatever its namespace.
func anyAttr(n markup.Node, local string) (string, bool) {
	for a := range n.Attrs() {
		if a.Name.Local == local && a.Name.Space != markup.XMLNSNamespace {
			return a.Value, true
		}
	}
	return "", false
}

// Type returns the kind of the control; a control that states none holds rich
// text.
func (c *ContentControl) Type() ControlType {
	found := RichTextControl
	for n := range kids(c.pr()) {
		for t := RichTextControl; t <= RepeatingSectionItemControl; t++ {
			if controlTypes[t].element == n.LocalName() {
				if t >= RepeatingSectionControl {
					return t
				}
				found = t
			}
		}
	}
	return found
}

// Level returns what the control wraps.
func (c *ContentControl) Level() ControlLevel {
	parent := c.node.Parent()
	for isW(parent, "sdtContent") || isW(parent, "sdt") || isW(parent, "customXml") {
		parent = parent.Parent()
	}
	switch wName(parent) {
	case "tbl":
		return RowControl
	case "tr":
		return CellControl
	}
	for n := range kids(c.content()) {
		if isW(n, "p") || isW(n, "tbl") {
			return BlockControl
		}
	}
	switch wName(parent) {
	case "p", "r", "hyperlink", "smartTag", "fldSimple", "ins", "moveTo", "dir", "bdo":
		return InlineControl
	}
	return BlockControl
}

// ID returns the number that identifies the control, 0 if it has none.
func (c *ContentControl) ID() int {
	id, _ := childInt(c.pr(), "id")
	return id
}

// Tag returns the tag a program finds the control by.
func (c *ContentControl) Tag() string {
	v, _ := childVal(c.pr(), "tag")
	return v
}

// Alias returns the title of the control.
func (c *ContentControl) Alias() string {
	v, _ := childVal(c.pr(), "alias")
	return v
}

// Lock returns "unlocked", "sdtLocked" (the control cannot be deleted),
// "contentLocked" (its content cannot be edited) or "sdtContentLocked". The
// lock binds the user of an application; this package edits locked controls.
func (c *ContentControl) Lock() string {
	if v, ok := childVal(c.pr(), "lock"); ok {
		return v
	}
	return "unlocked"
}

// ShowingPlaceholder reports a control that shows its prompt and holds no
// value.
func (c *ContentControl) ShowingPlaceholder() bool { return onChild(c.pr(), "showingPlcHdr") }

// Text returns the text the control holds.
func (c *ContentControl) Text() string {
	switch c.Level() {
	case InlineControl:
		var b strings.Builder
		for e := range storyElements(c.content()) {
			if !e.leave && isW(e.node, "r") {
				for it := range (Run{node: e.node}).Items() {
					it.writeText(&b)
				}
			}
		}
		return b.String()
	case RowControl:
		var rows []string
		for n := range kids(c.content()) {
			if isW(n, "tr") {
				var cells []string
				for _, tc := range cellNodes(n) {
					cells = append(cells, container{c.d, c.story.part, tc}.Text())
				}
				rows = append(rows, strings.Join(cells, "\t"))
			}
		}
		return strings.Join(rows, "\n")
	}
	return container{c.d, c.story.part, c.content()}.Text()
}

// Checked returns the state of a check box.
func (c *ContentControl) Checked() (checked, ok bool) {
	box := c.prChild("checkbox")
	if box.IsZero() {
		return false, false
	}
	for n := range box.Elements() {
		if n.LocalName() == "checked" {
			v, has := anyAttr(n, "val")
			return !has || onOff(v), true
		}
	}
	return false, true
}

func (c *ContentControl) list() markup.Node {
	if n := c.prChild("dropDownList"); !n.IsZero() {
		return n
	}
	return c.prChild("comboBox")
}

// Items returns the choices of a drop-down list or combo box. A choice that
// states only one of its two texts has it for both.
func (c *ContentControl) Items() []ListItem {
	var out []ListItem
	for n := range kids(c.list()) {
		if !isW(n, "listItem") {
			continue
		}
		display, d := attr(n, "displayText")
		value, v := attr(n, "value")
		if !d {
			display = value
		}
		if !v {
			value = display
		}
		out = append(out, ListItem{display, value})
	}
	return out
}

// Date returns the date of a date control that has one.
func (c *ContentControl) Date() (time.Time, bool) {
	v, ok := attr(c.prChild("date"), "fullDate")
	if !ok {
		return time.Time{}, false
	}
	return parseW3CDate(v)
}

func parseW3CDate(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// DateFormat returns the picture a date control shows its date with, such as
// "d/M/yyyy".
func (c *ContentControl) DateFormat() string {
	v, _ := childVal(c.prChild("date"), "dateFormat")
	return v
}

// Binding returns what ties the control to data.
func (c *ContentControl) Binding() (Binding, bool) {
	n := c.prChild("dataBinding")
	if n.IsZero() {
		return Binding{}, false
	}
	get := func(name string) string {
		v, _ := anyAttr(n, name)
		return v
	}
	return Binding{XPath: get("xpath"), StoreItemID: get("storeItemID"), PrefixMappings: get("prefixMappings")}, true
}

// SetTag sets the tag; "" removes it.
func (c *ContentControl) SetTag(tag string) error { return c.setProperty("tag", tag) }

// SetAlias sets the title; "" removes it.
func (c *ContentControl) SetAlias(alias string) error { return c.setProperty("alias", alias) }

// SetLock sets the lock, one of the values [ContentControl.Lock] returns.
func (c *ContentControl) SetLock(lock string) error {
	switch lock {
	case "unlocked", "":
		return c.setProperty("lock", "")
	case "sdtLocked", "contentLocked", "sdtContentLocked":
		return c.setProperty("lock", lock)
	}
	return invalid("docx.lock", "no such lock: "+lock)
}

var sdtPrOrder = order("rPr alias tag id lock placeholder temporary showingPlcHdr dataBinding label tabIndex")

func (c *ContentControl) ensurePr() (markup.Node, error) {
	return ensureFirst(c.node, "sdtPr")
}

func (c *ContentControl) setProperty(local, value string) error {
	pr, err := c.ensurePr()
	if err != nil {
		return err
	}
	fragment := ""
	if value != "" {
		fragment = writer(pr).el(local, "", "val", value)
	}
	return replaceChild(pr, sdtPrOrder, local, fragment)
}

// MultiLine reports a plain text control that accepts line breaks.
func (c *ContentControl) MultiLine() bool {
	v, ok := anyAttr(c.prChild("text"), "multiLine")
	return ok && onOff(v)
}

// SetMultiLine says whether a plain text control accepts line breaks. It fails
// with [diag.ErrInvalid] for a control of another kind.
func (c *ContentControl) SetMultiLine(on bool) error {
	n := c.prChild("text")
	if n.IsZero() || c.Type() != PlainTextControl {
		return invalid("docx.control", "only a plain text control has lines")
	}
	if !on {
		n.RemoveAttr(nsW, "multiLine")
		return nil
	}
	return setW(n, "multiLine", "1")
}

// Temporary reports a control that goes away, leaving its content, when the
// content is first edited.
func (c *ContentControl) Temporary() bool { return onChild(c.pr(), "temporary") }

// SetTemporary says whether the control goes away when its content is first
// edited.
func (c *ContentControl) SetTemporary(on bool) error {
	pr, err := c.ensurePr()
	if err != nil {
		return err
	}
	fragment := ""
	if on {
		fragment = writer(pr).el("temporary", "")
	}
	return replaceChild(pr, sdtPrOrder, "temporary", fragment)
}

// PlaceholderDocPart returns the name of the glossary entry shown while the
// control is empty, "" if it names none.
func (c *ContentControl) PlaceholderDocPart() string {
	v, _ := childVal(c.pr().Child(nsW, "placeholder"), "docPart")
	return v
}

// SetPlaceholderDocPart names the glossary entry to show while the control is
// empty; "" removes the name. The entry itself is not made.
func (c *ContentControl) SetPlaceholderDocPart(name string) error {
	pr, err := c.ensurePr()
	if err != nil {
		return err
	}
	fragment := ""
	if name != "" {
		w := writer(pr)
		fragment = w.el("placeholder", w.el("docPart", "", "val", name))
	}
	return replaceChild(pr, sdtPrOrder, "placeholder", fragment)
}

// Gallery returns the building block gallery and category a building block
// control offers, such as "Quick Parts" and "General"; either may be "". ok is
// false for a control of another kind.
func (c *ContentControl) Gallery() (gallery, category string, ok bool) {
	n := c.prChild("docPartObj")
	if n.IsZero() {
		n = c.prChild("docPartList")
	}
	if n.IsZero() {
		return "", "", false
	}
	gallery, _ = childVal(n, "docPartGallery")
	category, _ = childVal(n, "docPartCategory")
	return gallery, category, true
}

// LastValue returns the value of the item a drop-down list or combo box last
// recorded, and whether it records one.
func (c *ContentControl) LastValue() (string, bool) {
	for _, local := range []string{"dropDownList", "comboBox"} {
		if v, ok := anyAttr(c.prChild(local), "lastValue"); ok {
			return v, true
		}
	}
	return "", false
}

// SetBinding ties the control to a value of a data part, replacing any binding.
// The content is not changed; see [Document.RefreshControls].
func (c *ContentControl) SetBinding(b Binding) error {
	if b.XPath == "" {
		return c.RemoveBinding()
	}
	pr, err := c.ensurePr()
	if err != nil {
		return err
	}
	t := writer(pr)
	a := []string{"xpath", b.XPath, "storeItemID", b.StoreItemID}
	if b.PrefixMappings != "" {
		a = append([]string{"prefixMappings", b.PrefixMappings}, a...)
	}
	return replaceChild(pr, sdtPrOrder, "dataBinding", t.el("dataBinding", "", a...))
}

// RemoveBinding unties the control from its data; its content stays.
func (c *ContentControl) RemoveBinding() error {
	if n := c.prChild("dataBinding"); !n.IsZero() {
		return n.Remove()
	}
	return nil
}

// SetText replaces the content of the control with text, keeping the
// formatting, and writes it to the bound data, if the control is bound. The
// control no longer shows its placeholder. Line feeds separate paragraphs in a
// block control and break lines elsewhere. It fails with [diag.ErrInvalid] for
// a control around table rows, and for text in a picture control.
func (c *ContentControl) SetText(text string) error {
	if text != "" && c.Type() == PictureControl {
		return errPictureText
	}
	if err := c.show(text); err != nil {
		return err
	}
	return c.push(text)
}

// firstRunProperties returns the formatting new content of the control takes:
// that of its first run, or what w:sdtPr asks for where the content is the
// placeholder.
func (c *ContentControl) firstRunProperties() string {
	if c.ShowingPlaceholder() {
		if x := c.pr().Child(nsW, "rPr"); !x.IsZero() {
			return string(x.XML())
		}
		return ""
	}
	for n := range c.content().Descendants() {
		if isW(n, "r") {
			return rPrXML(n)
		}
	}
	return ""
}

func (c *ContentControl) stopPlaceholder() error {
	if n := c.pr().Child(nsW, "showingPlcHdr"); !n.IsZero() {
		return n.Remove()
	}
	return nil
}

// show puts text in the content without touching the data.
func (c *ContentControl) show(text string) error {
	content := c.content()
	if content.IsZero() {
		n, err := c.node.AppendXML(writer(c.node).el("sdtContent", ""))
		if err != nil {
			return err
		}
		content = n
	}
	t := writer(c.node)
	rPr := c.firstRunProperties()
	level := c.Level()
	switch level {
	case RowControl:
		return invalid("docx.control", "a control around rows holds no single text")
	case CellControl:
		for n := range kids(content) {
			if isW(n, "tc") {
				if err := (Cell{container: container{c.d, c.story.part, n}}).SetText(text); err != nil {
					return err
				}
				return c.stopPlaceholder()
			}
		}
		return invalid("docx.control", "the control holds no cell")
	}
	pPr := ""
	if level == BlockControl {
		for p := range (container{c.d, c.story.part, content}).Paragraphs() {
			if x := p.pPr(); !x.IsZero() {
				pPr = t.el("pPr", xmlWithout(x, "sectPr", "pPrChange"))
			}
			break
		}
	}
	var old []markup.Node
	for n := range content.Elements() {
		old = append(old, n)
	}
	var fragment strings.Builder
	run := func(s string) string {
		if s == "" {
			return ""
		}
		return t.el("r", rPr+t.runContent(s, "t"))
	}
	if level == BlockControl {
		for _, line := range strings.Split(text, "\n") {
			fragment.WriteString(t.el("p", pPr+run(line)))
		}
	} else {
		fragment.WriteString(run(text))
	}
	if fragment.Len() > 0 {
		if _, err := content.AppendXML(fragment.String()); err != nil {
			return err
		}
	}
	if err := c.d.release(c.story.part, old); err != nil {
		return err
	}
	for _, n := range old {
		if err := n.Remove(); err != nil {
			return err
		}
	}
	return c.stopPlaceholder()
}

// Select chooses the i-th item of a drop-down list or combo box, counting from
// zero, and writes its value to the bound data.
func (c *ContentControl) Select(i int) error {
	items := c.Items()
	if i < 0 || i >= len(items) {
		return invalid("docx.control-item", "the control has no item "+itoa(i))
	}
	if err := c.show(items[i].Display); err != nil {
		return err
	}
	if err := setW(c.list(), "lastValue", items[i].Value); err != nil {
		return err
	}
	return c.push(items[i].Value)
}

// SetChecked checks or clears a check box, showing the symbol the control asks
// for, and writes the state to the bound data as "true" or "false".
func (c *ContentControl) SetChecked(on bool) error {
	if err := c.showChecked(on); err != nil {
		return err
	}
	return c.push(strconv.FormatBool(on))
}

func (c *ContentControl) showChecked(on bool) error {
	box := c.prChild("checkbox")
	if box.IsZero() {
		return invalid("docx.control", "the control is not a check box")
	}
	state, symbol := "0", rune(0x2610)
	name := "uncheckedState"
	if on {
		state, symbol, name = "1", 0x2612, "checkedState"
	}
	var checked markup.Node
	for n := range box.Elements() {
		switch n.LocalName() {
		case "checked":
			checked = n
		case name:
			if v, ok := anyAttr(n, "val"); ok {
				if r, err := strconv.ParseUint(v, 16, 21); err == nil && utf8.ValidRune(rune(r)) {
					symbol = rune(r)
				}
			}
		}
	}
	prefix := box.Prefix()
	if checked.IsZero() {
		if _, err := box.PrependXML("<" + prefix + ":checked " + prefix + `:val="` + state + `"/>`); err != nil {
			return err
		}
	} else if err := checked.SetAttr(box.Name().Space, "val", state); err != nil {
		return err
	}
	for n := range c.content().Descendants() {
		if isW(n, "r") {
			if err := (Run{node: n}).SetText(string(symbol)); err != nil {
				return err
			}
			return c.stopPlaceholder()
		}
	}
	return c.show(string(symbol))
}

// SetDate gives a date control its date, shown with the control's date format
// in English, and writes it to the bound data.
func (c *ContentControl) SetDate(t time.Time) error {
	if err := c.showDate(t); err != nil {
		return err
	}
	stored := t.UTC().Format(dateLayout)
	switch v, _ := childVal(c.prChild("date"), "storeMappedDataAs"); v {
	case "date":
		stored = t.UTC().Format("2006-01-02")
	case "text":
		stored = c.Text()
	}
	return c.push(stored)
}

func (c *ContentControl) showDate(t time.Time) error {
	date := c.prChild("date")
	if date.IsZero() {
		return invalid("docx.control", "the control is not a date")
	}
	t = t.UTC()
	format := c.DateFormat()
	if format == "" {
		format = "M/d/yyyy"
	}
	if err := setW(date, "fullDate", t.Format(dateLayout)); err != nil {
		return err
	}
	return c.show(wordfield.DatePicture(t, format))
}

// Unwrap removes the control and keeps its content.
func (c *ContentControl) Unwrap() error {
	var content []markup.Node
	for n := range c.content().Elements() {
		content = append(content, n)
	}
	for _, n := range content {
		if err := c.node.InsertBefore(n); err != nil {
			return err
		}
	}
	return c.node.Remove()
}

// Remove deletes the control with its content. A control around a cell leaves
// an empty cell, so that the table keeps its shape.
func (c *ContentControl) Remove() error {
	parent := c.node.Parent()
	if c.Level() == CellControl {
		if err := c.show(""); err != nil {
			return err
		}
		return c.Unwrap()
	}
	level := c.Level()
	if err := c.d.removeNode(c.story.part, c.node); err != nil {
		return err
	}
	if level == BlockControl && !isW(parent, "body") && child(parent, "p").IsZero() && child(parent, "tbl").IsZero() {
		_, err := parent.AppendXML(writer(parent).el("p", ""))
		return err
	}
	return nil
}

// ControlDefinition describes a content control to add.
type ControlDefinition struct {
	// Type is the kind; zero is rich text.
	Type       ControlType
	Tag, Alias string
	// Lock is one of the values [ContentControl.Lock] returns; "" is
	// unlocked.
	Lock string
	// Items are the choices of a drop-down list or combo box.
	Items []ListItem
	// DateFormat is the picture of a date control; "" is "M/d/yyyy".
	DateFormat string
	// Binding ties the control to data when its XPath is not empty.
	Binding Binding
}

// errPictureText reports text for a picture control, which holds a picture and
// nothing to read: Word repairs a document that has text in one.
var errPictureText = invalid("docx.control", "a picture control holds a picture, not text")

// errRunRepeat reports a repeating section asked for inside a paragraph, which
// Word cannot open.
var errRunRepeat = invalid("docx.control", "a repeating section goes around paragraphs, tables or rows, not inside a paragraph")

func repeats(t ControlType) bool {
	return t == RepeatingSectionControl || t == RepeatingSectionItemControl
}

// hasText reports whether a w:t below n, or n itself, holds characters.
func hasText(n markup.Node) bool {
	if isW(n, "t") {
		return n.Text() != ""
	}
	for c := range n.Elements() {
		if hasText(c) {
			return true
		}
	}
	return false
}

// wrapControl puts a control around consecutive siblings, first through last,
// or an empty control at the end of parent where first is zero.
func (d *Document) wrapControl(part *opc.Part, parent, first, last markup.Node, def ControlDefinition) (*ContentControl, error) {
	if def.Type == 0 {
		def.Type = RichTextControl
	}
	if def.Type > RepeatingSectionItemControl {
		return nil, invalid("docx.control", "no such control type")
	}
	var moved []markup.Node
	if !first.IsZero() {
		parent = first.Parent()
		for n := first; ; n = n.NextElement() {
			if n.IsZero() {
				return nil, invalid("docx.control", "the content to wrap is not a run of neighbours")
			}
			if def.Type == PictureControl && hasText(n) {
				return nil, errPictureText
			}
			moved = append(moved, n)
			if n == last {
				break
			}
		}
	}
	x, err := d.index()
	if err != nil {
		return nil, err
	}
	id := x.control
	root := parent.Document().Root()
	t := writer(parent)
	var pr strings.Builder
	if def.Alias != "" {
		pr.WriteString(t.el("alias", "", "val", def.Alias))
	}
	if def.Tag != "" {
		pr.WriteString(t.el("tag", "", "val", def.Tag))
	}
	pr.WriteString(t.el("id", "", "val", itoa(id+1)))
	if def.Lock != "" && def.Lock != "unlocked" {
		pr.WriteString(t.el("lock", "", "val", def.Lock))
	}
	items := func() string {
		var b strings.Builder
		for _, it := range def.Items {
			b.WriteString(t.el("listItem", "", "displayText", it.Display, "value", it.Value))
		}
		return b.String()
	}
	element := controlTypes[def.Type].element
	switch def.Type {
	case CheckBoxControl:
		if err := declare(root, "w14", nsW14); err != nil {
			return nil, err
		}
		p, _ := root.LookupPrefix(nsW14)
		state := func(name, val string) string {
			s := "<" + p + ":" + name + " " + p + `:val="` + val + `"`
			if name != "checked" {
				s += " " + p + `:font="MS Gothic"`
			}
			return s + "/>"
		}
		pr.WriteString("<" + p + ":checkbox>" + state("checked", "0") + state("checkedState", "2612") + state("uncheckedState", "2610") + "</" + p + ":checkbox>")
	case RepeatingSectionControl, RepeatingSectionItemControl:
		if err := declare(root, "w15", nsW15); err != nil {
			return nil, err
		}
		p, _ := root.LookupPrefix(nsW15)
		pr.WriteString("<" + p + ":" + element + "/>")
	case DateControl:
		format := def.DateFormat
		if format == "" {
			format = "M/d/yyyy"
		}
		pr.WriteString(t.el("date", t.el("dateFormat", "", "val", format)+t.el("lid", "", "val", "en-US")))
	case DropDownControl, ComboBoxControl:
		pr.WriteString(t.el(element, items()))
	default:
		pr.WriteString(t.el(element, ""))
	}
	fragment := t.el("sdt", t.el("sdtPr", pr.String())+t.el("sdtContent", ""))
	var n markup.Node
	switch {
	case !first.IsZero():
		n, err = first.InsertXMLBefore(fragment)
	case !child(parent, "sectPr").IsZero() && isW(parent, "body"):
		n, err = parent.Child(nsW, "sectPr").InsertXMLBefore(fragment)
	default:
		n, err = parent.AppendXML(fragment)
	}
	if err != nil {
		return nil, err
	}
	content := n.Child(nsW, "sdtContent")
	for _, m := range moved {
		if err := content.AppendChild(m); err != nil {
			return nil, err
		}
	}
	c := &ContentControl{d, d.storyOf(Paragraph{d, part, n}), n}
	if def.Binding.XPath != "" {
		if err := c.SetBinding(def.Binding); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// AddContentControl appends an inline control holding text to the paragraph.
// A picture control takes no text: pass "" for an empty one, or put one around
// the run [Paragraph.AddPicture] returns with [Document.WrapRuns]. A repeating
// section or item cannot be inside a paragraph.
func (p Paragraph) AddContentControl(def ControlDefinition, text string) (*ContentControl, error) {
	if def.Type == PictureControl && text != "" {
		return nil, errPictureText
	}
	if repeats(def.Type) {
		return nil, errRunRepeat
	}
	c, err := p.d.wrapControl(p.part, p.node, markup.Node{}, markup.Node{}, def)
	if err != nil || text == "" {
		return c, err
	}
	t := writer(p.node)
	_, err = c.content().AppendXML(t.el("r", t.runContent(text, "t")))
	return c, err
}

// AddContentControl appends a block control holding a paragraph of text. A
// picture control takes no text; see [Document.WrapBlocks].
func (c container) AddContentControl(def ControlDefinition, text string) (*ContentControl, error) {
	if def.Type == PictureControl && text != "" {
		return nil, errPictureText
	}
	control, err := c.d.wrapControl(c.part, c.node, markup.Node{}, markup.Node{}, def)
	if err != nil {
		return nil, err
	}
	t := writer(c.node)
	_, err = control.content().AppendXML(t.paragraph(text, ""))
	return control, err
}

// WrapRuns puts a control around the runs from first through last, which must
// have the same parent. A picture control takes only runs without text, and a
// repeating section or item cannot be put around runs.
func (d *Document) WrapRuns(def ControlDefinition, first, last Run) (*ContentControl, error) {
	if first.IsZero() || last.IsZero() || first.node.Parent() != last.node.Parent() {
		return nil, invalid("docx.control", "the runs are not neighbours")
	}
	if repeats(def.Type) {
		return nil, errRunRepeat
	}
	return d.wrapControl(first.p.part, markup.Node{}, first.node, last.node, def)
}

// WrapBlocks puts a control around the blocks from first through last, which
// must have the same parent.
func (d *Document) WrapBlocks(def ControlDefinition, first, last Block) (*ContentControl, error) {
	if first == nil || last == nil || first.Node().Parent() != last.Node().Parent() {
		return nil, invalid("docx.control", "the blocks are not neighbours")
	}
	var part *opc.Part
	switch b := first.(type) {
	case Paragraph:
		part = b.part
	case Table:
		part = b.part
	}
	return d.wrapControl(part, markup.Node{}, first.Node(), last.Node(), def)
}

// WrapContentControl puts a control around the row.
func (r Row) WrapContentControl(def ControlDefinition) (*ContentControl, error) {
	return r.t.d.wrapControl(r.t.part, markup.Node{}, r.node, r.node, def)
}

// WrapContentControl puts a control around the cell.
func (c Cell) WrapContentControl(def ControlDefinition) (*ContentControl, error) {
	return c.d.wrapControl(c.part, markup.Node{}, c.node, c.node, def)
}

// coreStore is the store item id Word gives the core properties.
// AddCustomXML adds a data part holding the XML document data and returns its
// store item id, which follows from the data and the parts already there.
func (d *Document) AddCustomXML(data []byte) (string, error) {
	if _, err := markup.Parse(data, markup.WithLimits(d.lim)); err != nil {
		return "", err
	}
	rels, err := d.main.Relationships()
	if err != nil {
		return "", err
	}
	n := 1
	for d.pkg.Part("/customXml/item"+itoa(n)+".xml") != nil || d.pkg.Part("/customXml/itemProps"+itoa(n)+".xml") != nil {
		n++
	}
	item, err := d.pkg.Add("/customXml/item"+itoa(n)+".xml", "application/xml", data)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(append([]byte(itoa(n)+":"), data...))
	const hex = "0123456789ABCDEF"
	id := []byte("{00000000-0000-4000-8000-000000000000}")
	for i, j := 1, 0; i < len(id)-1; i++ {
		if id[i] != '0' {
			continue
		}
		id[i] = hex[sum[j/2]>>(4*(j%2))&15]
		j++
	}
	const ds = "http://schemas.openxmlformats.org/officeDocument/2006/customXml"
	props, err := d.pkg.Add("/customXml/itemProps"+itoa(n)+".xml", "application/vnd.openxmlformats-officedocument.customXmlProperties+xml",
		[]byte(xmlHeader+`<ds:datastoreItem ds:itemID="`+string(id)+`" xmlns:ds="`+ds+`"><ds:schemaRefs/></ds:datastoreItem>`))
	if err != nil {
		return "", err
	}
	own, err := item.Relationships()
	if err != nil {
		return "", err
	}
	own.Add(relBase+"customXmlProps", props)
	rels.Add(relBase+"customXml", item)
	return string(id), nil
}
