package document

import (
	"strings"

	"recursiveai.org/go/onedocument/internal/wordfield"
	"recursiveai.org/go/onedocument/markup"
)

// maxFieldDepth bounds how deeply fields can nest before the inner ones stop
// being told apart.
const maxFieldDepth = 32

// Field is a field (ECMA-376 Part 1, 17.16): an instruction that the
// application evaluates, and the result it showed last. A field is either
// simple (w:fldSimple) or complex, delimited by field characters, in which case
// it can run over several paragraphs and hold other fields.
//
// A Field is a view taken by [Document.Fields]. It stays usable while it is
// edited through its own methods; after other edits, take the fields again.
type Field struct {
	d      *Document
	story  *Story
	simple markup.Node
	// The w:fldChar elements of a complex field; sep is zero where the field
	// has no result.
	begin, sep, end markup.Node
	parent          *Field
	instr, result   strings.Builder
	// nested are the fields in the code, each where its result stands in instr.
	nested []nestedField
	// inCode says that the field stands in the code of its parent rather than
	// in its result.
	inCode bool
}

type nestedField struct {
	at, n int
	f     *Field
}

// Bounds on a code that other fields add their results to.
const (
	maxNested      = 1000
	maxInstruction = 1 << 16
)

// splice returns the instruction with the results the nested fields have now,
// each kept as one argument.
func (f *Field) splice() string {
	if len(f.nested) == 0 || len(f.nested) > maxNested || f.instr.Len() > maxInstruction {
		return f.instr.String()
	}
	full, last := f.instr.String(), 0
	var b strings.Builder
	for _, h := range f.nested {
		if b.Len() > maxInstruction {
			break
		}
		b.WriteString(full[last:h.at])
		wordfield.Splice(&b, h.f.Result())
		last = h.at + h.n
	}
	b.WriteString(full[last:])
	return b.String()
}

// Fields returns every field of the document, story by story in the order of
// [Document.Stories], each story's fields in the order their codes begin. A
// field that is not closed is reported as a defect and returned without its
// end. Fields of tracked deletions are not listed.
func (d *Document) Fields() ([]*Field, error) {
	stories, err := d.Stories()
	if err != nil {
		return nil, err
	}
	var out []*Field
	for _, s := range stories {
		out = append(out, d.fields(s)...)
	}
	return out, nil
}

func (d *Document) fields(s *Story) []*Field {
	type open struct {
		f      *Field
		inCode bool
	}
	var out []*Field
	var stack []open
	begin := func(f *Field, inCode bool) {
		f.d, f.story = d, s
		if len(stack) > 0 {
			f.parent = stack[len(stack)-1].f
		}
		out = append(out, f)
		stack = append(stack, open{f, inCode})
	}
	// say adds text to the results that are being read.
	say := func(text string) {
		for i := len(stack) - 1; i >= 0 && !stack[i].inCode; i-- {
			stack[i].f.result.WriteString(text)
		}
	}
	pop := func() {
		done := stack[len(stack)-1].f
		stack = stack[:len(stack)-1]
		// A field inside another's code gives that code its result.
		if n := len(stack); n > 0 && stack[n-1].inCode {
			outer := stack[n-1].f
			outer.nested = append(outer.nested, nestedField{outer.instr.Len(), done.result.Len(), done})
			outer.instr.WriteString(done.result.String())
			done.inCode = true
		}
	}
	over := 0 // fields beyond the depth limit that are open
	for e := range storyElements(s.node) {
		n := e.node
		if e.leave {
			if isW(n, "fldSimple") && len(stack) > 0 && stack[len(stack)-1].f.simple == n {
				pop()
			}
			continue
		}
		switch wName(n) {
		case "p":
			for _, o := range stack {
				if !o.inCode && o.f.result.Len() > 0 {
					o.f.result.WriteByte('\n')
				}
			}
		case "fldSimple":
			if len(stack) < maxFieldDepth {
				f := &Field{simple: n}
				begin(f, false)
				f.instr.WriteString(attrS(n, "instr"))
			}
		case "r":
			r := Run{Paragraph{d, s.part, n.Parent()}, n}
			for it := range r.Items() {
				switch it.Kind {
				case FieldBeginItem:
					if over > 0 || len(stack) >= maxFieldDepth {
						over++
						d.once("docx.field-too-deep", s.part.Name(), "fields nest more than "+itoa(maxFieldDepth)+" deep")
						continue
					}
					begin(&Field{begin: it.node}, true)
				case FieldSeparateItem:
					if over == 0 && len(stack) > 0 {
						stack[len(stack)-1].inCode = false
						stack[len(stack)-1].f.sep = it.node
					}
				case FieldEndItem:
					if over > 0 {
						over--
						continue
					}
					if len(stack) == 0 || stack[len(stack)-1].f.begin.IsZero() {
						d.once("docx.field-unbalanced", s.part.Name(), "a field ends that did not begin")
						continue
					}
					stack[len(stack)-1].f.end = it.node
					pop()
				case FieldInstructionItem:
					if over == 0 && len(stack) > 0 && stack[len(stack)-1].inCode {
						stack[len(stack)-1].f.instr.WriteString(it.Text)
					}
				default:
					var b strings.Builder
					it.writeText(&b)
					say(b.String())
				}
			}
		}
	}
	if len(stack) > 0 {
		d.once("docx.field-unbalanced", s.part.Name(), "a field is not closed")
	}
	return out
}

