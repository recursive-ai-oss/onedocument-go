// Package tokens reads and writes the tokens of formulas, the form binary
// workbooks store them in ([MS-XLSB] 2.5.98 and [MS-XLS] 2.5.198). Tokens are
// one more spelling of the syntax tree of package calc: [Decode] gives the
// [calc.Node] that [calc.Parse] would, and [Encode] is its reverse.
//
// Decoding the tokens of 2+3. Tokens refer to sheets, names and tables by
// number, so a formula that has any needs the Names they stand for in the
// Context:
//
//	node, err := tokens.Decode([]byte{0x1E, 2, 0, 0x1E, 3, 0, 0x03}, nil, tokens.Context{})
//	if err != nil {
//		return err
//	}
//	fmt.Println((&calc.Formula{Root: node}).String())
package tokens

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/calc"
)

// Format says which file format the tokens belong to. They differ in the
// width of rows, columns and strings.
type Format uint8

// The token formats.
const (
	XLSB Format = iota // BIFF12, the default
	BIFF8
)

// Use is where a formula is stored, which decides how its references and
// operands are written.
type Use uint8

// The uses of a formula.
const (
	CellUse   Use = iota // the formula of one cell
	ArrayUse             // an array formula, over a range
	SharedUse            // a shared formula: relative references are offsets
	NameUse              // a defined name: relative references are offsets from A1
	RuleUse              // conditional formatting and validation: offsets
)

func (u Use) relative() bool { return u >= SharedUse }

// Names resolves the numbers tokens use for sheets, names and tables, for
// decoding. Each method reports false for a number that does not exist.
type Names interface {
	// TokenSheet returns the sheets an index of the extern sheet table means.
	TokenSheet(index int) (calc.SheetSpec, bool)
	// TokenName returns a defined name by its position, from 1. The sheet is
	// zero for a name of the workbook.
	TokenName(index int) (calc.SheetSpec, string, bool)
	// TokenExternName returns a name of another workbook or an add-in.
	TokenExternName(sheet, index int) (calc.SheetSpec, string, bool)
	// TokenTable returns a table's name and column names by its identifier.
	TokenTable(id int) (name string, columns []string, ok bool)
}

// Index gives the numbers to write for sheets, names and tables, for
// encoding. Each method reports false for something the file cannot name.
type Index interface {
	IndexOfSheet(calc.SheetSpec) (int, bool)
	// IndexOfName returns the position, from 1, of a defined name. It is also
	// asked for names beginning "_xlfn.", "_xlpm." and "_xleta." (a function
	// passed as a value), which files hold as hidden names, and for functions
	// that have no token of their own; the implementation adds those.
	IndexOfName(sheet calc.SheetSpec, name string) (int, bool)
	IndexOfExternName(sheet calc.SheetSpec, name string) (sheetIndex, nameIndex int, ok bool)
	// IndexOfTable returns a table by name; "" asks for the table that holds
	// the formula's cell. BIFF8 has no token for structured references: an
	// index for it that also has the method
	// TableReference(*TableNode) (*RefNode, bool) has the reference it returns
	// written instead.
	IndexOfTable(name string) (id int, columns []string, ok bool)
}

// tableReferences is what a [Index] also implements when its format has
// no token for structured references: the reference to the cells that one
// names, which is written instead. It reports false when there are none.
type tableReferences interface {
	TableReference(*calc.TableNode) (*calc.RefNode, bool)
}

// deletedSheets is what a [Index] also implements when its file can say
// that a reference's sheet was deleted: the number of the entry of the extern
// sheet table that means so.
type deletedSheets interface {
	IndexOfDeletedSheet() (int, bool)
}

// tableSheets is what a [Index] also implements when its file says in a
// structured reference which sheet the table is on: the number of the extern
// sheet entry for the sheet of the table with that id ([MS-XLSB] 2.5.98.52,
// ixti). Without it the number is 0.
type tableSheets interface {
	IndexOfTableSheet(id int) (int, bool)
}

