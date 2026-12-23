// Package chart makes, changes, reads, scales, refreshes and lays out the
// charts of Office documents: the classic charts of ECMA-376 Part 1, 21.2 (c:chartSpace) and the
// extended charts of MS-ODRAWXML (cx:chartSpace), in workbooks, documents and
// presentations alike.
//
// A new chart is described by a [Spec]: a type, the categories and the series.
// The hubs put it into a file, (*spreadsheet.Sheet).AddChart,
// document.Paragraph.AddChart and the AddChart of a slide, and hand out the
// charts a file has, which an [Editor] changes where they stand.
//
// Listing the charts of a file:
//
//	pkg, err := opc.OpenFile("report.docx")
//	if err != nil {
//		return err
//	}
//	defer pkg.Close()
//	charts, err := chart.Find(pkg)
//	if err != nil {
//		return err
//	}
//	for _, c := range charts {
//		fmt.Println(c.Part.Name(), c.Description)
//	}
//
// [Read] parses one chart part and [Find] finds every chart a package shows,
// with the frame that holds it and the theme it takes its colours from. The
// result is a [Chart]: a plain tree of values that may be changed before it is
// laid out.
//
// [Chart.Layout] turns a chart into a [Drawing]: filled and stroked paths and
// pieces of text, in paint order, with the box of each part of the chart.
// Coordinates are in points from the top left corner of the chart, y growing
// downwards. Text is measured through the [Fonts] the caller gives; *Fonts of
// the layout package is one.
//
// Values come from the caches the part holds. [Chart.Refresh] replaces them
// with what a [Source] reads now; *spreadsheet.Workbook is one. Refreshing is
// the only change that [Chart.Bytes] writes back into the part: other changes
// to a Chart affect how it is laid out, and leave the part as it was.
//
// The automatic scale of a value axis follows the rule Microsoft documented in
// Knowledge Base article 101939. Which major unit Excel picks is not
// documented; [ScaleAxis] picks 1, 2 or 5 times a power of ten that gives at
// most ten intervals, fewer on a short axis.
package chart