// Story returns the story that holds the field.
func (f *Field) Story() *Story { return f.story }

// Parent returns the field in whose code or result this one stands, or nil.
func (f *Field) Parent() *Field { return f.parent }

// Simple reports a simple field (w:fldSimple).
func (f *Field) Simple() bool { return !f.simple.IsZero() }

// Instruction returns the field code, without the space around it. A field
// nested in the code stands in it as its own result.
func (f *Field) Instruction() string { return strings.TrimSpace(f.instr.String()) }

// Code returns the instruction taken apart; see [ParseFieldCode].
func (f *Field) Code() FieldCode { return ParseFieldCode(f.instr.String()) }

// Type returns the name of the field in upper case, such as "PAGE" or "TOC",
// and "=" for a formula.
func (f *Field) Type() string { return f.Code().Type }

// Result returns the text the field showed when the document was last saved,
// with paragraphs separated by line feeds.
func (f *Field) Result() string { return f.result.String() }

// marker returns the element that carries the field's own attributes.
func (f *Field) marker() markup.Node {
	if f.Simple() {
		return f.simple
	}
	return f.begin
}

// Locked reports a field whose result must not be updated.
func (f *Field) Locked() bool {
	v, ok := attr(f.marker(), "fldLock")
	return ok && onOff(v)
}

// Dirty reports a field whose result is marked as out of date.
func (f *Field) Dirty() bool {
	v, ok := attr(f.marker(), "dirty")
	return ok && onOff(v)
}

// SetLocked locks or unlocks the result of the field.
func (f *Field) SetLocked(on bool) error { return f.setFlag("fldLock", on) }

// SetDirty marks the result as out of date, so that the application updates it
// when it opens the document, or clears the mark.
func (f *Field) SetDirty(on bool) error { return f.setFlag("dirty", on) }

func (f *Field) setFlag(name string, on bool) error {
	if on {
		return setW(f.marker(), name, "1")
	}
	f.marker().RemoveAttr(nsW, name)
	f.marker().RemoveAttr("", name)
	return nil
}

// Start returns the place where the field begins.
func (f *Field) Start() Position {
	n := f.simple
	if !f.Simple() {
		n = f.begin
	}
	return f.d.positionOf(f.story.part, n)
}

// ResultRange returns the places where the result begins and ends. It reports
// false for a field without a result.
func (f *Field) ResultRange() (from, to Position, ok bool) {
	part := f.story.part
	if f.Simple() {
		from = f.d.positionOf(part, f.simple)
		to = from
		for e := range storyElements(f.simple) {
			if !e.leave && isW(e.node, "r") {
				for it := range (Run{from.Paragraph, e.node}).Items() {
					to.Offset += it.Len()
				}
			}
		}
		return from, to, !from.Paragraph.IsZero()
	}
	if f.sep.IsZero() || f.end.IsZero() {
		return Position{}, Position{}, false
	}
	return f.d.positionOf(part, f.sep), f.d.positionOf(part, f.end), true
}

// between returns the content of the runs that lies after the element a and
// before the element b, in reading order.
func between(root, a, b markup.Node) []markup.Node {
	var out []markup.Node
	inside := false
	for e := range storyElements(root) {
		switch {
		case e.leave || !isW(e.node.Parent(), "r"):
		case e.node == a:
			inside = true
		case e.node == b:
			return out
		case inside:
			out = append(out, e.node)
		}
	}
	return out
}