// Context is what reading or writing tokens depends on.
type Context struct {
	Format Format
	Use    Use
	// Origin is the cell that holds the formula, A1 when zero.
	Origin calc.Cell
	Names  Names // needed by Decode for formulas that use sheets, names or tables
	Index  Index // needed by Encode
	// MaxDepth bounds how deep the tree Decode builds may be; zero
	// means 4,096, and more than 65,536 counts as 65,536.
	MaxDepth int
}

// ErrTokens is matched by the errors of [Decode] and [Encode]:
// tokens that are damaged or unknown, or a formula that has no token form.
var ErrTokens = errors.New("calc: formula tokens")

func tokenError(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrTokens}, a...)...)
}

// maxTokenDepth bounds the tree built from tokens, which is walked
// recursively.
const maxTokenDepth = 4096

type tokenFunc struct {
	id       uint16
	name     string
	min, max int
	classes  string
	repeat   int
}

var (
	ftabByName = map[string]*tokenFunc{}
	ftabByID   = map[uint16]*tokenFunc{}
)

func init() {
	for i := range ftab {
		f := &ftab[i]
		ftabByName[f.name] = f
		ftabByID[f.id] = f
	}
}

func (f *tokenFunc) class(i int) byte {
	n := len(f.classes)
	switch {
	case n == 0:
		return 'v'
	case i < n:
		return f.classes[i]
	}
	r := min(max(f.repeat, 1), n)
	return f.classes[n-r+(i-n)%r]
}

// userFunction is the function number of calls by name.
const userFunction = 0x00FF

// Functions from this number on came after BIFF8's table was laid down, apart
// from RTD.
const (
	firstNewFunction = 0x0170
	ftabRTD          = 0x017B
)

// Token numbers. Operand tokens are given with the reference class; the value
// class adds 0x20 and the array class 0x40.
const (
	ptgExp      = 0x01
	ptgTbl      = 0x02
	ptgAdd      = 0x03
	ptgUplus    = 0x12
	ptgParen    = 0x15
	ptgMissArg  = 0x16
	ptgStr      = 0x17
	ptgExtended = 0x18
	ptgAttr     = 0x19
	ptgErr      = 0x1C
	ptgBool     = 0x1D
	ptgInt      = 0x1E
	ptgNum      = 0x1F
	ptgArray    = 0x20
	ptgFunc     = 0x21
	ptgFuncVar  = 0x22
	ptgName     = 0x23
	ptgRef      = 0x24
	ptgArea     = 0x25
	ptgMemArea  = 0x26
	ptgMemErr   = 0x27
	ptgMemNoMem = 0x28
	ptgMemFunc  = 0x29
	ptgRefErr   = 0x2A
	ptgAreaErr  = 0x2B
	ptgRefN     = 0x2C
	ptgAreaN    = 0x2D
	ptgNameX    = 0x39
	ptgRef3d    = 0x3A
	ptgArea3d   = 0x3B
	ptgRefErr3  = 0x3C
	ptgAreaErr3 = 0x3D
)

const (
	attrSemi    = 0x01
	attrIf      = 0x02
	attrChoose  = 0x04
	attrGoto    = 0x08
	attrSum     = 0x10
	attrSpace   = 0x40
	attrIfError = 0x80
)

// The binary operators from ptgAdd, in token order.
var tokenOps = [...]calc.Op{calc.OpAdd, calc.OpSub, calc.OpMul, calc.OpDiv, calc.OpPow, calc.OpConcat, calc.OpLt, calc.OpLe, calc.OpEq, calc.OpGe, calc.OpGt, calc.OpNe,
	calc.OpIntersect, calc.OpUnion, calc.OpRange, calc.OpPlus, calc.OpNegate, calc.OpPercent}

var tokenErrors = map[byte]calc.ErrorCode{0x00: calc.ErrorNull, 0x07: calc.ErrorDiv0, 0x0F: calc.ErrorValueError, 0x17: calc.ErrorRef,
	0x1D: calc.ErrorName, 0x24: calc.ErrorNum, 0x2A: calc.ErrorNA, 0x2B: calc.ErrorGettingData}

