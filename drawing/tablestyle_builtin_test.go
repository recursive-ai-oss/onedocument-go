package drawing_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/drawing"
)

// The colour schemes the pictures were taken under, in the order of the slots.
var measuredThemes = map[string]string{
	"a": "1A0A00 FFFDF0 003A70 E6D7FF D02020 20A020 2040E0 E09000 B020B0 009999 808000 604020",
	"b": "002B1B F0F8FF 5A0030 FFF0B0 7030E0 E0C000 E04090 40C0F0 8B4513 70D040 1060A0 905090",
}

func measuredResolver(theme string) *drawing.Resolver {
	th := &drawing.ThemeStyles{}
	for i, h := range strings.Fields(measuredThemes[theme]) {
		c, _ := drawing.ParseRGB(h)
		th.Colors.Colors[i] = drawing.SRGB(c)
	}
	return &drawing.Resolver{Theme: th}
}

// over returns the colour a fill shows on an opaque colour.
func over(r *drawing.Resolver, f drawing.Fill, under [3]int) [3]int {
	if f.Kind != drawing.SolidFill {
		return under
	}
	c, ok := f.Color.Resolve(r.Colors(drawing.Color{}))
	if !ok {
		return under
	}
	for i, v := range []uint8{c.R, c.G, c.B} {
		under[i] = (int(v)*int(c.A) + under[i]*(255-int(c.A)) + 127) / 255
	}
	return under
}

func channels(s string) [3]int {
	v, _ := strconv.ParseUint(s, 16, 32)
	return [3]int{int(v >> 16), int(v >> 8 & 255), int(v & 255)}
}

func near(a, b [3]int, tolerance int) bool {
	for i := range a {
		if a[i]-b[i] > tolerance || b[i]-a[i] > tolerance {
			return false
		}
	}
	return true
}

var measuredWidths = map[string]drawing.EMU{"h": 6350, "1": 12700, "1.5": 19050, "2": 25400, "3": 38100, "d": 50800}

func TestBuiltinTableStylesMatchPowerPoint(t *testing.T) {
	cellAt := [][2]int{{0, 0}, {0, 2}, {0, 5}, {1, 0}, {1, 2}, {2, 2}, {2, 5}, {5, 0}, {5, 2}, {5, 5}}
	// An edge is horizontal or vertical, the grid line and the cell along it.
	edgeAt := []struct {
		horizontal  bool
		line, along int
	}{
		{true, 0, 2}, {true, 1, 0}, {true, 1, 2}, {true, 1, 5}, {true, 2, 2}, {true, 5, 0}, {true, 5, 2}, {true, 5, 5}, {true, 6, 2},
		{false, 0, 2}, {false, 1, 0}, {false, 1, 2}, {false, 1, 5}, {false, 2, 2}, {false, 5, 0}, {false, 5, 2}, {false, 6, 2},
	}
	for _, m := range measuredTableStyles {
		style, ok := drawing.BuiltinTableStyle(m.id)
		if !ok {
			t.Fatalf("%s is not built in", m.id)
		}
		has := func(flag string) bool { return strings.Contains(" "+m.flags+" ", " "+flag+" ") }
		props := drawing.TableProperties{FirstRow: has("firstRow"), LastRow: has("lastRow"), FirstColumn: has("firstCol"),
			LastColumn: has("lastCol"), BandedRows: has("bandRow"), BandedColumns: has("bandCol")}
		r := measuredResolver(m.theme)
		slide := channels(strings.Fields(measuredThemes[m.theme])[1])
		var cells [6][6]drawing.CellStyle
		var fills [6][6][3]int
		for row := range 6 {
			for col := range 6 {
				cells[row][col] = r.TableCell(style, props, row, col, 6, 6)
				fills[row][col] = over(r, cells[row][col].Fill, slide)
			}
		}
		where := fmt.Sprintf("%s, theme %s, %s", style.Name, m.theme, m.flags)
		for i, want := range strings.Fields(m.cells) {
			row, col := cellAt[i][0], cellAt[i][1]
			fill, text, _ := strings.Cut(want, "/")
			text, bold := strings.CutSuffix(text, "*")
			run := cells[row][col].Text.Default.DefaultRun
			if !near(fills[row][col], channels(fill), 2) {
				t.Errorf("%s: cell %d,%d is filled %v, want %s", where, row, col, fills[row][col], fill)
			}
			if got := over(r, run.Fill, fills[row][col]); !near(got, channels(text), 2) || run.Bold.Value != bold {
				t.Errorf("%s: cell %d,%d has text %v bold %v, want %s %v", where, row, col, got, run.Bold.Value, text, bold)
			}
		}
		for i, want := range strings.Fields(m.edges) {
			e := edgeAt[i]
			var sides []drawing.Line
			var under [][3]int
			add := func(row, col int, line func(drawing.CellStyle) drawing.Line) {
				if row < 0 || row > 5 || col < 0 || col > 5 {
					under = append(under, slide)
					return
				}
				sides, under = append(sides, line(cells[row][col])), append(under, fills[row][col])
			}
			if e.horizontal {
				add(e.line-1, e.along, func(c drawing.CellStyle) drawing.Line { return c.Bottom })
				add(e.line, e.along, func(c drawing.CellStyle) drawing.Line { return c.Top })
			} else {
				add(e.along, e.line-1, func(c drawing.CellStyle) drawing.Line { return c.Right })
				add(e.along, e.line, func(c drawing.CellStyle) drawing.Line { return c.Left })
			}
			// The two cells of an edge share one line: a double one, or the
			// wider. A line of the colour on both sides of it cannot be seen.
			var shown drawing.Line
			var color [3]int
			visible := false
			for _, l := range sides {
				if l.Fill.Kind != drawing.SolidFill || visible && (shown.Compound.Value == "dbl" ||
					l.Compound.Value != "dbl" && l.Width.Value < shown.Width.Value) {
					continue
				}
				shown, color, visible = l, over(r, l.Fill, under[0]), true
			}
			if want == "-" {
				if visible && !(near(color, under[0], 2) && near(color, under[1], 2)) {
					t.Errorf("%s: edge %v shows a line %v, want none", where, e, color)
				}
				continue
			}
			hex, width, _ := strings.Cut(want, ":")
			// The colour of a line under two pixels wide is worked out from
			// pixels it covers by half, which doubles the rounding.
			if !visible || !near(color, channels(hex), 4) || shown.Width.Value != measuredWidths[width] ||
				(shown.Compound.Value == "dbl") != (width == "d") {
				t.Errorf("%s: edge %v is %v %d %q (visible %v), want %s", where, e, color, shown.Width.Value,
					shown.Compound.Value, visible, want)
			}
		}
	}
}