// bare reports an element that holds nothing but its properties.
func bare(n markup.Node) bool {
	for c := range n.Elements() {
		switch wName(c) {
		case "rPr", "sdtPr", "sdtEndPr":
		default:
			return false
		}
	}
	return true
}

// dropItems removes pieces of run content, and the runs and links that are
// left holding nothing.
func dropItems(nodes []markup.Node) error {
	for _, n := range nodes {
		parent := n.Parent()
		if err := n.Remove(); err != nil {
			return err
		}
		for isW(parent, "r") || isW(parent, "hyperlink") || isW(parent, "fldSimple") {
			up := parent.Parent()
			if !bare(parent) {
				break
			}
			if err := parent.Remove(); err != nil {
				return err
			}
			parent = up
		}
	}
	return nil
}

// runAfter makes the element the last of its run, moving what follows it to a
// second run with the same formatting.
func runAfter(n markup.Node) error {
	var rest []markup.Node
	for c := n.NextElement(); !c.IsZero(); c = c.NextElement() {
		rest = append(rest, c)
	}
	if len(rest) == 0 {
		return nil
	}
	run := n.Parent()
	rPr := ""
	if x := run.Child(nsW, "rPr"); !x.IsZero() {
		rPr = string(x.XML())
	}
	second, err := run.InsertXMLAfter(startTag(run) + rPr + "</" + run.QName() + ">")
	if err != nil {
		return err
	}
	for _, c := range rest {
		if err := second.AppendChild(c); err != nil {
			return err
		}
	}
	return nil
}

func rPrXML(run markup.Node) string {
	if x := run.Child(nsW, "rPr"); !x.IsZero() {
		return string(x.XML())
	}
	return ""
}

var errNoEnd = invalid("docx.field-unbalanced", "the field is not closed")

// SetResult replaces the result of the field with text, in the formatting of
// the first run of the old result; tabs and line feeds become tabs and line
// breaks. Fields inside the old result go with it. It does not evaluate the
// instruction.
func (f *Field) SetResult(text string) error {
	t := writer(f.marker())
	var old []markup.Node
	if f.Simple() {
		for e := range storyElements(f.simple) {
			if !e.leave && isW(e.node.Parent(), "r") {
				old = append(old, e.node)
			}
		}
	} else {
		if f.end.IsZero() {
			return errNoEnd
		}
		if f.sep.IsZero() {
			sep, err := f.end.InsertXMLBefore(t.el("fldChar", "", "fldCharType", "separate"))
			if err != nil {
				return err
			}
			f.sep = sep
		}
		// A result within one paragraph, the usual kind, is found in it alone.
		root := f.story.node
		if p := f.sep.Parent().Parent(); isW(p, "p") && p == f.end.Parent().Parent() {
			root = p
		}
		old = between(root, f.sep, f.end)
	}
	rPr := ""
	for _, n := range old {
		if isW(n, "t") {
			rPr = rPrXML(n.Parent())
			break
		}
	}
	run := ""
	if text != "" {
		run = t.el("r", rPr+t.runContent(text, "t"))
	}
	if err := f.d.release(f.story.part, old); err != nil {
		return err
	}
	f.result.Reset()
	f.result.WriteString(text)
	if f.Simple() {
		// The new run comes first: removing the last one would take the field
		// with it.
		if _, err := f.simple.AppendXML(run + t.el("r", "")); err != nil {
			return err
		}
		if err := dropItems(old); err != nil {
			return err
		}
		// The empty run that held the place goes again.
		return f.simple.LastChild().Remove()
	}
	if err := runAfter(f.sep); err != nil {
		return err
	}
	if err := dropItems(old); err != nil {
		return err
	}
	if err := f.closeUp(); err != nil {
		return err
	}
	if run == "" {
		return nil
	}
	_, err := f.sep.Parent().InsertXMLAfter(run)
	return err
}