// ErrorByte returns the byte binary formats store an error value as
// ([MS-XLSB] 2.5.98.2). Newer errors have none, and report false with the byte
// of #VALUE!.
func ErrorByte(e calc.ErrorCode) (byte, bool) {
	for b, v := range tokenErrors {
		if v == e {
			return b, true
		}
	}
	return 0x0F, false
}

// ErrorOf is the reverse of [ErrorByte].
func ErrorOf(b byte) (calc.ErrorCode, bool) {
	e, ok := tokenErrors[b]
	return e, ok
}

const (
	tableAllRows = 0x01
	tableHeadRow = 0x02
	tableSumRow  = 0x08
	tableThisRow = 0x10
)

// ParseExp reports whether the tokens of a cell only point at the shared or
// array formula that starts in another cell, and returns that cell
// ([MS-XLSB] 2.5.98.40). In XLSB the column is in extra; only the row is in
// the tokens.
func ParseExp(format Format, rgce, extra []byte) (row, col int, ok bool) {
	if len(rgce) < 5 || rgce[0] != ptgExp {
		return 0, 0, false
	}
	if format == BIFF8 {
		return int(binary.LittleEndian.Uint16(rgce[1:])) + 1, int(binary.LittleEndian.Uint16(rgce[3:])) + 1, true
	}
	if len(extra) < 4 {
		return 0, 0, false
	}
	return int(binary.LittleEndian.Uint32(rgce[1:])) + 1, int(binary.LittleEndian.Uint32(extra)) + 1, true
}

// AppendExp appends the tokens of a cell of a shared or array formula
// that starts at row and col.
func AppendExp(format Format, rgce, extra []byte, row, col int) ([]byte, []byte) {
	rgce = append(rgce, ptgExp)
	if format == BIFF8 {
		rgce = binary.LittleEndian.AppendUint16(rgce, uint16(row-1))
		return binary.LittleEndian.AppendUint16(rgce, uint16(col-1)), extra
	}
	return binary.LittleEndian.AppendUint32(rgce, uint32(row-1)), binary.LittleEndian.AppendUint32(extra, uint32(col-1))
}

// -- decoding ----------------------------------------------------------------

type tokenReader struct {
	b   []byte
	bad bool
}

