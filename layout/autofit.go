package layout

// Autofit says whether the autofit of the text of a shape (ECMA-376 Part 1,
// 21.1.2.1) is taken from the file or worked out.
type Autofit uint8

const (
	// AutofitStoredFirst uses what the file records and works out what it does
	// not: a text set to shrink that has no stored scale is shrunk until it
	// fits, and a shape set to fit its text is made as tall as the text needs
	// where its stored height differs from that by more than a point.
	// Shapes with text that runs down them, or in several columns, keep their
	// height.
	AutofitStoredFirst Autofit = iota
	// AutofitStored uses only what the file records; text may overflow.
	AutofitStored
	// AutofitComputed works the scale of a text set to shrink, and the height
	// of a shape set to fit its text, out again, whatever the file records.
	AutofitComputed
)
