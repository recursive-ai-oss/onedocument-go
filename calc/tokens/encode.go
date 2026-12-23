package tokens

import (
	"encoding/binary"
	"math"
	"slices"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/internal/funcnames"
)

// The classes of an operand ([MS-XLSB] 2.5.98.36), as added to the token.
const (
	classRef   = 0x00
	classValue = 0x20
	classArray = 0x40
)

const maxTokenBytes = 1 << 16

type tokenEncoder struct {
	cx          Context
	code, extra []byte
	bound       []string
	volatile    bool
	depth       int
}

// Encode writes a formula as tokens (rgce) and the data that follows
// them (rgcb). A formula naming a sheet, table or column that cx.Index does
// not know, or using what tokens cannot say, gives an error matching
// [ErrTokens].
func Encode(n calc.Node, cx Context) (rgce, extra []byte, err error) {
	if cx.Index == nil {
		return nil, nil, tokenError("no index to number names with")
	}
	e := &tokenEncoder{cx: cx}
	e.cx.Origin.Row, e.cx.Origin.Column = max(cx.Origin.Row, 1), max(cx.Origin.Column, 1)
	// The result of a formula is one value, of an array formula too.
	at := valueOperand
	if cx.Use == NameUse {
		at = operandClass{ref: classRef, val: classRef}
	}
	if err := e.node(n, at); err != nil {
		return nil, nil, err
	}
	if e.volatile && cx.Use != NameUse {
		e.code = append([]byte{ptgAttr, attrSemi, 0, 0}, e.code...)
	}
	if len(e.code) >= maxTokenBytes {
		return nil, nil, tokenError("the formula is too long")
	}
	return e.code, e.extra, nil
}

func (e *tokenEncoder) biff8() bool { return e.cx.Format == BIFF8 }

func (e *tokenEncoder) emit(b ...byte) { e.code = append(e.code, b...) }

func (e *tokenEncoder) u16(v int) { e.code = binary.LittleEndian.AppendUint16(e.code, uint16(v)) }

func (e *tokenEncoder) u32(v int) { e.code = binary.LittleEndian.AppendUint32(e.code, uint32(v)) }

func appendChars(b []byte, s []uint16) []byte {
	for _, c := range s {
		b = binary.LittleEndian.AppendUint16(b, c)
	}
	return b
}

// str appends a string with its length.
func (e *tokenEncoder) str(b []byte, s string, short bool) ([]byte, error) {
	u := utf16.Encode([]rune(s))
	if len(u) > 255 {
		return b, tokenError("a text constant of more than 255 characters")
	}
	// BIFF8 stores characters in one byte each when they all fit
	// ([MS-XLS] 2.5.293).
	wide := !e.biff8() || slices.ContainsFunc(u, func(c uint16) bool { return c > 0xFF })
	if e.biff8() && short {
		b = append(b, byte(len(u)))
	} else {
		b = binary.LittleEndian.AppendUint16(b, uint16(len(u)))
	}
	if e.biff8() {
		b = append(b, boolByte(wide))
	}
	if !wide {
		for _, c := range u {
			b = append(b, byte(c))
		}
		return b, nil
	}
	return appendChars(b, u), nil
}