func (r *tokenReader) take(n int) []byte {
	if n < 0 || n > len(r.b) {
		r.bad, r.b = true, nil
		return make([]byte, max(min(n, 16), 0))
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v
}

func (r *tokenReader) u8() int  { return int(r.take(1)[0]) }
func (r *tokenReader) u16() int { return int(binary.LittleEndian.Uint16(r.take(2))) }
func (r *tokenReader) u32() int { return int(binary.LittleEndian.Uint32(r.take(4))) }
func (r *tokenReader) f64() float64 {
	return math.Float64frombits(binary.LittleEndian.Uint64(r.take(8)))
}

func (r *tokenReader) chars(n int) string {
	b := r.take(2 * n)
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

// str8 reads a BIFF8 string of n characters, after its flags.
func (r *tokenReader) str8(n int) string {
	if r.u8()&1 != 0 {
		return r.chars(n)
	}
	b := r.take(n)
	u := make([]rune, len(b))
	for i, c := range b {
		u[i] = rune(c)
	}
	return string(u)
}

type tokenDecoder struct {
	cx          Context
	rows, cols  int
	code, extra tokenReader
	stack       []calc.Node
	depth       []int
}

// noNames stands in for a Context without Names and remembers what was
// asked of it.
type noNames struct{ asked string }

func (n *noNames) TokenSheet(int) (calc.SheetSpec, bool) {
	n.asked = "a sheet"
	return calc.SheetSpec{}, false
}

func (n *noNames) TokenName(int) (calc.SheetSpec, string, bool) {
	n.asked = "a defined name"
	return calc.SheetSpec{}, "", false
}

func (n *noNames) TokenExternName(int, int) (calc.SheetSpec, string, bool) {
	n.asked = "an external name"
	return calc.SheetSpec{}, "", false
}

func (n *noNames) TokenTable(int) (string, []string, bool) {
	n.asked = "a table"
	return "", nil, false
}

// Decode reads the tokens of a formula (rgce) and the data that follows
// them (rgcb). Tokens that only point at a shared or array formula are an
// error: see [ParseExp]. So is a formula that uses a sheet, a name or a
// table when cx.Names is nil.
func Decode(rgce, extra []byte, cx Context) (calc.Node, error) {
	var none *noNames
	if cx.Names == nil {
		none = &noNames{}
		cx.Names = none
	}
	d := &tokenDecoder{cx: cx, code: tokenReader{b: rgce}, extra: tokenReader{b: extra}}
	d.rows, d.cols = 1<<20, 1<<14
	if cx.Format == BIFF8 {
		d.rows, d.cols = 1<<16, 1<<8
	}
	d.cx.Origin.Row, d.cx.Origin.Column = max(cx.Origin.Row, 1), max(cx.Origin.Column, 1)
	for len(d.code.b) > 0 {
		if err := d.token(); err != nil {
			if none != nil && none.asked != "" {
				err = tokenError("the formula uses %s, and Context.Names is nil", none.asked)
			}
			return nil, err
		}
		if d.code.bad || d.extra.bad {
			return nil, tokenError("they end early")
		}
	}
	if len(d.stack) != 1 {
		return nil, tokenError("%d values are left where one is expected", len(d.stack))
	}
	return d.stack[0], nil
}

func (d *tokenDecoder) push(n calc.Node, depth int) {
	d.stack = append(d.stack, n)
	d.depth = append(d.depth, depth)
}

// pop removes the last n values and returns them with the depth of a node
// that holds them.
func (d *tokenDecoder) pop(n int) ([]calc.Node, int, error) {
	at := len(d.stack) - n
	if at < 0 || n < 0 {
		return nil, 0, tokenError("an operator lacks an operand")
	}
	args := slices.Clone(d.stack[at:])
	depth := 0
	for _, v := range d.depth[at:] {
		depth = max(depth, v)
	}
	d.stack, d.depth = d.stack[:at], d.depth[:at]
	limit := maxTokenDepth
	if d.cx.MaxDepth > 0 {
		limit = min(d.cx.MaxDepth, 1<<16)
	}
	if depth >= limit {
		return nil, 0, tokenError("the formula is nested too deeply")
	}
	return args, depth + 1, nil
}

// column splits a column field into the column, from 0, and its flags.
func (d *tokenDecoder) column(v int) (col int, colRel, rowRel bool) {
	mask := 0x3FFF
	if d.cx.Format == BIFF8 {
		mask = 0xFF
	}
	return v & mask, v&0x4000 != 0, v&0x8000 != 0
}

func (d *tokenDecoder) row() int {
	if d.cx.Format == BIFF8 {
		return d.code.u16()
	}
	return d.code.u32()
}

// corner turns stored fields into a position. With offset set, the relative
// halves count from the origin.
func (d *tokenDecoder) corner(row, field int, offset bool) calc.CellRef {
	col, colRel, rowRel := d.column(field)
	c := calc.CellRef{AbsRow: !rowRel, AbsColumn: !colRel}
	if offset && rowRel {
		row = (d.cx.Origin.Row - 1 + row) % d.rows // row is a two's complement offset
	}
	if offset && colRel {
		col = (d.cx.Origin.Column - 1 + col) % d.cols
	}
	c.Row, c.Column = row%d.rows+1, col%d.cols+1
	return c
}

func (d *tokenDecoder) ref(offset bool) *calc.RefNode {
	row := d.row()
	return &calc.RefNode{Shape: calc.RefCell, From: d.corner(row, d.code.u16(), offset)}
}

func (d *tokenDecoder) area(offset bool) *calc.RefNode {
	r1, r2 := d.row(), d.row()
	f1, f2 := d.code.u16(), d.code.u16()
	n := &calc.RefNode{Shape: calc.RefArea, From: d.corner(r1, f1, offset), To: d.corner(r2, f2, offset)}
	switch {
	case n.From.Row == 1 && n.To.Row == d.rows && n.From.AbsRow && n.To.AbsRow:
		n.Shape = calc.RefColumns
	case n.From.Column == 1 && n.To.Column == d.cols && n.From.AbsColumn && n.To.AbsColumn:
		n.Shape = calc.RefRows
	}
	return n
}

func (d *tokenDecoder) sheet() (calc.SheetSpec, error) {
	i := d.code.u16()
	s, ok := d.cx.Names.TokenSheet(i)
	if !ok {
		return s, tokenError("there is no sheet %d", i)
	}
	return s, nil
}

func (d *tokenDecoder) token() error {
	t := d.code.u8()
	// Operand tokens carry a class in bits 5 and 6; fold it away.
	if t >= 0x20 {
		t = t&0x1F | 0x20
	}
	switch {
	case t == ptgExp || t == ptgTbl:
		return tokenError("a shared formula or data table where an expression is expected")
	case t >= ptgAdd && t < ptgMissArg:
		var op calc.Op
		if t != ptgParen {
			op = tokenOps[t-ptgAdd]
		}
		switch {
		case t == ptgParen:
			x, depth, err := d.pop(1)
			if err != nil {
				return err
			}
			d.push(&calc.ParenNode{X: x[0]}, depth)
		case t >= ptgUplus:
			x, depth, err := d.pop(1)
			if err != nil {
				return err
			}
			d.push(&calc.UnaryNode{Op: op, X: x[0]}, depth)
		default:
			x, depth, err := d.pop(2)
			if err != nil {
				return err
			}
			d.push(&calc.BinaryNode{Op: op, X: x[0], Y: x[1]}, depth)
		}
	case t == ptgMissArg:
		d.push(&calc.MissingNode{}, 1)
	case t == ptgStr:
		var s string
		if d.cx.Format == BIFF8 {
			n := d.code.u8()
			s = d.code.str8(n)
		} else {
			s = d.code.chars(d.code.u16())
		}
		d.push(&calc.TextLit{Value: s}, 1)
	case t == ptgExtended:
		return d.extended()
	case t == ptgAttr:
		return d.attr()
	case t == ptgErr:
		b := byte(d.code.u8())
		e, ok := tokenErrors[b]
		if !ok {
			return tokenError("unknown error value %#x", b)
		}
		d.push(&calc.ErrorLit{Code: e}, 1)
	case t == ptgBool:
		d.push(&calc.BoolLit{Value: d.code.u8() != 0}, 1)
	case t == ptgInt:
		d.push(&calc.NumberLit{Value: float64(d.code.u16())}, 1)
	case t == ptgNum:
		v := d.code.f64()
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return tokenError("a constant is not a number")
		}
		d.push(&calc.NumberLit{Value: v}, 1)
	case t == ptgArray:
		return d.array()
	case t == ptgFunc:
		id := uint16(d.code.u16())
		f := ftabByID[id]
		if f == nil || f.min != f.max {
			return tokenError("unknown function %d", id)
		}
		return d.call(f.name, f.min)
	case t == ptgFuncVar:
		n := d.code.u8()
		id := uint16(d.code.u16())
		// The high bit, fCeFunc, makes the number one of a macro command
		// ([MS-XLS] 2.5.198.63), which no cell formula calls.
		if id&0x8000 != 0 {
			return tokenError("a call of macro command %d", id&0x7FFF)
		}
		if id == userFunction {
			return d.userCall(n)
		}
		f := ftabByID[id]
		if f == nil {
			return tokenError("unknown function %d", id)
		}
		return d.call(f.name, n)
	case t == ptgName:
		i := d.code.u32()
		sheet, name, ok := d.cx.Names.TokenName(i)
		if !ok {
			return tokenError("there is no name %d", i)
		}
		d.push(&calc.NameNode{Sheet: sheet, Name: name}, 1)
	case t == ptgNameX:
		s := d.code.u16()
		i := d.code.u32()
		sheet, name, ok := d.cx.Names.TokenExternName(s, i)
		if !ok {
			return tokenError("there is no external name %d", i)
		}
		d.push(&calc.NameNode{Sheet: sheet, Name: name}, 1)
	case t == ptgRef:
		d.push(d.ref(false), 1)
	case t == ptgArea:
		d.push(d.area(false), 1)
	case t == ptgRefN:
		d.push(d.ref(true), 1)
	case t == ptgAreaN:
		d.push(d.area(true), 1)
	case t == ptgRef3d || t == ptgArea3d:
		sheet, err := d.sheet()
		if err != nil {
			return err
		}
		var n *calc.RefNode
		if t == ptgRef3d {
			n = d.ref(d.cx.Use.relative())
		} else {
			n = d.area(d.cx.Use.relative())
		}
		n.Sheet = sheet
		d.push(n, 1)
	case t == ptgRefErr || t == ptgAreaErr:
		size := 6
		if d.cx.Format == BIFF8 {
			size = 4
		}
		if t == ptgAreaErr {
			size *= 2
		}
		d.code.take(size)
		d.push(&calc.ErrorLit{Code: calc.ErrorRef}, 1)
	case t == ptgRefErr3 || t == ptgAreaErr3:
		sheet, err := d.sheet()
		if err != nil {
			return err
		}
		size := 6
		if d.cx.Format == BIFF8 {
			size = 4
		}
		if t == ptgAreaErr3 {
			size *= 2
		}
		d.code.take(size)
		d.push(&calc.ErrorLit{Sheet: sheet, Code: calc.ErrorRef}, 1)
	// The mem tokens announce a reference expression that follows; they only
	// save the reader work.
	case t == ptgMemArea:
		d.code.take(4)
		d.code.take(2)
		var n int
		if d.cx.Format == BIFF8 {
			n = d.extra.u16() * 8
		} else {
			n = d.extra.u32() * 16
		}
		d.extra.take(n)
	case t == ptgMemErr || t == ptgMemNoMem:
		d.code.take(6)
	case t == ptgMemFunc:
		d.code.take(2)
	default:
		return tokenError("unknown token %#x", t)
	}
	return nil
}

func (d *tokenDecoder) call(name string, n int) error {
	args, depth, err := d.pop(n)
	if err != nil {
		return err
	}
	d.push(&calc.CallNode{Name: name, Args: args}, depth)
	return nil
}

// userCall builds a call by name: the first value is what is called.
func (d *tokenDecoder) userCall(n int) error {
	args, depth, err := d.pop(n)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return tokenError("a call names no function")
	}
	fn, args := args[0], args[1:]
	name, ok := fn.(*calc.NameNode)
	if !ok || !name.Sheet.IsZero() {
		d.push(&calc.InvokeNode{Fn: fn, Args: args}, depth)
		return nil
	}
	word, prefix := name.Name, ""
	for _, p := range [...]string{"_xlfn.", "_xlws.", "_xll."} {
		if len(word) > len(p) && strings.EqualFold(word[:len(p)], p) {
			rest := word[len(p):]
			prefix += word[:len(p)]
			word = rest
		}
	}
	if len(args) == 1 {
		switch {
		case strings.EqualFold(word, "SINGLE"):
			d.push(&calc.UnaryNode{Op: calc.OpImplicit, X: args[0]}, depth)
			return nil
		case strings.EqualFold(word, "ANCHORARRAY"):
			d.push(&calc.UnaryNode{Op: calc.OpSpill, X: args[0]}, depth)
			return nil
		}
	}
	d.push(&calc.CallNode{Name: word, Prefix: prefix, Args: args}, depth)
	return nil
}

