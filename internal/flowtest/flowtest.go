// Package flowtest makes block trees whose every value tries to end the place
// a writer puts it in, for the tests of the writers.
package flowtest

import "recursiveai.org/go/onedocument/internal/flow"

// Values are strings that try to turn into markup.
var Values = []string{
	`<script>alert(1)</script>`,
	`"><img src=x onerror=alert(1)>`,
	`'"--></style></script><svg onload=alert(1)>`,
	`x" onmouseover="alert(1)`,
	"```\n<script>alert(1)</script>",
	"``` <script>",
	"`", "a`", "``a", "<i>`",
	`[a](javascript:alert(1))`,
	`](javascript:alert(1))`,
	`![a](javascript:alert(1))`,
	`[a]: javascript:alert(1)`,
	`javascript:alert(1)`,
	`javascript:alert(1) "t"`,
	`JaVaScRiPt:alert(1) 't'`,
	`data:text/html,<script>alert(1)</script>`,
	`<javascript:alert(1)>`,
	`x") [c](javascript:alert(1)) ("`,
	`| <b> |`, `\`, `\|<b>`, `a\`,
	"a\n\n<script>x</script>", "a\r<script>x</script>", "a\u2028<b>",
	"---\n<script>x</script>", `# h`, `h #`, `- [x] y`, `1. y`, `> q`, `&lt;script&gt;`, `&#60;b>`,
	`red;background:url(javascript:alert(1))`,
	`}</style><script>alert(1)</script>`,
	`\\host\share`, `//host/share`, `file:///etc/passwd`, `c:\x`, `%5C%5Chost%5Cshare`,
	`(javascript:alert(1))`, `: javascript:alert(1)`, `:javascript:alert(1)`,
	`$x$`, `$$x$$`, `\(x\)`, `\[x\]`, "$`x`$", `[x]`, `a]`,
	`^1`, `<!--`, `<?x`, `<![CDATA[`, `</div>`, ` <b>`, "\t<b>", "    <b>",
}

var png = []byte("\x89PNG\r\n\x1a\n")

func text(s string) *flow.Inline { return &flow.Inline{Kind: flow.Text, Text: s} }

func para(in ...*flow.Inline) *flow.Block { return &flow.Block{Kind: flow.Paragraph, Inlines: in} }

// Document holds v, and w beside it where two pieces meet, in every place a
// value of a file can stand.
func Document(v, w string) *flow.Document {
	format := flow.Format{Bold: true, Color: v, Fill: v, Font: v, Lang: v, Size: 30}
	link := &flow.Link{URL: v, Title: w, Anchor: v}
	web := &flow.Link{URL: "http://example.com/" + v, Title: v}
	mono := func(s string, bold bool) *flow.Inline {
		return &flow.Inline{Kind: flow.Text, Text: s, Format: flow.Format{Mono: true, Bold: bold}}
	}
	picture := &flow.Inline{Kind: flow.Picture, Image: &flow.Image{Data: png, ContentType: "image/png", Ext: "png", Alt: v}}
	bare := &flow.Inline{Kind: flow.Picture, Image: &flow.Image{Alt: v}}
	code := func(item *flow.Item) *flow.Block {
		b := para(text(v + "\n" + w))
		b.Code, b.Lang, b.List = true, w, item
		return b
	}
	item := func(n, level, task int, ordered bool, s string) *flow.Block {
		b := para(text(s))
		b.List = &flow.Item{List: level + 1, Level: level, Ordered: ordered, Number: n, Task: task, Type: v}
		return b
	}
	heading := para(&flow.Inline{Kind: flow.Anchor, Text: v}, text(v), text(w))
	heading.Heading, heading.Style = 2, v
	quote := para(text(v), &flow.Inline{Kind: flow.Break}, text(w))
	quote.Quote = 2
	styled := para(&flow.Inline{Kind: flow.Text, Text: v, Format: format, Ruby: w})
	styled.Style = v
	styled.Props = flow.Props{Align: v, Fill: v, BorderTop: flow.Border{Width: 8, Color: v}}
	cell := func(column int, in ...*flow.Inline) *flow.Cell {
		return &flow.Cell{Column: column, ColSpan: 1, RowSpan: 1, Fill: v, VAlign: v, Blocks: []*flow.Block{para(in...)},
			Border: flow.Border{Width: 8, Color: v}}
	}
	grid := &flow.Grid{Align: v, Border: flow.Border{Width: 8, Color: v}, Rows: []*flow.Row{
		{Header: true, Cells: []*flow.Cell{cell(0, text(v)), cell(1, mono(w, false))}},
		{Cells: []*flow.Cell{cell(0, mono(v, false), mono(w, false)), cell(1, text(v), &flow.Inline{Kind: flow.Break}, text(w))}},
	}}
	return &flow.Document{
		Title: v, Author: w, Subject: v, Keywords: w, Description: v, Lang: v, Font: v, Color: v, Size: 22,
		Blocks: []*flow.Block{
			para(text(v)), para(text(w), text(v)), heading, quote, styled, code(nil),
			para(mono(v, false), mono(w, false)), para(mono("a`", false), mono("<b>", true), mono("``", false), text(v), mono(w, false)),
			para(&flow.Inline{Kind: flow.Text, Text: v, Link: link}, &flow.Inline{Kind: flow.Text, Text: w, Link: web}),
			para(text("!"), &flow.Inline{Kind: flow.Text, Text: v, Link: web}),
			para(picture, bare), para(bare, text(w)),
			para(&flow.Inline{Kind: flow.NoteRef}, text(v)), para(text(w), &flow.Inline{Kind: flow.NoteRef}, text(v)),
			para(&flow.Inline{Kind: flow.NoteRef}, &flow.Inline{Kind: flow.Picture, Image: &flow.Image{Alt: v}}),
			para(&flow.Inline{Kind: flow.Math, Text: v}, &flow.Inline{Kind: flow.NoteRef, Note: 0},
				&flow.Inline{Kind: flow.NoteRef, Note: 1}),
			item(1, 0, 0, false, v), item(2, 1, 1, true, w), code(&flow.Item{List: 7, Level: 1, Task: 2}),
			item(3, 1, 2, true, v), code(&flow.Item{List: 1, Continued: true}), item(1, 0, 0, false, ""),
			{Kind: flow.Table, Table: grid},
			{Kind: flow.Rule}, {Kind: flow.PageBreak},
			{Kind: flow.Section, Blocks: []*flow.Block{heading, para(text(w))}},
			{Kind: flow.Aside, Blocks: []*flow.Block{para(text(v))}},
		},
		Notes: []*flow.Note{
			{Blocks: []*flow.Block{para(text(v)), para(text(w)), code(nil)}},
			{Blocks: []*flow.Block{para(bare)}},
		},
	}
}
