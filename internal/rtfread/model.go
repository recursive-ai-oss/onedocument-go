// Package rtfread reads RTF into a model of what it shows: sections, stories,
// paragraphs, tables and formatting, which the conversions start from.
package rtfread

import "recursiveai.org/go/onedocument/diag"

// Color is an entry of the colour table. Set is false for the automatic one.
type Color struct {
	R, G, B uint8
	Set     bool
}

// Font is an entry of the font table.
type Font struct {
	ID            int
	Name, Alt     string
	Charset       int // -1 when not stated
	CodePage      int // 0 when the document's applies
	Family, Pitch string
}

// Border is one line of a border; an empty Style is no border.
type Border struct {
	Style        string // a WordprocessingML border style
	Width, Space int    // twips
	Color        int
}

// Borders are the sides of a paragraph, table or cell.
type Borders struct {
	Top, Left, Bottom, Right, Between, InsideH, InsideV Border
}

// CharProps is character formatting. The zero value is not the default:
// see defaultChar.
type CharProps struct {
	Bold, Italic, Strike, DoubleStrike, Caps, SmallCaps, Hidden bool
	Outline, Shadow, Emboss, Imprint, RTL                       bool
	Underline                                                   string // a WordprocessingML value, or ""
	UnderlineColor                                              int
	Vertical                                                    int8 // 1 superscript, -1 subscript
	Position                                                    int  // half-points
	Spacing                                                     int  // twips
	Scale                                                       int  // percent
	Kern, Size                                                  int  // half-points
	Font                                                        int  // -1 for the default font
	Color, Highlight, Back                                      int  // colour table indexes
	Lang                                                        int  // a Windows language identifier
	Style                                                       int  // \cs, or -1
	Border                                                      Border

	Inserted, Deleted    bool
	InsAuthor, DelAuthor int
	InsTime, DelTime     uint32
}

// Tab is a tab stop.
type Tab struct {
	Pos           int
	Align, Leader string
}

// ParaProps is paragraph formatting.
type ParaProps struct {
	Style                      int // \s
	Align                      string
	Left, Right, First         int
	Before, After              int
	Line                       int
	LineMultiple               bool
	KeepNext, Keep, PageBefore bool
	NoWidow, Widow             bool // as stated by the paragraph
	Contextual, RTL            bool
	BeforeAuto, AfterAuto      bool
	Outline                    int // -1 for body text
	Borders                    Borders
	Fill                       int
	Tabs                       []Tab
	List, Level                int
	InTable                    bool
	Itap                       int
}

// Kind is what an [Inline] is.
type Kind uint8

const (
	Text Kind = iota + 1
	TabChar
	LineBreak
	PageBreak
	ColumnBreak
	NoBreakHyphen
	SoftHyphen
	PictureItem
	FieldBegin
	InstrText
	FieldSeparate
	FieldEnd
	BookmarkStart
	BookmarkEnd
	CommentStart
	CommentEnd
	CommentRef
	NoteRef
	NoteMark
	Math
	ListText // the label an older program wrote into the text
	Placeholder
)

// Inline is one piece of a paragraph.
type Inline struct {
	Kind  Kind
	Text  string // the text, instruction, bookmark name or math XML
	Plain string // the characters of math
	Props CharProps

	Picture       *Picture
	Note          *Note
	Comment       int // index into Document.Comments
	Locked, Dirty bool
}

// Picture is an image with the size it is shown at.
type Picture struct {
	Data   []byte
	Format string // png, jpeg, emf, wmf or bmp
	Width  int64  // EMU
	Height int64
	// Crop is the part cut off each side, left, top, right and bottom, in
	// thousandths of a percent.
	Crop        [4]int
	Description string
}

// Block is a paragraph or a table.
type Block struct {
	Para  *Paragraph
	Table *Table
}

// Paragraph is a paragraph and the formatting of its mark.
type Paragraph struct {
	Props   ParaProps
	Mark    CharProps
	Inlines []Inline
}