func (e *tokenEncoder) node(n calc.Node, at operandClass) error {
	if e.depth++; e.depth > maxTokenDepth {
		return tokenError("the formula is nested too deeply")
	}
	defer func() { e.depth-- }()
	switch n := n.(type) {
	case *calc.NumberLit:
		if v := n.Value; v >= 0 && v <= 0xFFFF && v == math.Trunc(v) && !math.Signbit(v) {
			e.emit(ptgInt)
			e.u16(int(v))
		} else {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return tokenError("a constant is not a number")
			}
			e.emit(ptgNum)
			e.code = binary.LittleEndian.AppendUint64(e.code, math.Float64bits(v))
		}
	case *calc.TextLit:
		e.emit(ptgStr)
		var err error
		e.code, err = e.str(e.code, n.Value, true)
		return err
	case *calc.BoolLit:
		e.emit(ptgBool, boolByte(n.Value))
	case *calc.ErrorLit:
		if n.Cells != nil {
			// A reference to a sheet that is gone keeps its cells
			// ([MS-XLS] 2.5.344, itabFirst -1).
			book, ok := e.cx.Index.(deletedSheets)
			if !ok {
				return tokenError("a reference to a deleted sheet")
			}
			ixti, ok := book.IndexOfDeletedSheet()
			if !ok {
				return tokenError("a reference to a deleted sheet")
			}
			return e.ref(n.Cells, at.ref, ixti)
		}
		if !n.Sheet.IsZero() {
			if n.Code != calc.ErrorRef {
				return tokenError("an error of a sheet other than #REF!")
			}
			ixti, err := e.sheet(n.Sheet)
			if err != nil {
				return err
			}
			e.emit(ptgRefErr3 + at.ref)
			e.u16(ixti)
			e.code = append(e.code, make([]byte, e.locSize())...)
			return nil
		}
		b, ok := ErrorByte(n.Code)
		if !ok {
			return tokenError("the error value %s", n.Code)
		}
		e.emit(ptgErr, b)
	case *calc.ArrayLit:
		return e.array(n, at)
	case *calc.MissingNode:
		e.emit(ptgMissArg)
	case *calc.ParenNode:
		if err := e.node(n.X, at); err != nil {
			return err
		}
		e.emit(ptgParen)
	case *calc.UnaryNode:
		switch n.Op {
		case calc.OpImplicit:
			return e.byName("_xlfn.SINGLE", "SINGLE", []calc.Node{n.X}, at)
		case calc.OpSpill:
			// A spill is a reference, and takes the class one would have here:
			// classed as a value, Excel reads SUM(E2#) as SUM(@E2#).
			if err := e.byName("_xlfn.ANCHORARRAY", "ANCHORARRAY", []calc.Node{n.X}, at); err != nil {
				return err
			}
			// The call ends in PtgFuncVar: its class, count and number.
			e.code[len(e.code)-4] = ptgFuncVar + at.ref
			return nil
		}
		t := slices.Index(tokenOps[:], n.Op)
		if t < 0 {
			return tokenError("unknown operator")
		}
		if err := e.node(n.X, at.operator()); err != nil {
			return err
		}
		e.emit(byte(ptgAdd + t))
	case *calc.BinaryNode:
		t := slices.Index(tokenOps[:], n.Op)
		if t < 0 {
			return tokenError("unknown operator")
		}
		c := at.operator()
		if n.Op == calc.OpRange || n.Op == calc.OpUnion || n.Op == calc.OpIntersect {
			c.ref = classRef
		}
		if err := e.node(n.X, c); err != nil {
			return err
		}
		if err := e.node(n.Y, c); err != nil {
			return err
		}
		e.emit(byte(ptgAdd + t))
	case *calc.RefNode:
		return e.ref(n, at.ref, -1)
	case *calc.NameNode:
		return e.name(n, at.ref)
	case *calc.TableNode:
		return e.table(n, at.ref)
	case *calc.CallNode:
		return e.call(n, at)
	case *calc.InvokeNode:
		if err := e.node(n.Fn, at.param(kindRef, false)); err != nil {
			return err
		}
		return e.userCall("", n.Args, at)
	default:
		return tokenError("the formula uses what only templates have")
	}
	return nil
}

func boolByte(b bool) byte {
	if b {
		return 1
	}
	return 0
}

func (e *tokenEncoder) sheet(s calc.SheetSpec) (int, error) {
	ixti, ok := e.cx.Index.IndexOfSheet(s)
	if !ok {
		return 0, tokenError("there is no sheet %q", s.First)
	}
	return ixti, nil
}

func (e *tokenEncoder) locSize() int {
	if e.biff8() {
		return 4
	}
	return 6
}

// fields returns the stored row and column of a corner.
func (e *tokenEncoder) fields(c calc.CellRef, offset bool) (row, col int, err error) {
	rows, cols, mask := 1<<20, 1<<14, 0x3FFF
	if e.biff8() {
		rows, cols, mask = 1<<16, 1<<8, 0xFF
	}
	if c.Row < 1 || c.Row > rows || c.Column < 1 || c.Column > cols {
		return 0, 0, tokenError("a reference is outside the sheet")
	}
	row, col = c.Row-1, c.Column-1
	if offset && !c.AbsRow {
		row = c.Row - e.cx.Origin.Row
	}
	if offset && !c.AbsColumn {
		col = c.Column - e.cx.Origin.Column
	}
	col &= mask
	if !c.AbsColumn {
		col |= 0x4000
	}
	if !c.AbsRow {
		col |= 0x8000
	}
	return row, col, nil
}