// closeUp joins the paragraphs a removed result ran over: what follows the end
// of the field moves up to the paragraph where the result begins.
func (f *Field) closeUp() error {
	first := f.d.paragraphOf(f.story.part, f.sep).node
	last := f.d.paragraphOf(f.story.part, f.end).node
	if first == last || first.IsZero() || last.IsZero() || first.Parent() != last.Parent() {
		return nil
	}
	var drop []markup.Node
	for n := first.NextElement(); !n.IsZero() && n != last; n = n.NextElement() {
		if (isW(n, "p") || isW(n, "tbl")) && child(child(n, "pPr"), "sectPr").IsZero() {
			drop = append(drop, n)
		}
	}
	if err := f.d.release(f.story.part, drop); err != nil {
		return err
	}
	for _, n := range drop {
		if err := n.Remove(); err != nil {
			return err
		}
	}
	if !child(child(first, "pPr"), "sectPr").IsZero() || !child(child(last, "pPr"), "sectPr").IsZero() {
		return nil
	}
	var move []markup.Node
	for c := range last.Elements() {
		if !isW(c, "pPr") {
			move = append(move, c)
		}
	}
	for _, c := range move {
		if err := first.AppendChild(c); err != nil {
			return err
		}
	}
	return last.Remove()
}

// code returns the content of the runs that make up the instruction.
func (f *Field) code() ([]markup.Node, error) {
	stop := f.sep
	if stop.IsZero() {
		stop = f.end
	}
	if stop.IsZero() {
		return nil, errNoEnd
	}
	return between(f.story.node, f.begin, stop), nil
}

// SetInstruction replaces the field code. Fields nested in the old code go with
// it. The result is left as it is; see [Field.SetDirty].
func (f *Field) SetInstruction(instr string) error {
	f.instr.Reset()
	f.nested = nil
	f.instr.WriteString(instr)
	if f.Simple() {
		return setW(f.simple, "instr", instr)
	}
	old, err := f.code()
	if err != nil {
		return err
	}
	if err := f.d.release(f.story.part, old); err != nil {
		return err
	}
	if err := dropItems(old); err != nil {
		return err
	}
	_, err = f.begin.InsertXMLAfter(writer(f.begin).instrText(instr))
	return err
}

func (t tag) instrText(s string) string {
	return "<" + t.p + `:instrText xml:space="preserve">` + markup.Escape(s) + "</" + t.p + ":instrText>"
}

// AppendCode adds text to the end of a complex field's instruction.
func (f *Field) AppendCode(text string) error {
	at, err := f.codeEnd()
	if err != nil {
		return err
	}
	if _, err := at.InsertXMLBefore(writer(at).instrText(text)); err != nil {
		return err
	}
	f.instr.WriteString(text)
	return nil
}

// codeEnd returns the field character that closes the instruction.
func (f *Field) codeEnd() (markup.Node, error) {
	switch {
	case f.Simple():
		return markup.Node{}, invalid("docx.field-simple", "the code of a simple field is an attribute; see SetInstruction")
	case !f.sep.IsZero():
		return f.sep, nil
	case !f.end.IsZero():
		return f.end, nil
	}
	return markup.Node{}, errNoEnd
}

// AppendField adds a field at the end of a complex field's instruction, as in
// IF { PAGE } = 1. The new field's result stands for it in the outer code.
func (f *Field) AppendField(instr, result string) (*Field, error) {
	at, err := f.codeEnd()
	if err != nil {
		return nil, err
	}
	// The new runs stand before the run that closes the code.
	run := at.Parent()
	if !at.PrevElement().IsZero() && !isW(at.PrevElement(), "rPr") {
		if err := runAfter(at.PrevElement()); err != nil {
			return nil, err
		}
		run = at.Parent()
	}
	t := writer(at)
	inner := &Field{d: f.d, story: f.story, parent: f}
	first, err := run.InsertXMLBefore(t.complexField(rPrXML(run), instr, result))
	if err != nil {
		return nil, err
	}
	inner.setRuns(first, instr, result)
	inner.inCode = true
	f.nested = append(f.nested, nestedField{f.instr.Len(), len(result), inner})
	f.instr.WriteString(result)
	return inner, nil
}

// complexField builds the runs of a field.
func (t tag) complexField(rPr, instr, result string) string {
	char := func(kind string) string { return t.el("r", rPr+t.el("fldChar", "", "fldCharType", kind)) }
	x := char("begin") + t.el("r", rPr+t.instrText(instr)) + char("separate")
	if result != "" {
		x += t.el("r", rPr+t.runContent(result, "t"))
	}
	return x + char("end")
}

