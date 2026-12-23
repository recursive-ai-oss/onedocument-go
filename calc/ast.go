package calc

// Node is one node of a parsed formula. The concrete types are *NumberLit,
// *TextLit, *BoolLit, *ErrorLit, *ArrayLit, *MissingNode, *RefNode, *NameNode,
// *TableNode, *PathNode, *UnaryNode, *BinaryNode, *ParenNode, *CallNode and *InvokeNode.
//
// A tree returned by [Parse] must not be changed; functions that rewrite a
// formula return new nodes and share the unchanged ones. Trees may also be
// built by hand, for example when decoding a binary formula format: leave
// Pos zero.
type Node interface {
	// Position returns where the node was found in the parsed text.
	Position() Pos
	node()
}

// Pos is the half-open byte range of a node in the text given to [Parse].
type Pos struct{ Start, End int }

// Position returns p.
func (p Pos) Position() Pos { return p }

func (Pos) node() {}

// Formula is a parsed formula.
type Formula struct {
	// Root is the expression.
	Root Node
	// Array marks a legacy array formula, written {=...}, which is entered
	// over a fixed block of cells.
	Array bool
	// read is how the text was written, for [AsRead]; nil for a tree built or rewritten by a program.
	read *spelling
}

type spelling struct {
	root   Node   // the tree the text gave
	text   string // the expression, without '=' or {=}
	r1c1   bool
	origin Cell
	sep    Separators
	stored bool // the text holds the prefixes files use
}

// NumberLit is a number written in the formula.
type NumberLit struct {
	Pos
	Value float64
}

// TextLit is a text constant.
type TextLit struct {
	Pos
	Value string
}

// BoolLit is TRUE or FALSE.
type BoolLit struct {
	Pos
	Value bool
}

// ErrorLit is an error constant. Sheet is set for references to deleted
// cells of a named sheet, written Sheet1!#REF!. Cells is set for references
// whose sheet was deleted, written #REF!A3: the cells pointed at, with a zero
// Sheet. The value is the error either way.
type ErrorLit struct {
	Pos
	Sheet SheetSpec
	Code  ErrorCode
	Cells *RefNode
}

// ArrayLit is an array constant such as {1,2;3,4}. Elems holds Rows*Columns
// literals row by row, each a *NumberLit, *TextLit, *BoolLit or *ErrorLit.
type ArrayLit struct {
	Pos
	Rows, Columns int
	Elems         []Node
}

// MissingNode is an argument left empty, as the second one in F(1,,3).
type MissingNode struct{ Pos }

// SheetSpec is the part of a reference before the '!'. The zero value means
// the formula's own sheet.
type SheetSpec struct {
	// Path and Book identify another workbook: the text between the brackets
	// (a file name, or the number files store) and anything written before
	// the opening bracket. Both are empty for the formula's own workbook.
	Path, Book string
	// First is the sheet name, and Last the final sheet of a 3-D reference
	// such as Jan:Dec!A1.
	First, Last string
}

// IsZero reports whether the spec names no workbook and no sheet.
func (s SheetSpec) IsZero() bool { return s == SheetSpec{} }

// CellRef is one corner of a reference. Row and Column are numbered from 1 and
// are always the position referred to from where the formula sits; the Abs
// flags say which parts stay put when the formula is copied.
type CellRef struct {
	Row, Column       int
	AbsRow, AbsColumn bool
}

// RefShape says which form a reference has.
type RefShape uint8

// The forms of a reference.
const (
	RefCell    RefShape = iota // A1
	RefArea                    // A1:B2
	RefRows                    // 1:3
	RefColumns                 // A:C
)

// TrimMode is the trim-reference operator of an area, which drops blank rows
// and columns at its edges.
type TrimMode uint8

// The trim modes.
const (
	TrimNone     TrimMode = iota
	TrimLeading           // A1.:B2
	TrimTrailing          // A1:.B2
	TrimBoth              // A1.:.B2
)

// RefNode is a reference to cells. A RefCell uses From only; RefRows ignores
// the columns and RefColumns the rows of From and To.
type RefNode struct {
	Pos
	Sheet    SheetSpec
	Shape    RefShape
	Trim     TrimMode
	From, To CellRef
}