func (e *tokenEncoder) row(v int) {
	if e.biff8() {
		e.u16(v)
	} else {
		e.u32(v)
	}
}

func (e *tokenEncoder) ref(n *calc.RefNode, class byte, deleted int) error {
	if n.Trim != calc.TrimNone {
		return tokenError("a trimmed range")
	}
	rows, cols := 1<<20, 1<<14
	if e.biff8() {
		rows, cols = 1<<16, 1<<8
	}
	from, to := n.From, n.To
	switch n.Shape {
	case calc.RefCell:
		to = from
	case calc.RefRows:
		from.Column, from.AbsColumn, to.Column, to.AbsColumn = 1, true, cols, true
	case calc.RefColumns:
		from.Row, from.AbsRow, to.Row, to.AbsRow = 1, true, rows, true
	}
	offset := e.cx.Use.relative()
	relative := !from.AbsRow || !from.AbsColumn || !to.AbsRow || !to.AbsColumn
	t := byte(ptgRef)
	if n.Shape != calc.RefCell {
		t = ptgArea
	}
	ixti := deleted
	switch {
	case deleted >= 0:
		t += ptgRef3d - ptgRef
	case !n.Sheet.IsZero():
		i, err := e.sheet(n.Sheet)
		if err != nil {
			return err
		}
		ixti = i
		t += ptgRef3d - ptgRef
	case offset && relative:
		t += ptgRefN - ptgRef
	}
	e.emit(t + class)
	if ixti >= 0 {
		e.u16(ixti)
	}
	r1, c1, err := e.fields(from, offset)
	if err != nil {
		return err
	}
	if n.Shape == calc.RefCell {
		e.row(r1)
		e.u16(c1)
		return nil
	}
	r2, c2, err := e.fields(to, offset)
	if err != nil {
		return err
	}
	e.row(r1)
	e.row(r2)
	e.u16(c1)
	e.u16(c2)
	return nil
}

func (e *tokenEncoder) isBound(name string) bool {
	return slices.ContainsFunc(e.bound, func(s string) bool { return strings.EqualFold(s, name) })
}

func (e *tokenEncoder) name(n *calc.NameNode, class byte) error {
	name := n.Name
	switch {
	case n.Optional:
		name = "_xlop." + name
	case n.Sheet.IsZero() && e.isBound(name):
		name = "_xlpm." + name
	}
	if i, ok := e.cx.Index.IndexOfName(n.Sheet, name); ok {
		// A function passed as a value is classed as a value wherever it
		// stands, as Excel writes it.
		if strings.HasPrefix(name, "_xleta.") {
			class = classValue
		}
		e.emit(ptgName + class)
		e.u32(i)
		return nil
	}
	if !n.Sheet.IsZero() {
		if s, i, ok := e.cx.Index.IndexOfExternName(n.Sheet, name); ok {
			e.emit(ptgNameX + class)
			e.u16(s)
			e.u32(i)
			return nil
		}
	}
	// A table named on its own is its data rows.
	if n.Sheet.IsZero() && !e.biff8() {
		if _, _, ok := e.cx.Index.IndexOfTable(n.Name); ok {
			return e.table(&calc.TableNode{Table: n.Name}, class)
		}
	}
	// A function named without a call is the function passed as a value, which
	// a file holds, like a newer function, as a hidden name: _xleta.SUM.
	if upper := strings.ToUpper(n.Name); n.Sheet.IsZero() && name == n.Name && funcnames.Known(upper) {
		if i, ok := e.cx.Index.IndexOfName(n.Sheet, "_xleta."+upper); ok {
			e.emit(ptgName + classValue)
			e.u32(i)
			return nil
		}
	}
	return tokenError("there is no name %q", n.Name)
}