// setRuns takes up the field whose runs begin at first, as complexField built
// them.
func (f *Field) setRuns(first markup.Node, instr, result string) {
	for n := first; !n.IsZero() && f.end.IsZero(); n = n.NextElement() {
		c := n.Child(nsW, "fldChar")
		switch attrS(c, "fldCharType") {
		case "begin":
			f.begin = c
		case "separate":
			f.sep = c
		case "end":
			f.end = c
		}
	}
	f.instr.WriteString(instr)
	f.result.WriteString(result)
}

// AddField inserts a complex field with the instruction and the result it is to
// show at a place in a paragraph. The instruction is not evaluated.
func (d *Document) AddField(at Position, instr, result string) (*Field, error) {
	if strings.TrimSpace(instr) == "" {
		return nil, invalid("docx.field", "a field needs an instruction")
	}
	p := at.Paragraph
	if p.IsZero() {
		return nil, invalid("docx.position", "the position has no paragraph")
	}
	rPr := typingFormatAt(p, at.Offset)
	first, err := insertAt(at, writer(p.node).complexField(rPr, instr, result))
	if err != nil {
		return nil, err
	}
	f := &Field{d: d, story: d.storyOf(p)}
	f.setRuns(first, instr, result)
	return f, nil
}

// AddField appends a complex field to the paragraph; see [Document.AddField].
func (p Paragraph) AddField(instr, result string) (*Field, error) {
	return p.d.AddField(p.end(), instr, result)
}

// AddSimpleField appends a simple field (w:fldSimple) to the paragraph.
func (p Paragraph) AddSimpleField(instr, result string) (*Field, error) {
	if strings.TrimSpace(instr) == "" {
		return nil, invalid("docx.field", "a field needs an instruction")
	}
	t := writer(p.node)
	run := ""
	if result != "" {
		run = t.el("r", typingFormatAt(p, p.Len())+t.runContent(result, "t"))
	}
	n, err := p.node.AppendXML(t.el("fldSimple", run, "instr", instr))
	if err != nil {
		return nil, err
	}
	f := &Field{d: p.d, story: p.d.storyOf(p), simple: n}
	f.instr.WriteString(instr)
	f.result.WriteString(result)
	return f, nil
}

// typingFormatAt returns the run properties that text typed at the offset
// would get, without a record of change.
func typingFormatAt(p Paragraph, offset int) string { return formatAt(p, offset) }

// storyOf returns the story that holds a paragraph. Its node is the body, a
// header, a note, a comment or a text box.
func (d *Document) storyOf(p Paragraph) *Story {
	n := p.node.Parent()
	for ; !n.IsZero(); n = n.Parent() {
		var kind StoryKind
		switch wName(n) {
		case "body":
			kind = BodyStory
		case "hdr":
			kind = HeaderStory
		case "ftr":
			kind = FooterStory
		case "footnote":
			kind = FootnoteStory
		case "endnote":
			kind = EndnoteStory
		case "comment":
			kind = CommentStory
		case "txbxContent":
			kind = TextBoxStory
		default:
			continue
		}
		id, _ := intAttr(n, "id")
		return &Story{container{d, p.part, n}, kind, id}
	}
	return &Story{container{d, p.part, p.node.Parent()}, BodyStory, 0}
}

// Unlink replaces the field by its result, which becomes ordinary text.
func (f *Field) Unlink() error {
	if f.Simple() {
		return f.simple.Unwrap()
	}
	drop, err := f.code()
	if err != nil {
		return err
	}
	drop = append(drop, f.begin)
	if !f.sep.IsZero() {
		drop = append(drop, f.sep)
	}
	drop = append(drop, f.end)
	return dropItems(drop)
}

// Remove deletes the field, its code and its result.
func (f *Field) Remove() error {
	if f.Simple() {
		if err := f.d.release(f.story.part, []markup.Node{f.simple}); err != nil {
			return err
		}
		return f.simple.Remove()
	}
	if f.end.IsZero() {
		return errNoEnd
	}
	drop := append([]markup.Node{f.begin}, between(f.story.node, f.begin, f.end)...)
	drop = append(drop, f.end)
	if err := f.d.release(f.story.part, drop[1:len(drop)-1]); err != nil {
		return err
	}
	return dropItems(drop)
}