// NameNode is a defined name, or a name bound by LET or LAMBDA.
type NameNode struct {
	Pos
	Sheet SheetSpec // sheet-scoped or external names
	Name  string
	// Optional marks an optional LAMBDA parameter, written [name].
	Optional bool
}

// TableItems selects the rows of a structured reference.
type TableItems uint8

// The item specifiers of a structured reference. No item means the data rows.
const (
	TableAll     TableItems = 1 << iota // [#All]
	TableData                           // [#Data]
	TableHeaders                        // [#Headers]
	TableTotals                         // [#Totals]
	TableThisRow                        // [#This Row] or @
)

// TableNode is a structured reference such as Sales[[#This Row],[Price]].
type TableNode struct {
	Pos
	Sheet SheetSpec // another workbook
	// Table is the table's name, or "" inside the table itself.
	Table string
	Items TableItems
	// First and Last are column names. Both are empty when no column is
	// named; Last is empty for a single column.
	First, Last string
}

// PathNode is a dotted member path such as order.customer.name. It exists
// only in the template dialect ([WithTemplates]).
type PathNode struct {
	Pos
	Parts []string
}

// Op is an operator.
type Op uint8

// The operators. OpNegate to OpSpill are unary, the others binary.
const (
	OpAdd       Op = iota + 1 // +
	OpSub                     // -
	OpMul                     // *
	OpDiv                     // /
	OpPow                     // ^
	OpConcat                  // &
	OpEq                      // =
	OpNe                      // <>
	OpLt                      // <
	OpLe                      // <=
	OpGt                      // >
	OpGe                      // >=
	OpRange                   // :
	OpIntersect               // space
	OpUnion                   // ,
	OpNegate                  // prefix -
	OpPlus                    // prefix +
	OpPercent                 // postfix %
	OpImplicit                // prefix @, stored as SINGLE
	OpSpill                   // postfix #, stored as ANCHORARRAY
)

var opText = [...]string{"", "+", "-", "*", "/", "^", "&", "=", "<>", "<", "<=", ">", ">=", ":", " ", ",", "-", "+", "%", "@", "#"}

// String returns the operator as written.
func (o Op) String() string {
	if int(o) < len(opText) {
		return opText[o]
	}
	return "?"
}

// UnaryNode is an operator with one operand.
type UnaryNode struct {
	Pos
	Op Op
	X  Node
}

// BinaryNode is an operator with two operands.
type BinaryNode struct {
	Pos
	Op   Op
	X, Y Node
}

// ParenNode is an expression in parentheses. It is kept because it matters: it
// makes ',' a union and it turns off the near-zero rounding of an outermost
// subtraction.
type ParenNode struct {
	Pos
	X Node
}

// CallNode is a call of a function by name. The name is kept without the
// prefixes files use (_xlfn. and the like). It may also name a lambda bound
// by LET, LAMBDA or a defined name.
type CallNode struct {
	Pos
	Name string
	// Prefix is the file prefix the name was read with, "" when it had none.
	Prefix string
	Args   []Node
}

// InvokeNode applies the value of an expression to arguments, as in
// LAMBDA(x,x+1)(2).
type InvokeNode struct {
	Pos
	Fn   Node
	Args []Node
}

// Walk calls visit for n and then, unless visit returned false, for each of
// its children in source order.
func Walk(n Node, visit func(Node) bool) {
	// An explicit stack, so that a deeply nested tree built by hand cannot
	// exhaust the goroutine stack.
	stack := []Node{n}
	for len(stack) > 0 {
		n = stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == nil || !visit(n) {
			continue
		}
		switch n := n.(type) {
		case *ArrayLit:
			stack = appendReversed(stack, n.Elems)
		case *UnaryNode:
			stack = append(stack, n.X)
		case *BinaryNode:
			stack = append(stack, n.Y, n.X)
		case *ParenNode:
			stack = append(stack, n.X)
		case *CallNode:
			stack = appendReversed(stack, n.Args)
		case *InvokeNode:
			stack = appendReversed(stack, n.Args)
			stack = append(stack, n.Fn)
		}
	}
}

func appendReversed(stack, nodes []Node) []Node {
	for i := len(nodes) - 1; i >= 0; i-- {
		stack = append(stack, nodes[i])
	}
	return stack
}