func (e *tokenEncoder) table(n *calc.TableNode, class byte) error {
	if x, ok := e.cx.Index.(tableReferences); ok && e.biff8() && n.Sheet.IsZero() {
		if ref, ok := x.TableReference(n); ok {
			return e.ref(ref, class, -1)
		}
	}
	if e.biff8() || !n.Sheet.IsZero() {
		return tokenError("a structured reference this format has no token for")
	}
	id, columns, ok := e.cx.Index.IndexOfTable(n.Table)
	if !ok {
		return tokenError("there is no table %q", n.Table)
	}
	var rows, use, first, last int
	if n.Items&calc.TableAll != 0 {
		rows = tableAllRows
	} else {
		if n.Items&calc.TableHeaders != 0 {
			rows |= tableHeadRow
		}
		if n.Items&calc.TableTotals != 0 {
			rows |= tableSumRow
		}
		if n.Items&calc.TableThisRow != 0 {
			rows |= tableThisRow
		}
		if n.Items&calc.TableData != 0 && rows != 0 {
			rows |= 0x04
		}
	}
	column := func(name string) (int, error) {
		i := slices.IndexFunc(columns, func(c string) bool { return strings.EqualFold(c, name) })
		if i < 0 {
			return 0, tokenError("table %q has no column %q", n.Table, name)
		}
		return i, nil
	}
	if n.First != "" {
		var err error
		if first, err = column(n.First); err != nil {
			return err
		}
		use, last = 1, first
		if n.Last != "" {
			if last, err = column(n.Last); err != nil {
				return err
			}
			use = 2
		}
	}
	sheet := 0
	if x, ok := e.cx.Index.(tableSheets); ok {
		if sheet, ok = x.IndexOfTableSheet(id); !ok {
			return tokenError("table %q is on no sheet", n.Table)
		}
	}
	e.emit(ptgExtended, 0x19)
	e.u16(sheet)
	// The class of this token is in bits 10 and 11 of its flags.
	e.u16(use | rows<<2 | int(class/0x20)<<10)
	e.u32(id)
	e.u16(first)
	e.u16(last)
	return nil
}

func (e *tokenEncoder) call(n *calc.CallNode, at operandClass) error {
	upper := strings.ToUpper(n.Name)
	prefix := calc.StoragePrefix(upper)
	f := ftabByName[upper]
	if f != nil && (prefix != "" || e.isBound(n.Name)) {
		f = nil
	}
	// BIFF8 numbers the functions of its own time only: later ones are called
	// by their stored name, and those of the add-in through its book.
	addIn := false
	if f != nil && e.biff8() && f.id >= firstNewFunction && f.id != ftabRTD {
		if f.addIn() {
			addIn = true
		} else {
			prefix, f = "_xlfn.", nil
		}
	}
	// Binary formats also call by a future name the functions that the file's
	// text writes plainly but that no number was given to.
	if f == nil && prefix == "" && ftabByName[upper] == nil && funcnames.Known(upper) {
		prefix = "_xlfn."
	}
	if b, ok := builtins.Lookup(upper); ok && (b.Volatile || markedVolatile[upper]) && !e.isBound(n.Name) {
		e.volatile = true
	}
	if f == nil {
		switch {
		case e.isBound(n.Name):
			return e.byName("_xlpm."+n.Name, "", n.Args, at)
		case upper == "LET" || upper == "LAMBDA":
			return e.scope(upper, n.Args, at)
		case prefix != "":
			return e.byName(prefix+upper, upper, n.Args, at)
		}
		return e.byName(n.Prefix+n.Name, upper, n.Args, at)
	}
	if len(n.Args) < f.min || len(n.Args) > f.max {
		return tokenError("%s with %d arguments", upper, len(n.Args))
	}
	arg := func(i int) operandClass {
		return at.param(parameterKind(upper, f, i), e.cx.Use == ArrayUse)
	}
	class := at.val
	if at.ref == classRef && referenceFunctions[upper] {
		class = classRef
	}
	if addIn {
		sheet, i, ok := e.cx.Index.IndexOfExternName(calc.SheetSpec{}, upper)
		if !ok {
			return tokenError("there is no add-in function %q", upper)
		}
		e.emit(ptgNameX + classRef)
		e.u16(sheet)
		e.u32(i)
		for i, a := range n.Args {
			if err := e.node(a, arg(i)); err != nil {
				return err
			}
		}
		e.emit(ptgFuncVar+at.val, byte(len(n.Args)+1))
		e.u16(userFunction)
		return nil
	}
	switch {
	case upper == "IF":
		return e.ifCall(f, n.Args, class, arg)
	case upper == "CHOOSE":
		return e.chooseCall(f, n.Args, class, arg)
	case upper == "IFERROR":
		return e.ifErrorCall(f, n.Args, class, arg)
	}
	for i, a := range n.Args {
		if err := e.node(a, arg(i)); err != nil {
			return err
		}
	}
	// SUM of one thing has a shorter token of its own.
	if upper == "SUM" && len(n.Args) == 1 {
		e.emit(ptgAttr, attrSum, 0, 0)
		return nil
	}
	e.function(f, len(n.Args), class)
	return nil
}

