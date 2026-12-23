package chart

import (
	"math"
	"slices"
	"time"

	"recursiveai.org/go/onedocument/drawing"
)

// Spec describes a chart to be made. A type, the categories and one series with
// its values are enough; the zero value of every other field is what Excel does
// when it inserts a chart.
//
//	chart.Spec{
//		Title:      "Sales",
//		Categories: chart.Texts("North", "South"),
//		Series:     []chart.SeriesSpec{{Name: "2026", Values: chart.Numbers(12, 7)}},
//	}
//
// The hubs put a Spec into a file: (*spreadsheet.Sheet).AddChart,
// (*spreadsheet.Workbook).AddChartSheet, document.Paragraph.AddChart and the
// AddChart of a slide. [Marshal] writes the chart part alone.
//
// The chart takes its colours and fonts from the theme of the file it is put
// into.
type Spec struct {
	// Type is the chart type; "" is [Column]. The types of extended charts
	// ([Waterfall] and those after it) cannot be made.
	Type Type
	// Grouping stacks the series of bar, column, line and area charts; "" is
	// [Standard]: clustered bars, and lines and areas over each other.
	Grouping Grouping
	// ThreeD makes the 3-D form of a column, bar, line, area, pie or surface
	// chart. A surface chart without it is a contour chart, seen from above.
	ThreeD bool
	// Depth puts the series of a 3-D column chart one behind another.
	Depth bool

	// Categories are the labels of the category axis, or the x values of a
	// scatter or bubble chart, for every series that has none of its own.
	Categories Values
	// Series are the series, in the order of the legend.
	Series []SeriesSpec

	// Title is the title. With "" and no TitleRef, a chart of one series shows
	// the series name, as Excel does, unless NoTitle is set.
	Title string
	// TitleRef takes the title from a cell. It needs a chart in a workbook.
	TitleRef string
	NoTitle  bool

	// Legend places the legend; [LegendAuto] shows it at the bottom when there
	// is something to tell apart.
	Legend        LegendPosition
	LegendOverlay bool

	// XAxis is the category axis, or the horizontal value axis of a scatter or
	// bubble chart, and YAxis the value axis. The secondary pair is used by
	// the series marked Secondary. In a [Bar] chart XAxis stands upright.
	XAxis, YAxis, SecondaryXAxis, SecondaryYAxis AxisSpec

	// Labels are the data labels of every series; nil shows none. See
	// [SeriesSpec.Labels].
	Labels *Labels

	// Style is the look of a scatter chart ([StyleMarker], the default,
	// [StyleLine], [StyleLineMarker], [StyleSmooth] or [StyleSmoothMarker]) or
	// of a radar chart ([StyleStandard], the default, [StyleMarker] or
	// [StyleFilled]).
	Style ChartStyle
	// GapWidth is the space between categories of a bar or column chart, 0 to
	// 500 percent of a bar; unset is 219 for clustered bars and 150 otherwise.
	// Overlap is how far the bars of a category cover each other, -100 to
	// 100; unset is -27 for clustered bars and 100 for stacked ones.
	GapWidth, Overlap drawing.Opt[int]
	// VaryColors gives every point its own colour; unset is set for pie and
	// doughnut charts only.
	VaryColors drawing.Opt[bool]
	// FirstSliceAngle turns a pie or doughnut, in degrees clockwise. HoleSize
	// is the hole of a doughnut in percent, 0 for 75. BubbleScale is the size
	// of bubbles in percent, 0 for 100.
	FirstSliceAngle, HoleSize, BubbleScale int
	// Markers marks the points of a line chart.
	Markers bool
	// DropLines, HighLowLines and UpDownBars decorate line and area charts. A
	// stock chart always has high-low lines, and up-down bars when it has four
	// series.
	DropLines, HighLowLines, UpDownBars bool
	// Wireframe draws a surface as lines.
	Wireframe bool
	// DataTable shows the values in a table below the plot.
	DataTable bool
	// Blanks says how missing values are plotted; "" is [BlanksGap].
	Blanks Blanks

	// Area and Plot format the chart area and the plot area, and Text the text
	// of the whole chart, over the usual look.
	Area, Plot *Format
	Text       *TextFormat

	// Width and Height are the size of the frame on a sheet or in a document;
	// 0 is 5 inches by 3, as Excel's. On a slide the box decides,
	// and they stand in for a side of the box that is zero.
	Width, Height drawing.EMU
	// Name is the name of the frame, "" for "Chart n", and Description its
	// alternative text.
	Name, Description string
}

