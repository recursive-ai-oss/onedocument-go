package chart

import (
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
)

// Chart is one chart.
type Chart struct {
	// Extended reports a cx:chartSpace rather than a c:chartSpace.
	Extended bool
	// Title is nil for a chart without a title element.
	Title *Title
	// Legend is nil for a chart without a legend.
	Legend *Legend
	// Blanks says how missing values are plotted.
	Blanks Blanks
	// PlotLayout places the plot area by hand; nil leaves it to the layout.
	PlotLayout *ManualLayout
	// AreaFormat and PlotFormat are the formatting of the chart area and of
	// the plot area; nil where the part says nothing.
	AreaFormat, PlotFormat *Format
	// Text is the text formatting of the whole chart.
	Text *TextFormat
	// Groups are the chart types drawn in the plot area, in the order of the
	// part: one for an ordinary chart, more for a combination.
	Groups []*Group
	// Axes are the axes, in the order of the part.
	Axes []*Axis
	// Style is the built-in chart style number of c:style, 1 to 48, or 0 when
	// the part names none. The chart style part of the file, when there is one,
	// goes before it; see [Chart.SetStyleParts].
	Style int
	// Date1904 reports that the serial numbers of dates count from 1904.
	Date1904 bool
	// AutoTitleDeleted reports that the automatic title was removed.
	AutoTitleDeleted bool
	// DataTable reports that the chart asks for a data table below the plot,
	// which is drawn under charts with a category axis.
	DataTable bool
	// Table is the borders and keys of the data table; nil with DataTable set
	// shows all of them.
	Table *DataTable
	// ColorMap is the colour map the chart overrides the host's with, or the
	// host's own after [Find]; nil is the default map.
	ColorMap *drawing.ColorMap
	// Theme is the theme colours, fonts and formats are taken from: the
	// host's, with the chart's override over it. [Find] fills it. A nil Theme
	// stands for the Office theme.
	Theme *drawing.ThemeStyles

	parts styleParts
	doc   *markup.Document
	refs  []*cacheRef
}

// DataTable is the formatting of a data table (ECMA-376 Part 1, 21.2.2.54).
type DataTable struct {
	// HorizontalBorder and VerticalBorder rule the cells apart, Outline frames
	// the table and Keys shows the legend key of each series before its name.
	HorizontalBorder, VerticalBorder, Outline, Keys bool
	Format                                          *Format
	Text                                            *TextFormat
}

// Type is the kind of a [Group].
type Type string

// The chart types. Those after Surface occur in extended charts only.
const (
	Bar        Type = "bar" // horizontal bars
	Column     Type = "column"
	Line       Type = "line"
	Area       Type = "area"
	Pie        Type = "pie"
	Doughnut   Type = "doughnut"
	OfPie      Type = "ofPie" // pie of pie, or bar of pie
	Scatter    Type = "scatter"
	Bubble     Type = "bubble"
	Radar      Type = "radar"
	Stock      Type = "stock"
	Surface    Type = "surface"
	Waterfall  Type = "waterfall"
	Sunburst   Type = "sunburst"
	Treemap    Type = "treemap"
	Histogram  Type = "histogram"
	Pareto     Type = "pareto"
	BoxWhisker Type = "boxWhisker"
	Funnel     Type = "funnel"
	RegionMap  Type = "regionMap" // drawn as a placeholder
	Unknown    Type = "unknown"
)

// Grouping says how the series of a group share a category.
type Grouping string

// The groupings. Clustered bars are [Standard].
const (
	Standard       Grouping = "standard"
	Stacked        Grouping = "stacked"
	PercentStacked Grouping = "percentStacked"
)