func (e *tokenEncoder) function(f *tokenFunc, n int, class byte) {
	if f.min == f.max {
		e.emit(ptgFunc + class)
	} else {
		e.emit(ptgFuncVar+class, byte(n))
	}
	e.u16(int(f.id))
}

// sub encodes a node on its own, to measure it before it is placed.
func (e *tokenEncoder) sub(n calc.Node, at operandClass) ([]byte, error) {
	keep := e.code
	e.code = nil
	err := e.node(n, at)
	out := e.code
	e.code = keep
	if len(out) >= maxTokenBytes {
		return nil, tokenError("the formula is too long")
	}
	return out, err
}

// ifCall writes IF with the jumps that let a reader skip the branch not taken
// ([MS-XLSB] 2.5.98.88, if-expression).
func (e *tokenEncoder) ifCall(f *tokenFunc, args []calc.Node, class byte, arg func(int) operandClass) error {
	var parts [3][]byte
	for i, a := range args {
		b, err := e.sub(a, arg(i))
		if err != nil {
			return err
		}
		parts[i] = b
	}
	// The function token that ends the expression is four bytes.
	const tail = 4
	e.code = append(e.code, parts[0]...)
	e.emit(ptgAttr, attrIf)
	e.u16(len(parts[1]) + 4)
	e.code = append(e.code, parts[1]...)
	rest := 0
	if len(args) == 3 {
		rest = len(parts[2]) + 4
	}
	e.emit(ptgAttr, attrGoto)
	e.u16(rest + tail - 1)
	if len(args) == 3 {
		e.code = append(e.code, parts[2]...)
		e.emit(ptgAttr, attrGoto)
		e.u16(tail - 1)
	}
	e.function(f, len(args), class)
	return nil
}

func (e *tokenEncoder) chooseCall(f *tokenFunc, args []calc.Node, class byte, arg func(int) operandClass) error {
	parts := make([][]byte, len(args))
	total := 0
	for i, a := range args {
		b, err := e.sub(a, arg(i))
		if err != nil {
			return err
		}
		parts[i] = b
		total += len(b) + 4
	}
	if total >= maxTokenBytes {
		return tokenError("the formula is too long")
	}
	n := len(args) - 1
	e.code = append(e.code, parts[0]...)
	e.emit(ptgAttr, attrChoose)
	e.u16(n)
	// Offsets to each choice, and to the function, from the start of the table.
	at := 2 * (n + 1)
	for _, p := range parts[1:] {
		e.u16(at)
		at += len(p) + 4
	}
	e.u16(at)
	for i, p := range parts[1:] {
		e.code = append(e.code, p...)
		rest := 0
		for _, q := range parts[i+2:] {
			rest += len(q) + 4
		}
		e.emit(ptgAttr, attrGoto)
		e.u16(rest + 4 - 1)
	}
	e.function(f, len(args), class)
	return nil
}

// ifErrorCall writes IFERROR with the jumps over the second value
// ([MS-XLSB] 2.5.98.37, PtgAttrIfError). The function token that ends the
// expression is three bytes.
func (e *tokenEncoder) ifErrorCall(f *tokenFunc, args []calc.Node, class byte, arg func(int) operandClass) error {
	if err := e.node(args[0], arg(0)); err != nil {
		return err
	}
	other, err := e.sub(args[1], arg(1))
	if err != nil {
		return err
	}
	e.emit(ptgAttr, attrIfError)
	e.u16(len(other))
	e.code = append(e.code, other...)
	e.emit(ptgAttr, attrGoto)
	e.u16(3 - 1)
	e.function(f, len(args), class)
	return nil
}

// byName writes a call of something that has a name and no token. function
// is the built-in function it is, if it is one.
func (e *tokenEncoder) byName(name, function string, args []calc.Node, at operandClass) error {
	i, ok := e.cx.Index.IndexOfName(calc.SheetSpec{}, name)
	if !ok {
		return tokenError("there is no function %q", name)
	}
	e.emit(ptgName + classRef)
	e.u32(i)
	return e.userCall(function, args, at)
}