func TestBuiltinTableStyleIDs(t *testing.T) {
	const medium = "{5c22544a-7ee6-4342-b048-85bdc9fd1c3a}"
	if s, ok := drawing.BuiltinTableStyle(medium); !ok || s.ID != strings.ToUpper(medium) || s.Name != "Medium Style 2 - Accent 1" {
		t.Errorf("lower case id: %q %q %v", s.ID, s.Name, ok)
	}
	for _, id := range []string{"", "{1}", "{00000000-0000-0000-0000-000000000000}"} {
		if _, ok := drawing.BuiltinTableStyle(id); ok {
			t.Errorf("%q is taken for a built-in style", id)
		}
	}
}

// A background of the table shows where the parts give no fill and is mixed
// into a translucent one.
func TestTableBackground(t *testing.T) {
	red, white := drawing.SRGB(drawing.RGB{R: 200}), drawing.SRGB(drawing.RGB{R: 255, G: 255, B: 255})
	s := drawing.TableStyle{BackgroundFill: drawing.Solid(red)}
	s.Parts[drawing.Band1Horizontal] = drawing.Set(drawing.TablePartStyle{Fill: drawing.Solid(white.With(drawing.OpAlpha, 20000))})
	var r drawing.Resolver
	props := drawing.TableProperties{BandedRows: true}
	for row, want := range []string{"D33333", "C80000"} {
		got := over(&r, r.TableCell(s, props, row, 0, 2, 1).Fill, [3]int{})
		if !near(got, channels(want), 1) {
			t.Errorf("row %d is %v, want %s", row, got, want)
		}
	}
}

func ExampleBuiltinTableStyle() {
	// A table that only names a style PowerPoint builds in.
	style, ok := drawing.BuiltinTableStyle("{5C22544A-7EE6-4342-B048-85BDC9FD1C3A}")
	fmt.Println(ok, style.Name)
	r := measuredResolver("a")
	cell := r.TableCell(style, drawing.TableProperties{FirstRow: true}, 0, 0, 3, 3)
	fmt.Println(cell.Fill.Color.XML())
	// Output:
	// true Medium Style 2 - Accent 1
	// <a:srgbClr val="D02020"/>
}