// CellDef is what \cellx and the words before it say of one cell.
type CellDef struct {
	Right                             int
	MergeFirst, Merge, VFirst, VMerge bool
	VAlign                            string
	Fill                              int
	Borders                           Borders
}

// RowDef is the definition of a table row.
type RowDef struct {
	Left, Gap         int
	Align             string
	Header, CantSplit bool
	Height            int // negative for exactly
	RTL               bool
	Borders           Borders
	Cells             []CellDef
}

// Row is a table row.
type Row struct {
	Def   RowDef
	Cells [][]Block
}

// Table is a run of rows.
type Table struct{ Rows []Row }

// Note is a footnote or endnote.
type Note struct {
	Endnote bool
	Blocks  []Block
}

// Comment is an annotation.
type Comment struct {
	Ref              string
	Author, Initials string
	Time             uint32
	Blocks           []Block
	Started, Ended   bool // its range was marked in the text
}

// SectionProps is the formatting of a section. Sizes are twips.
type SectionProps struct {
	Break                     string // "", continuous, nextColumn, evenPage or oddPage
	Width, Height             int
	Left, Right, Top, Bottom  int
	Header, Footer, Gutter    int
	Landscape, TitlePage, RTL bool
	Columns, ColumnSpace      int
	ColumnWidths, ColumnGaps  []int
	LineBetween               bool
	PageStart                 int
	Restart                   bool
	PageFormat                string
	VAlign                    string

	has    [4]bool // which margins the section states
	column int     // the column \colno names
}

// Kinds of header and footer.
const (
	DefaultHeader = iota
	FirstHeader
	EvenHeader
)

// Section is a section with its headers and footers.
type Section struct {
	Props            SectionProps
	Headers, Footers [3]*Note // nil for none
	Blocks           []Block
}

// Style is an entry of the style sheet.
type Style struct {
	ID            int
	Character     bool
	Name          string
	BasedOn, Next int // -1 when not stated
	Para          ParaProps
	Char          CharProps
}

// Level is one level of a list.
type Level struct {
	Format      string // a WordprocessingML number format
	Text        string // with %1 to %9 for the level numbers
	Start       int
	Align       string
	Follow      string // tab, space or nothing
	Left, First int
	Char        CharProps
}

// List is a list of the list table.
type List struct {
	ID     int
	Levels []Level
}

// Override is an entry of the list override table, which paragraphs name
// with \ls.
type Override struct {
	LS, List int
	Start    map[int]int // by level
}

// Info is the information group. Times are zero when absent.
type Info struct {
	Title, Subject, Author, Keywords, Comment, Operator, Category, Company, Manager string
	Created, Revised                                                                [5]int // year, month, day, hour, minute
}

// Document is what a file holds.
type Document struct {
	Fonts       []*Font
	FontByID    map[int]*Font
	DefaultFont int
	Colors      []Color
	Styles      []*Style
	Lists       []*List
	Overrides   map[int]*Override
	Authors     []string
	Sections    []*Section
	Comments    []*Comment
	Info        Info
	Page        Page

	Lang                         int
	DefaultTab                   int
	FacingPages, MirrorMargins   bool
	TrackRevisions, WidowControl bool

	Defects []diag.Defect
	Losses  *diag.LossReport
}

// Color returns the colour of a table index as six hexadecimal digits, or ""
// for the automatic colour and unknown indexes.
func (d *Document) Color(i int) string {
	if i < 0 || i >= len(d.Colors) || !d.Colors[i].Set {
		return ""
	}
	c := d.Colors[i]
	const hex = "0123456789ABCDEF"
	return string([]byte{hex[c.R>>4], hex[c.R&15], hex[c.G>>4], hex[c.G&15], hex[c.B>>4], hex[c.B&15]})
}

// FontName returns the name of the font of a run, or "".
func (d *Document) FontName(id int) string {
	if id < 0 {
		id = d.DefaultFont
	}
	if f := d.FontByID[id]; f != nil {
		return f.Name
	}
	return ""
}