func (e *tokenEncoder) userCall(function string, args []calc.Node, at operandClass) error {
	if len(args) >= 255 {
		return tokenError("too many arguments")
	}
	for i, a := range args {
		kind := byte(kindRef)
		if function != "" {
			kind = parameterKind(function, ftabByName[function], i)
		}
		if err := e.node(a, at.param(kind, e.cx.Use == ArrayUse)); err != nil {
			return err
		}
	}
	e.emit(ptgFuncVar+at.val, byte(len(args)+1))
	e.u16(userFunction)
	return nil
}

// scope writes LET or LAMBDA, whose names are hidden names of the file.
func (e *tokenEncoder) scope(function string, args []calc.Node, at operandClass) error {
	mark := len(e.bound)
	defer func() { e.bound = e.bound[:mark] }()
	i, ok := e.cx.Index.IndexOfName(calc.SheetSpec{}, calc.StoragePrefix(function)+function)
	if !ok || len(args) >= 255 {
		return tokenError("%s cannot be written", function)
	}
	e.emit(ptgName + classRef)
	e.u32(i)
	for i, a := range args {
		name, isName := a.(*calc.NameNode)
		if isName && i < len(args)-1 && (function == "LAMBDA" || i%2 == 0) {
			word := "_xlpm." + name.Name
			if name.Optional {
				word = "_xlop." + name.Name
			}
			j, ok := e.cx.Index.IndexOfName(calc.SheetSpec{}, word)
			if !ok {
				return tokenError("%s cannot be written", function)
			}
			e.emit(ptgName + classRef)
			e.u32(j)
			if function == "LAMBDA" {
				e.bound = append(e.bound, name.Name)
			}
			continue
		}
		if err := e.node(a, at.param(kindRef, e.cx.Use == ArrayUse)); err != nil {
			return err
		}
		// A LET name is visible after its value.
		if function == "LET" && i%2 == 1 {
			if name, ok := args[i-1].(*calc.NameNode); ok {
				e.bound = append(e.bound, name.Name)
			}
		}
	}
	e.emit(ptgFuncVar+at.val, byte(len(args)+1))
	e.u16(userFunction)
	return nil
}

func (e *tokenEncoder) array(a *calc.ArrayLit, at operandClass) error {
	if a.Rows <= 0 || a.Columns <= 0 || len(a.Elems) != a.Rows*a.Columns || e.biff8() && (a.Columns > 256 || a.Rows > 1<<16) {
		return tokenError("an array constant of the wrong shape")
	}
	// A constant is an array, except as the value of the formula itself.
	class := byte(classArray)
	if !at.inCall && at.val == classValue {
		class = classValue
	}
	e.emit(ptgArray + class)
	if e.biff8() {
		e.code = append(e.code, make([]byte, 7)...)
		e.extra = binary.LittleEndian.AppendUint16(append(e.extra, byte(a.Columns-1)), uint16(a.Rows-1))
	} else {
		e.code = append(e.code, make([]byte, 14)...)
		e.extra = binary.LittleEndian.AppendUint32(e.extra, uint32(a.Rows))
		e.extra = binary.LittleEndian.AppendUint32(e.extra, uint32(a.Columns))
	}
	for _, v := range a.Elems {
		sign := 1.0
		if u, ok := v.(*calc.UnaryNode); ok && u.Op == calc.OpNegate {
			v, sign = u.X, -1
		}
		switch v := v.(type) {
		case *calc.NumberLit:
			kind := byte(0)
			if e.biff8() {
				kind = 1
			}
			e.extra = binary.LittleEndian.AppendUint64(append(e.extra, kind), math.Float64bits(sign*v.Value))
		case *calc.TextLit:
			kind := byte(1)
			if e.biff8() {
				kind = 2
			}
			var err error
			if e.extra, err = e.str(append(e.extra, kind), v.Value, false); err != nil {
				return err
			}
		case *calc.BoolLit:
			if e.biff8() {
				e.extra = append(e.extra, 4, boolByte(v.Value), 0, 0, 0, 0, 0, 0, 0)
			} else {
				e.extra = append(e.extra, 2, boolByte(v.Value))
			}
		case *calc.ErrorLit:
			b, ok := ErrorByte(v.Code)
			if !ok {
				return tokenError("the error value %s", v.Code)
			}
			if e.biff8() {
				e.extra = append(e.extra, 0x10, b, 0, 0, 0, 0, 0, 0, 0)
			} else {
				e.extra = append(e.extra, 4, b, 0, 0, 0)
			}
		default:
			return tokenError("an array constant holds something that is not a constant")
		}
	}
	return nil
}
