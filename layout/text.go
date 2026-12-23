package layout

// Align is how the lines of a paragraph sit between its indents. Start and end
// follow the direction of the paragraph.
type Align uint8

// The alignments.
const (
	AlignStart Align = iota
	AlignCenter
	AlignEnd
	// AlignJustify spreads every line but the last between the indents.
	AlignJustify
	// AlignDistribute spreads every line, between characters.
	AlignDistribute
)

// TabKind says how text sits at a tab stop.
type TabKind uint8

// The tab kinds.
const (
	TabStart TabKind = iota
	TabCenter
	TabEnd
	TabDecimal
	// TabBar draws a bar and is not a stop text moves to.
	TabBar
	// TabClear removes a stop and is ignored here.
	TabClear
)

// Tab is a tab stop, measured from the start edge of the text area.
type Tab struct {
	Position Length
	Kind     TabKind
	// Leader is "", "dot", "hyphen", "underscore", "heavy" or "middleDot".
	Leader string
}

// SpacingRule says how [LineSpacing] is read.
type SpacingRule uint8

// The spacing rules.
const (
	// SpacingMultiple scales the height of the text by Multiple/240.
	SpacingMultiple SpacingRule = iota
	// SpacingAtLeast makes a line at least Height tall.
	SpacingAtLeast
	// SpacingExactly makes a line Height tall.
	SpacingExactly
)

// LineSpacing is the height of the lines of a paragraph. The zero value is
// single spacing.
type LineSpacing struct {
	Rule SpacingRule
	// Multiple is in 240ths of a line; zero is one line.
	Multiple int
	Height   Length
}

// Style is how a piece of text looks. The zero value is Times New Roman at 10
// points.
type Style struct {
	// Font, HighFont, EastAsiaFont and ComplexFont are the families for ASCII,
	// other characters, East Asian and complex script characters. An empty one
	// is Font, and an empty Font is Times New Roman.
	Font, HighFont, EastAsiaFont, ComplexFont string
	// EastAsiaHint gives characters that both Western and East Asian fonts
	// have to the East Asian one.
	EastAsiaHint bool
	// Size is the em size; zero is 10 points. SizeComplex is that of complex
	// script characters; zero is Size.
	Size, SizeComplex Length
	Bold, Italic      bool
	// BoldComplex and ItalicComplex apply to complex script characters.
	BoldComplex, ItalicComplex bool
	// Complex treats every character as complex script.
	Complex         bool
	Caps, SmallCaps bool
	// LetterSpacing is added after every character.
	LetterSpacing Length
	// Scale is the horizontal scale in percent; zero is 100.
	Scale int
	// Raise moves the text up, or down when negative.
	Raise Length
	// Superscript and Subscript draw the text smaller and off the baseline.
	Superscript, Subscript bool
	// Kern is the smallest size that is kerned; zero kerns nothing.
	Kern     Length
	Language string

	// What follows is for painting and does not move text. Colours are RRGGBB,
	// "" for the default.
	Color, Underline, UnderlineColor, Highlight, Fill string
	Strike, DoubleStrike                              bool
}

// SpanKind says what a [Span] holds.
type SpanKind uint8

// The span kinds.
const (
	TextSpan SpanKind = iota
	TabSpan
	LineBreakSpan
	PageBreakSpan
	ColumnBreakSpan
	// ObjectSpan is a box of Width by Height that sits on the baseline, and
	// reaches Depth below it.
	ObjectSpan
)

// Span is a piece of a paragraph. In Text, U+00AD is an optional hyphen and
// U+2011 a hyphen that no line breaks at.
type Span struct {
	Kind SpanKind
	Text string
	// Style is how the span looks; nil is the zero [Style].
	Style         *Style
	Width, Height Length
	// Depth is how far an object reaches below the baseline, under the Height
	// above it.
	Depth Length
	// Source and Start are the caller's: they come back on the [Run] drawn from
	// the span, Start counted on by the characters before it in the span.
	Source any
	Start  int
}

// LabelSuffix is what follows a list label.
type LabelSuffix uint8

// The suffixes.
const (
	SuffixTab LabelSuffix = iota
	SuffixSpace
	SuffixNothing
	// SuffixIndent puts the text at the hanging indent, or right after a label
	// that reaches past it.
	SuffixIndent
)

// Label is the number or bullet before the first line of a paragraph.
type Label struct {
	Text  string
	Style *Style
	// Align puts the label's start, centre or end where the first line starts.
	Align  Align
	Suffix LabelSuffix
}

// Paragraph is the input of the text core: a paragraph of styled text and how
// to set it. It knows nothing of pages.
type Paragraph struct {
	Spans []Span
	// Mark is the formatting of the paragraph mark: it gives an empty
	// paragraph its height and counts in that of the last line. Nil is no mark
	// of its own, so that text alone decides the height of its lines.
	Mark  *Style
	Label *Label

	Align       Align
	RightToLeft bool
	// IndentStart and IndentEnd narrow every line; FirstLine is added to the
	// start of the first and is negative for a hanging indent.
	IndentStart, IndentEnd, FirstLine Length
	// Tabs are the tab stops; TabInterval spaces the default stops after the
	// last of them, zero meaning half an inch.
	Tabs        []Tab
	TabInterval Length
	// TabsWithinWidth keeps stops of the paragraph within the width the
	// lines are set in, as Word 2013 and later do: a start stop past it ends
	// the line, and any other past it ends its text there.
	TabsWithinWidth bool
	Spacing         LineSpacing
	// GridPitch makes every line a whole number of pitches tall.
	GridPitch Length
	// BreakAnywhere lets a line end between any two characters.
	BreakAnywhere bool
	// NoExpandBeforeBreak leaves a justified line that ends in a line break
	// unspread.
	NoExpandBeforeBreak bool
	// OfficeBrackets breaks lines beside the brackets ( ) [ ] { } as Word and
	// PowerPoint do, where the Unicode algorithm (UAX #14) differs: a line may
	// end at a space before a closing bracket or after an opening one, and may
	// not end between a closing bracket and an opening one that follows it
	// directly.
	OfficeBrackets bool
}