// Group is one chart-type element of a classic chart, or the series of one
// layout of an extended chart.
type Group struct {
	Type   Type
	ThreeD bool // a 3-D element; it is drawn flat
	// Grouping is [Standard] unless the part stacks the series.
	Grouping   Grouping
	VaryColors bool // every point has its own colour
	// GapWidth is the space between categories in percent of a bar's width,
	// and Overlap how far the bars of a category cover each other, -100 to 100.
	GapWidth, Overlap int
	// FirstSliceAngle is where the first slice of a pie starts, in degrees
	// clockwise from the top; HoleSize the hole of a doughnut and BubbleScale
	// the size of bubbles, both in percent.
	FirstSliceAngle, HoleSize, BubbleScale int
	// Style is the scatter or radar style.
	Style                    ChartStyle
	UpDownBars, HighLowLines bool
	DropLines, SeriesLines   bool
	// Markers reports that a line chart shows markers.
	Markers bool
	// Wireframe reports a surface drawn as lines.
	Wireframe bool
	// UpBars and DownBars format the up and down bars.
	UpBars, DownBars *Format
	// LineFormat formats the high-low and drop lines.
	LineFormat *Format
	// Secondary reports a group plotted against a second pair of axes.
	Secondary bool
	AxisIDs   []int
	Labels    *Labels
	Series    []*Series
	// Of-pie settings: BarOfPie for a bar beside the pie rather than a second
	// pie, SplitType one of "auto", "cust", "percent", "pos" or "val",
	// SplitPos its argument, CustomSplit the points of a custom split and
	// SecondSize the size of the second plot in percent of the first.
	BarOfPie    bool
	SplitType   string
	SplitPos    float64
	CustomSplit []int
	SecondSize  int
	// SizeByWidth reports that a bubble's width, not its area, stands for its
	// size.
	SizeByWidth bool
	// Bands override the formatting of the bands of a surface chart, by the
	// index of the band from the lowest.
	Bands []*DataPoint
	// BinCount and BinSize set the bins of a histogram; 0 is automatic.
	BinCount                        int
	BinSize                         float64
	Underflow, Overflow             drawing.Opt[float64]
	IntervalClosedLeft              bool
	MeanMarker, MeanLine, Outliers  bool
	InnerPoints, ExclusiveQuartiles bool
	ConnectorLines                  bool
	ParetoFormat                    *Format
}

// Series is one series of a group.
type Series struct {
	Index, Order int
	// Name is the text of the series name; HasName reports that it has one.
	Name    string
	HasName bool
	// NameRef is the formula the name is cached from, or "".
	NameRef string
	// Categories and Values are the data of a series against a category axis;
	// XValues, Values and BubbleSizes that of scatter and bubble series. A nil
	// Data is absent.
	Categories, XValues, Values, BubbleSizes *Data
	Format                                   *Format
	Marker                                   *Marker
	Smooth                                   bool
	Explosion                                int // percent of the radius
	InvertIfNegative                         bool
	Labels                                   *Labels
	Points                                   []*DataPoint
	Trendlines                               []*Trendline
	ErrorBars                                []*ErrorBars
}

// Data is a cached list of values. A numeric list is in Numbers, with NaN for
// a point that is missing or #N/A; a textual one is in Texts, with "" for a
// missing point.
type Data struct {
	// Ref is the formula the values are cached from; "" for literal values.
	Ref        string
	Numeric    bool
	Numbers    []float64
	Texts      []string
	FormatCode string
	// Levels are the outer levels of multi-level categories, the innermost
	// first; Texts is the innermost level.
	Levels [][]string
}

// Len is the number of points.
func (d *Data) Len() int {
	switch {
	case d == nil:
		return 0
	case d.Numeric:
		return len(d.Numbers)
	}
	return len(d.Texts)
}

// Format is the fill and line of a part of a chart.
type Format struct {
	// Fill has the kind NoneFill where the part says nothing about the fill.
	Fill drawing.Fill
	// Line is meaningful when HasLine is set.
	Line    drawing.Line
	HasLine bool
}

// DataPoint overrides the formatting of one point of a series.
type DataPoint struct {
	Index     int
	Explosion drawing.Opt[int]
	// Subtotal marks a total of a waterfall.
	Subtotal         bool
	Format           *Format
	Marker           *Marker
	InvertIfNegative bool
}

// Marker is the marker of a line, scatter or radar series.
type Marker struct {
	// Symbol is a symbol of ST_MarkerStyle, such as "square" or "none"; "" is
	// automatic.
	Symbol string
	Size   int // points, 2 to 72
	Format *Format
}

// Labels are the data labels of a group or a series.
type Labels struct {
	Deleted                              bool
	Value, Category, SeriesName, Percent bool
	LegendKey, BubbleSize                bool
	Position, FormatCode, Separator      string
	Format                               *Format
	Text                                 *TextFormat
	// Points override the label of single points.
	Points []*PointLabel
}