// SeriesSpec is one series of a [Spec].
type SeriesSpec struct {
	// Name is the name of the series, and NameRef a cell that holds it.
	Name, NameRef string
	// Values are the values, the y values of a scatter or bubble series.
	Values Values
	// Categories, when set, take the place of [Spec.Categories]. XValues is
	// the same for the x values of a scatter or bubble series.
	Categories, XValues Values
	// Sizes are the bubble sizes.
	Sizes Values

	// Type draws this series as another type than the chart's, for a
	// combination chart: [Column], [Line], [Area], [Scatter] or [Stock].
	Type Type
	// Secondary plots the series against the secondary axes.
	Secondary bool

	// Color is the colour of the series: the fill of bars, areas and slices,
	// the line and marker of lines. Unset takes the theme's accents in turn.
	Color drawing.Color
	// Format replaces the fill and line of the series altogether.
	Format *Format
	// Marker is the marker of a line, scatter or radar series; nil is what the
	// chart's type and style give.
	Marker *Marker
	// Smooth draws the line as a curve.
	Smooth drawing.Opt[bool]
	// Explosion pulls the slices of a pie out, in percent of the radius.
	Explosion drawing.Opt[int]
	// InvertIfNegative paints negative bars without their colour.
	InvertIfNegative drawing.Opt[bool]
	// Labels are the data labels of the series; nil takes [Spec.Labels]. A
	// Labels with nothing set shows the values.
	Labels *Labels
	// Points format single points.
	Points []*DataPoint
	// Trendlines and ErrorBars are those of the series.
	Trendlines []*Trendline
	ErrorBars  []*ErrorBars
}

// AxisSpec describes one axis. The zero value is an automatic axis. The
// [drawing.Opt] fields are filled with [drawing.Set]:
//
//	chart.AxisSpec{Title: drawing.Set("Units"), Max: drawing.Set(100.0)}
//
// [Editor.SetAxis] changes only what is given.
type AxisSpec struct {
	// Title is the title of the axis; "" is none.
	Title drawing.Opt[string]
	// Min, Max, MajorUnit and MinorUnit fix the scale of a value or date axis.
	Min, Max, MajorUnit, MinorUnit drawing.Opt[float64]
	// LogBase, 2 to 1000, makes the scale of a value axis logarithmic; 0 is a
	// linear one.
	LogBase drawing.Opt[float64]
	// FormatCode is the number format of the labels; "" follows the data.
	FormatCode drawing.Opt[string]
	// Position is the side of the axis; "" is the usual one.
	Position AxisPosition
	// Reverse runs the axis the other way.
	Reverse drawing.Opt[bool]
	// Hidden leaves the axis out of the picture.
	Hidden drawing.Opt[bool]
	// MajorGridlines, unset, is set for the value axis (both axes of a
	// scatter chart). MinorGridlines adds the minor ones.
	MajorGridlines, MinorGridlines drawing.Opt[bool]
	// Crosses is where this axis crosses the other one; "" is
	// [CrossesAutoZero]. CrossesAt gives a value instead.
	Crosses   Crossing
	CrossesAt drawing.Opt[float64]
	// MajorTickMark and MinorTickMark are the tick marks; "" is [TickNone].
	MajorTickMark, MinorTickMark TickMark
	// LabelPosition places the tick labels; "" is [TickLabelsNextTo].
	LabelPosition TickLabelPosition
	// LabelSkip shows every n-th category label; 0 is automatic.
	LabelSkip drawing.Opt[int]
	// Date makes the category axis of a new chart a date axis. Dates as
	// categories do the same. An existing axis cannot be changed.
	Date bool
	// Format is the line of the axis and Text the text of its labels.
	Format *Format
	Text   *TextFormat
}

// AxisPosition is the side of the plot area an axis stands on.
type AxisPosition string

// The sides of a plot area.
const (
	AxisLeft   AxisPosition = "left"
	AxisRight  AxisPosition = "right"
	AxisTop    AxisPosition = "top"
	AxisBottom AxisPosition = "bottom"
)