func (d *tokenDecoder) extended() error {
	kind := d.code.u8()
	if kind != 0x19 || d.cx.Format == BIFF8 {
		return tokenError("unknown extended token %#x", kind)
	}
	// PtgList ([MS-XLSB] 2.5.98.52): a structured reference.
	d.code.take(2) // the extern sheet, for tables of other workbooks
	flags := d.code.u16()
	id := d.code.u32()
	first, last := d.code.u16(), d.code.u16()
	if flags&0x3000 != 0 {
		return tokenError("a reference to a table of another workbook or a deleted table")
	}
	name, columns, ok := d.cx.Names.TokenTable(id)
	if !ok {
		return tokenError("there is no table %d", id)
	}
	n := &calc.TableNode{Table: name}
	rows := flags >> 2 & 0x1F
	switch {
	case rows == tableAllRows:
		n.Items = calc.TableAll
	default:
		if rows&tableHeadRow != 0 {
			n.Items |= calc.TableHeaders
		}
		if rows&tableSumRow != 0 {
			n.Items |= calc.TableTotals
		}
		if rows&tableThisRow != 0 {
			n.Items |= calc.TableThisRow
		}
		if rows&0x04 != 0 && n.Items != 0 {
			n.Items |= calc.TableData
		}
	}
	if use := flags & 3; use != 0 {
		if first >= len(columns) || use == 2 && last >= len(columns) {
			return tokenError("table %d has no column %d", id, max(first, last))
		}
		n.First = columns[first]
		if use == 2 {
			n.Last = columns[last]
		}
	}
	d.push(n, 1)
	return nil
}