// FieldCode is a field instruction taken apart (ECMA-376 Part 1, 17.16.1 and
// 17.16.5).
type FieldCode struct {
	// Type is the name of the field in upper case; "=" for a formula.
	Type string
	// Arguments are the arguments of the field in order, without their
	// quotes. A formula has its expression as its one argument.
	Arguments []string
	// Switches are the switches in order.
	Switches []FieldSwitch
}

// FieldSwitch is one switch of a field code, such as \* or \h.
type FieldSwitch struct {
	// Name is what follows the backslash.
	Name string
	// Value is the argument of the switch, where it takes one.
	Value    string
	HasValue bool
}

// Switch returns the value of the first switch with the name, "" for a switch
// that takes none, and whether the switch is there.
func (c FieldCode) Switch(name string) (string, bool) {
	for _, s := range c.Switches {
		if strings.EqualFold(s.Name, name) {
			return s.Value, true
		}
	}
	return "", false
}

// switchesWithValue lists, for each field, the switches that take an argument,
// besides the formatting switches \* \# and \@ that every field has
// (ECMA-376 Part 1, 17.16.5).
var switchesWithValue = map[string]string{
	"ADVANCE": "dlruxy", "ASK": "d", "BIBLIOGRAPHY": "lfm", "CITATION": "lfsvpm", "DATABASE": "bcdls", "FILLIN": "d",
	"HYPERLINK": "lot", "INCLUDEPICTURE": "c", "INCLUDETEXT": "cmntx", "INDEX": "bcdefghklpsz", "LINK": "f", "LISTNUM": "ls",
	"MERGEFIELD": "bf", "AUTONUM": "s", "AUTONUMLGL": "s", "REF": "d", "SEQ": "rs", "SYMBOL": "fs", "TA": "clrs", "TC": "fl",
	"TOA": "cdegls", "TOC": "abcdfflnopst", "XE": "frty",
}

// ParseFieldCode takes a field instruction apart. Quoted arguments may hold
// \" and \\; everything else is split at spaces, and a switch may stand against
// its argument, as in \*MERGEFORMAT.
func ParseFieldCode(instr string) FieldCode {
	var c FieldCode
	s := strings.TrimSpace(instr)
	if rest, ok := strings.CutPrefix(s, "="); ok {
		c.Type = "="
		// The expression runs up to the first formatting switch.
		end := len(rest)
		quoted := false
		for i := 0; i < len(rest); i++ {
			if rest[i] == '"' {
				quoted = !quoted
			} else if rest[i] == '\\' && !quoted {
				end = i
				break
			}
		}
		if e := strings.TrimSpace(rest[:end]); e != "" {
			c.Arguments = []string{e}
		}
		s = rest[end:]
	}
	// word reads the next argument, quoted or not.
	word := func() string {
		s = strings.TrimLeft(s, " \t\r\n\u00a0")
		var b strings.Builder
		if q, ok := strings.CutPrefix(s, `"`); ok {
			for i := 0; i < len(q); i++ {
				if q[i] == '\\' && i+1 < len(q) && (q[i+1] == '"' || q[i+1] == '\\') {
					i++
				} else if q[i] == '"' {
					s = q[i+1:]
					return b.String()
				}
				b.WriteByte(q[i])
			}
			s = ""
			return b.String()
		}
		// A backslash after the first character starts a switch.
		end := 1 + strings.IndexAny(s[1:], " \t\r\n\u00a0\"\\")
		if end == 0 {
			end = len(s)
		}
		w := s[:end]
		s = s[end:]
		return w
	}
	more := func() bool {
		s = strings.TrimLeft(s, " \t\r\n\u00a0")
		return s != ""
	}
	if c.Type == "" && more() {
		c.Type = strings.ToUpper(word())
	}
	for more() {
		if s[0] != '\\' || len(s) < 2 {
			if s[0] == '\\' {
				break
			}
			c.Arguments = append(c.Arguments, word())
			continue
		}
		sw := FieldSwitch{Name: s[1:2]}
		s = s[2:]
		letter := strings.ToLower(sw.Name)
		if strings.Contains("*#@", letter) || strings.Contains(switchesWithValue[c.Type], letter) {
			if more() && s[0] != '\\' {
				sw.Value, sw.HasValue = word(), true
			}
		}
		c.Switches = append(c.Switches, sw)
	}
	return c
}