// PointLabel overrides the data label of one point.
type PointLabel struct {
	Index int
	Labels
	// Rich is text typed in place of the generated label.
	Rich   string
	Layout *ManualLayout
}

// Trendline is a fitted line of a series.
type Trendline struct {
	// Type is "linear", "log", "exp", "power", "poly" or "movingAvg".
	Type   string
	Name   string
	Order  int // of a polynomial
	Period int // of a moving average
	// Forward and Backward extend the line, in categories or x units.
	Forward, Backward float64
	Intercept         drawing.Opt[float64]
	ShowEquation      bool
	ShowRSquared      bool
	Format            *Format
}

// ErrorBars are the error bars of a series in one direction.
type ErrorBars struct {
	Direction string // "x" or "y"
	BarType   string // "both", "plus" or "minus"
	// ValueType is "fixedVal", "percentage", "stdDev", "stdErr" or "cust".
	ValueType   string
	Value       float64
	Plus, Minus []float64 // custom amounts
	EndCap      bool
	Format      *Format
}

// Title is a chart or axis title.
type Title struct {
	// Text is the paragraphs joined by line feeds. It is "" for an automatic
	// title.
	Text    string
	Ref     string
	Overlay bool
	Layout  *ManualLayout
	// Font is the text formatting of the title.
	Font   *TextFormat
	Format *Format
}

// Legend is the legend of a chart.
type Legend struct {
	// Position is where the legend stands: [LegendRight], [LegendLeft],
	// [LegendTop], [LegendBottom] or [LegendTopRight].
	Position       LegendPosition
	Overlay        bool
	DeletedEntries []int
	Layout         *ManualLayout
	Format         *Format
	Text           *TextFormat
}

// ManualLayout places a part by hand, in fractions of the chart.
type ManualLayout struct {
	// Inner is set when the box of a plot area excludes its tick labels.
	Inner               bool
	X, Y, Width, Height drawing.Opt[float64]
	// XFactor and YFactor report positions relative to the automatic ones
	// rather than to the edge of the chart.
	XFactor, YFactor bool
	// WidthIsRight and HeightIsBottom report that Width and Height give the
	// right and bottom edges.
	WidthIsRight, HeightIsBottom bool
}

// TextFormat is what a part says about its text; unset properties are
// inherited.
type TextFormat struct {
	Size         drawing.Opt[float64] // points
	Bold, Italic drawing.Opt[bool]
	Color        drawing.Color
	// Font is a typeface, or a theme reference such as "+mn-lt".
	Font     string
	Rotation drawing.Opt[drawing.Angle]
}

// Axis is one axis.
type Axis struct {
	ID int
	// Kind is "category", "value", "date" or "series".
	Kind string
	// Position is the side the axis stands on.
	Position    AxisPosition
	CrossAxisID int
	// Crosses is where the axis crosses the other one; CrossesAt, when set,
	// overrides it.
	Crosses   Crossing
	CrossesAt drawing.Opt[float64]
	// CrossBetween is "between" or "midCat".
	CrossBetween                        string
	Reverse                             bool
	Min, Max, MajorUnit, MinorUnit      drawing.Opt[float64]
	LogBase                             drawing.Opt[float64]
	Hidden                              bool
	MajorGridlines, MinorGridlines      bool
	GridlineFormat, MinorGridlineFormat *Format
	// MajorTickMark and MinorTickMark are the tick marks, and LabelPosition
	// where the tick labels stand.
	MajorTickMark, MinorTickMark TickMark
	LabelPosition                TickLabelPosition
	TickLabelSkip, TickMarkSkip  drawing.Opt[int]
	FormatCode                   string
	SourceLinked                 bool
	Title                        *Title
	Text                         *TextFormat
	Format                       *Format
	BaseTimeUnit, DisplayUnit    string
	// MajorTimeUnit and MinorTimeUnit are the units of MajorUnit and MinorUnit
	// on a date axis: "days", "months" or "years", "" for the base unit.
	MajorTimeUnit, MinorTimeUnit string
	LabelOffset                  int // percent of the usual distance
}

// Blanks says how missing values are plotted.
type Blanks string

// The ways of plotting blanks.
const (
	BlanksGap  Blanks = "gap"
	BlanksZero Blanks = "zero"
	BlanksSpan Blanks = "span"
)