// Crossing is where an axis crosses the other one.
type Crossing string

// The places an axis can cross at.
const (
	CrossesAutoZero Crossing = "autoZero" // at zero where the scale has it
	CrossesMin      Crossing = "min"
	CrossesMax      Crossing = "max"
)

// TickMark is how the tick marks of an axis are drawn.
type TickMark string

// The kinds of tick mark.
const (
	TickNone  TickMark = "none"
	TickIn    TickMark = "in"
	TickOut   TickMark = "out"
	TickCross TickMark = "cross"
)

// TickLabelPosition places the tick labels of an axis.
type TickLabelPosition string

// The places of tick labels.
const (
	TickLabelsNextTo TickLabelPosition = "nextTo"
	TickLabelsLow    TickLabelPosition = "low"
	TickLabelsHigh   TickLabelPosition = "high"
	TickLabelsNone   TickLabelPosition = "none"
)

// ChartStyle is the look of a scatter or radar chart.
type ChartStyle string

// The looks. Scatter charts have all but [StyleStandard] and [StyleFilled];
// radar charts have [StyleStandard], [StyleMarker] and [StyleFilled].
const (
	StyleStandard     ChartStyle = "standard" // radar: lines only
	StyleMarker       ChartStyle = "marker"
	StyleLine         ChartStyle = "line"
	StyleLineMarker   ChartStyle = "lineMarker"
	StyleSmooth       ChartStyle = "smooth"
	StyleSmoothMarker ChartStyle = "smoothMarker"
	StyleFilled       ChartStyle = "filled" // radar
)

// LegendPosition places the legend of a chart.
type LegendPosition string

// The places of a legend.
const (
	// LegendAuto, in a [Spec], is at the bottom when there are several series
	// or slices and else none. [Editor.SetLegend] puts it at the bottom.
	LegendAuto     LegendPosition = ""
	LegendNone     LegendPosition = "none"
	LegendRight    LegendPosition = "right"
	LegendLeft     LegendPosition = "left"
	LegendTop      LegendPosition = "top"
	LegendBottom   LegendPosition = "bottom"
	LegendTopRight LegendPosition = "topRight"
)

// Values are the data of a series: a reference to cells, or the values
// themselves. The zero Values is none.
type Values struct {
	// Ref is a formula such as "B2:B5", "'Q1 data'!$B$2:$B$5" or a defined
	// name. A reference without a sheet means the sheet the chart is on. Only
	// a chart in a workbook may have one.
	Ref string
	// Numbers, with NaN for a missing point, or Texts, with "" for one. Beside
	// a Ref they are what the cells hold, kept in the file so that the chart
	// shows before any calculation; the hubs fill them in.
	Numbers []float64
	Texts   []string
	// FormatCode is the number format of the numbers, "" for General.
	FormatCode string
	// Date reports that the numbers are serial dates.
	Date bool
}

// Ref is the values of the cells a formula refers to.
func Ref(formula string) Values { return Values{Ref: formula} }

// Numbers is a list of values; NaN is a missing point.
func Numbers(v ...float64) Values {
	return Values{Numbers: slices.Clip(append([]float64{}, v...))}
}

// Texts is a list of category names.
func Texts(v ...string) Values { return Values{Texts: append([]string{}, v...)} }

// Dates is a list of days, shown with the format "m/d/yyyy"; a zero time is a
// missing point. The clock time and the zone are ignored.
func Dates(v ...time.Time) Values {
	out := Values{Numbers: make([]float64, len(v)), FormatCode: "m/d/yyyy", Date: true}
	// Day 1 of the 1900 date system is 1 January 1900, and the system counts
	// a 29 February 1900 that never was (ECMA-376 Part 1, 18.17.4.1).
	base := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
	for i, t := range v {
		if t.IsZero() {
			out.Numbers[i] = math.NaN()
			continue
		}
		y, m, d := t.Date()
		days := (time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() - base.Unix()) / 86400
		if days < 61 {
			days--
		}
		out.Numbers[i] = float64(days)
	}
	return out
}

func (v Values) isZero() bool { return v.Ref == "" && v.Numbers == nil && v.Texts == nil }

// len is the number of literal or cached points.
func (v Values) len() int { return max(len(v.Numbers), len(v.Texts)) }