func (d *tokenDecoder) attr() error {
	kind := d.code.u8()
	switch {
	case kind&attrChoose != 0:
		d.code.take(2 * (d.code.u16() + 1))
	case kind&attrSum != 0:
		d.code.take(2)
		return d.call("SUM", 1)
	default:
		d.code.take(2)
	}
	return nil
}

func (d *tokenDecoder) array() error {
	var rows, cols int
	if d.cx.Format == BIFF8 {
		d.code.take(7)
		cols = d.extra.u8() + 1
		rows = d.extra.u16() + 1
	} else {
		d.code.take(14)
		rows, cols = d.extra.u32(), d.extra.u32()
	}
	// Every element takes at least two bytes.
	if rows <= 0 || cols <= 0 || rows > len(d.extra.b) || cols > len(d.extra.b) || rows*cols > len(d.extra.b)/2 {
		return tokenError("an array constant of %d by %d", rows, cols)
	}
	a := &calc.ArrayLit{Rows: rows, Columns: cols, Elems: make([]calc.Node, 0, rows*cols)}
	for range rows * cols {
		kind := d.extra.u8()
		var v calc.Node
		if d.cx.Format == BIFF8 {
			switch kind {
			case 0x00:
				d.extra.take(8)
				v = &calc.TextLit{}
			case 0x01:
				v = &calc.NumberLit{Value: d.extra.f64()}
			case 0x02:
				n := d.extra.u16()
				v = &calc.TextLit{Value: d.extra.str8(n)}
			case 0x04:
				v = &calc.BoolLit{Value: d.extra.u8() != 0}
				d.extra.take(7)
			case 0x10:
				v = &calc.ErrorLit{Code: tokenErrors[byte(d.extra.u8())]}
				d.extra.take(7)
			}
		} else {
			switch kind {
			case 0:
				v = &calc.NumberLit{Value: d.extra.f64()}
			case 1:
				v = &calc.TextLit{Value: d.extra.chars(d.extra.u16())}
			case 2:
				v = &calc.BoolLit{Value: d.extra.u8() != 0}
			case 4:
				v = &calc.ErrorLit{Code: tokenErrors[byte(d.extra.u8())]}
				d.extra.take(3)
			}
		}
		if v == nil {
			return tokenError("an array constant holds an unknown value")
		}
		if e, ok := v.(*calc.ErrorLit); ok && e.Code == 0 {
			return tokenError("an array constant holds an unknown error")
		}
		a.Elems = append(a.Elems, v)
	}
	d.push(a, 1)
	return nil
}
