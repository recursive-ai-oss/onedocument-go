package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/officecrypt"
	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/template"
)

// formatNamed is the format of a name such as "pdf".
func formatNamed(name string) format.Format {
	for f := range format.All() {
		if f.String() == strings.ToLower(name) {
			return f
		}
	}
	return format.ByExtension("x." + name)
}

// warnDecrypted says that what is written from an encrypted file is not.
func (c *invocation) warnDecrypted(input string, encrypted bool) {
	if encrypted {
		c.warnf("%s: the output is not encrypted", input)
	}
}

func convertCommand(c *invocation, set *flag.FlagSet) func([]string) error {
	set.BoolVar(&c.force, "force", false, "replace an existing output")
	to := set.String("to", "", "the `format` to write, such as docx or pdf, whatever the output's name")
	decrypt := set.Bool("decrypt", false, "write an encrypted input without encryption")
	c.passwordOptions(set)
	return func(operands []string) error {
		if len(operands) != 2 {
			return usagef("give the file and the output")
		}
		in, out := operands[0], operands[1]
		var opts []onedocument.Option
		if c.set["to"] {
			named := formatNamed(*to)
			if named == format.Unknown {
				return usagef("unknown format %q", *to)
			}
			opts = append(opts, onedocument.WithOutputFormat(named))
		} else if out == "-" {
			return usagef("name the format of standard output with -to")
		} else if format.ByExtension(out) == format.Unknown && !strings.EqualFold(filepath.Ext(out), ".xml") {
			return usagef("%s: the extension names no format", out)
		}
		f, err := c.open(in)
		if err != nil {
			return err
		}
		defer f.Close()
		target, err := f.FormatFor(out, opts...)
		if err != nil {
			return inFile(out, err)
		}
		var save []onedocument.Option
		if *decrypt {
			save = append(save, onedocument.WithoutEncryption())
		}
		c.warnDecrypted(in, f.Encrypted() && (*decrypt || isOutput(target)))
		o := c.outputs()
		defer o.discard()
		var losses *diag.LossReport
		err = o.add(out, false, func(w io.Writer) error {
			losses, err = f.WriteContext(c.ctx, w, target, save...)
			return inFile(in, err)
		})
		if err != nil {
			return err
		}
		f.Close()
		if err := o.commit(); err != nil {
			return err
		}
		c.warnLosses(in, f.Losses())
		c.warnLosses(out, losses)
		return nil
	}
}

var pageList = regexp.MustCompile(`^(all|(\d+(-\d*)?|-\d+)(,(\d+(-\d*)?|-\d+))*)$`)

// pageRanges checks the form of a -pages value, before anything is read.
func pageRanges(s string) error {
	bad := usagef("-pages takes all, or pages and ranges such as 1,3-5,8-, not %q", s)
	if !pageList.MatchString(s) {
		return bad
	}
	if s == "all" {
		return nil
	}
	for _, part := range strings.Split(s, ",") {
		first := 0
		for _, n := range strings.Split(part, "-") {
			if n == "" {
				continue
			}
			v, err := strconv.ParseUint(n, 10, 31)
			if err != nil || v == 0 || int(v) < first {
				return bad
			}
			first = int(v)
		}
	}
	return nil
}

type renderFlags struct {
	out, to, pages, glyphs, profile, title string
	dpi                                    float64
	width, height, quality                 int
	transparent, noTags, systemFonts       bool
	fontDirs                               list
}

// check refuses options that the format written would not honour.
func (r *renderFlags) check(set map[string]bool, to format.Format) error {
	raster := []format.Format{format.PNG, format.JPEG, format.TIFF, format.WebP}
	for name, formats := range map[string][]format.Format{
		"dpi":         append([]format.Format{format.SVG}, raster...),
		"width":       raster,
		"height":      raster,
		"quality":     {format.JPEG, format.WebP},
		"transparent": {format.SVG, format.PNG, format.TIFF, format.WebP},
		"svg-glyphs":  {format.SVG},
		"no-tags":     {format.PDF, format.SVG},
		"profile":     {format.PDF},
		"title":       {format.PDF},
	} {
		if !set[name] {
			continue
		}
		ok := false
		for _, f := range formats {
			ok = ok || f == to
		}
		if !ok {
			return usagef("-%s does not apply to %s", name, to)
		}
	}
	switch {
	case set["dpi"] && !(r.dpi >= 1 && r.dpi <= render.MaxDPI):
		return usagef("-dpi is from 1 to %d", int(render.MaxDPI))
	case set["dpi"] && (set["width"] || set["height"]):
		return usagef("-dpi cannot be given with -width or -height")
	case set["width"] && r.width < 1, set["height"] && r.height < 1:
		return usagef("-width and -height are at least 1")
	case set["quality"] && (r.quality < 1 || r.quality > 100):
		return usagef("-quality is from 1 to 100")
	case set["profile"] && r.noTags:
		return usagef("a -profile needs a tagged file, and -no-tags leaves the tags out")
	}
	if set["svg-glyphs"] {
		if err := oneOf(r.glyphs, "auto", "text", "outlines"); err != nil {
			return err
		}
	}
	if set["profile"] {
		if err := oneOf(r.profile, "ua", "a2a"); err != nil {
			return err
		}
	}
	if set["pages"] {
		return pageRanges(r.pages)
	}
	return nil
}

func (c *invocation) fonts(r *renderFlags) (*layout.Fonts, error) {
	fonts := layout.NewFonts()
	missing := 0
	for _, dir := range r.fontDirs {
		err := fonts.AddDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			c.warnf("%s: there is no such font directory", dir)
			missing++
		} else if err != nil {
			return nil, inFile(dir, err)
		}
	}
	// With no directory to take them from, the installed fonts serve.
	if missing == len(r.fontDirs) || r.systemFonts {
		if err := fonts.AddSystem(); err != nil {
			c.warnf("the installed fonts cannot all be read: %v", err)
		}
	}
	return fonts, nil
}

func renderCommand(c *invocation, set *flag.FlagSet) func([]string) error {
	r := &renderFlags{}
	set.StringVar(&r.out, "o", "", "write to `file`")
	set.BoolVar(&c.force, "force", false, "replace an existing output")
	set.StringVar(&r.to, "to", "", "the `format`: pdf, svg, png, jpeg, tiff or webp, whatever the output's name")
	set.StringVar(&r.pages, "pages", "", "the pages, as `list` such as 1,3-5,8- or all")
	set.Float64Var(&r.dpi, "dpi", 0, "pixels to the inch of an image (default 144), or of the size an SVG states (default 96)")
	set.IntVar(&r.width, "width", 0, "width of an image in `pixels`; alone, the height follows")
	set.IntVar(&r.height, "height", 0, "height of an image in `pixels`; with -width the page fits inside both")
	set.IntVar(&r.quality, "quality", 0, "JPEG or lossy WebP quality, 1 to 100 (JPEG default 90; WebP is lossless without it)")
	set.BoolVar(&r.transparent, "transparent", false, "leave out the white page")
	set.StringVar(&r.glyphs, "svg-glyphs", "auto", "how SVG writes text: auto, text or outlines")
	set.BoolVar(&r.noTags, "no-tags", false, "leave out the structure that assistive technology reads")
	set.StringVar(&r.profile, "profile", "", "the PDF `profile` to claim: ua (PDF/UA-1) or a2a (PDF/A-2a)")
	set.StringVar(&r.title, "title", "", "the title of a PDF, in place of the file's")
	set.Var(&r.fontDirs, "font-dir", "take fonts from `directory`, in place of the installed ones; may be repeated")
	set.BoolVar(&r.systemFonts, "system-fonts", false, "use the installed fonts as well as those of -font-dir")
	c.passwordOptions(set)
	return func(operands []string) error {
		in, err := one(operands, "file to render")
		if err != nil {
			return err
		}
		if !c.set["o"] {
			return usagef("name the output with -o")
		}
		var to format.Format
		switch {
		case c.set["to"]:
			to = formatNamed(r.to)
		case r.out == "-":
			return usagef("name the format of standard output with -to")
		default:
			to = format.ByExtension(r.out)
		}
		switch to {
		case format.PDF, format.SVG, format.PNG, format.JPEG, format.TIFF, format.WebP:
		default:
			return usagef("render writes pdf, svg, png, jpeg, tiff or webp; see -to and the output's extension")
		}
		if err := r.check(c.set, to); err != nil {
			return err
		}
		return c.render(in, to, r)
	}
}

func (c *invocation) render(in string, to format.Format, r *renderFlags) error {
	f, err := c.open(in)
	if err != nil {
		return err
	}
	defer f.Close()
	fonts, err := c.fonts(r)
	if err != nil {
		return err
	}
	painted, err := f.Paint(c.ctx, onedocument.WithFonts(fonts))
	if err != nil {
		return inFile(in, err)
	}
	chosen, err := painted.Select(r.pages)
	if err != nil {
		return inFile(in, err)
	}
	for _, condition := range painted.Conditions {
		c.warnf("%s: painting reported %s", in, condition)
	}
	c.warnDecrypted(in, f.Encrypted())

	image := render.ImageOptions{DPI: r.dpi, Width: r.width, Height: r.height, Quality: r.quality, Transparent: r.transparent}
	single := to != format.PDF && to != format.TIFF
	if single && r.pages == "" {
		if n := len(chosen.Pages); n > 1 {
			c.warnf("%s: page 1 of %d is written; -pages all writes every page", in, n)
			if chosen, err = chosen.Select("1"); err != nil {
				return inFile(in, err)
			}
		}
	}
	o := c.outputs()
	defer o.discard()
	switch {
	case to == format.PDF:
		pdf := render.PDFOptions{Title: r.title, Untagged: r.noTags}
		if r.profile == "ua" && r.title == "" && painted.Title == "" && in != "-" {
			// PDF/UA needs a title.
			pdf.Title = strings.TrimSuffix(filepath.Base(in), filepath.Ext(in))
			c.warnf("%s: the file has no title, so its name is used; -title gives another", in)
		}
		switch r.profile {
		case "ua":
			pdf.Profile = render.PDFUA1
		case "a2a":
			pdf.Profile = render.PDFA2a
		}
		err = o.add(r.out, false, func(w io.Writer) error { return inFile(in, chosen.WritePDFContext(c.ctx, w, pdf)) })
	case to == format.TIFF:
		err = o.add(r.out, false, func(w io.Writer) error { return inFile(in, chosen.WriteTIFFContext(c.ctx, w, image)) })
	default:
		err = c.renderPages(o, in, to, r, painted, chosen, image)
	}
	if err != nil {
		return err
	}
	f.Close()
	return o.commit()
}

// renderPages writes a file for each page chosen, named by the page's number
// when there are several.
func (c *invocation) renderPages(o *outputs, in string, to format.Format, r *renderFlags, painted, chosen *render.Result, image render.ImageOptions) error {
	numbers := map[*render.Page]int{}
	for i, p := range painted.Pages {
		numbers[p] = i + 1
	}
	var pages []int // indexes into chosen, each page once
	seen := map[*render.Page]bool{}
	for i, p := range chosen.Pages {
		if !seen[p] {
			seen[p] = true
			pages = append(pages, i)
		}
	}
	if len(pages) > 1 && r.out == "-" {
		return usagef("standard output holds one page")
	}
	switch to {
	case format.JPEG:
		image.Format = format.JPEG
	case format.WebP:
		image.Format, image.Lossy = format.WebP, r.quality != 0
	default:
		image.Format = format.PNG
	}
	svg := render.SVGOptions{DPI: r.dpi, Untagged: r.noTags, Transparent: r.transparent}
	switch r.glyphs {
	case "text":
		svg.Text = render.SVGTextAlways
	case "outlines":
		svg.Text = render.SVGOutlines
	}
	for _, i := range pages {
		path := r.out
		if len(pages) > 1 {
			ext := filepath.Ext(path)
			path = strings.TrimSuffix(path, ext) + "-" + strconv.Itoa(numbers[chosen.Pages[i]]) + ext
		}
		err := o.add(path, false, func(w io.Writer) error {
			if to == format.SVG {
				return inFile(in, chosen.WriteSVGContext(c.ctx, w, i, svg))
			}
			return inFile(in, chosen.WriteImageContext(c.ctx, w, i, image))
		})
		if err != nil {
			return err
		}
	}
	return nil
}

type defect struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Location string `json:"location"`
}

func defectList(in []diag.Defect) []defect {
	out := []defect{}
	for _, d := range in {
		out = append(out, defect{d.Code, d.Severity.String(), d.Message, d.Location.String()})
	}
	return out
}

func templateCommand(c *invocation, set *flag.FlagSet) func([]string) error {
	out := set.String("o", "", "write the document to `file`")
	set.BoolVar(&c.force, "force", false, "replace an existing output")
	set.BoolVar(&c.json, "json", false, "print what was found as JSON")
	strict := set.Bool("strict", false, "fail when data is missing")
	check := set.Bool("check", false, "read the template only and report its errors")
	decrypt := set.Bool("decrypt", false, "write what an encrypted template makes without encryption")
	c.passwordOptions(set)
	return func(operands []string) error {
		if *check {
			if c.set["o"] || c.set["force"] || c.set["strict"] || c.set["decrypt"] {
				return usagef("-check writes nothing and takes no -o, -force, -strict or -decrypt")
			}
			name, err := one(operands, "template to check")
			if err != nil {
				return err
			}
			return c.checkTemplate(name)
		}
		if len(operands) != 2 {
			return usagef("give the template and the data")
		}
		if !c.set["o"] {
			return usagef("name the output with -o")
		}
		if c.json && *out == "-" {
			return usagef("-json and -o - both write to standard output")
		}
		if operands[0] == "-" && operands[1] == "-" {
			return usagef("standard input cannot be both the template and the data")
		}
		var opts []template.Option
		if *strict {
			opts = append(opts, template.Strict())
		}
		if filepath.Ext(*out) != "" && *out != "-" {
			to := format.ByExtension(*out)
			if to == format.Unknown {
				return usagef("%s: the extension names no format", *out)
			}
			opts = append(opts, template.WithOutputFormat(to))
		}
		t, sealed, err := c.template(operands[0], opts)
		if err != nil {
			return inFile(operands[0], err)
		}
		data, err := c.templateData(operands[1])
		if err != nil {
			return err
		}
		var document bytes.Buffer
		report, err := t.RenderContext(c.ctx, &document, data)
		if err != nil {
			return inFile(operands[0], err)
		}
		// What an encrypted template makes stays encrypted.
		if sealed && !*decrypt {
			password, err := c.readPassword()
			if err != nil {
				return err
			}
			err = c.write(*out, false, func(w io.Writer) error {
				return officecrypt.NewProtection(password).Seal(c.ctx, w, document.Bytes())
			})
			if err != nil {
				return err
			}
		} else {
			if err := c.writeBytes(*out, false, document.Bytes()); err != nil {
				return err
			}
			c.warnDecrypted(operands[0], sealed)
		}
		for _, d := range report.Defects {
			c.warnf("%s: %s", operands[0], d.Message)
		}
		if report.Omitted > 0 {
			c.warnf("%s: %d more warnings", operands[0], report.Omitted)
		}
		if c.json {
			return c.printJSON(map[string]any{"defects": defectList(report.Defects), "omitted": report.Omitted})
		}
		return nil
	}
}

// template reads a template, and reports whether it was encrypted.
func (c *invocation) template(name string, opts []template.Option) (*template.Template, bool, error) {
	// A password given two ways is refused, whether or not one is needed.
	if _, err := c.readPassword(); err != nil {
		return nil, false, err
	}
	data, err := c.read(name)
	if err != nil {
		return nil, false, err
	}
	data, sealed, err := c.decrypt(name, data)
	if err != nil {
		return nil, false, err
	}
	t, err := template.New(data, opts...)
	return t, sealed, err
}

// templateData reads JSON, or XML for data that starts with "<".
func (c *invocation) templateData(name string) (any, error) {
	data, err := c.read(name)
	if err != nil {
		return nil, err
	}
	text := bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	if bytes.HasPrefix(text, []byte("<")) {
		x, err := template.XML(data)
		return x, inFile(name, err)
	}
	var v any
	d := json.NewDecoder(bytes.NewReader(text))
	d.UseNumber()
	if err := d.Decode(&v); err != nil {
		return nil, inFile(name, errors.New("the data is not JSON: "+err.Error()))
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, inFile(name, errors.New("the data has more after the JSON value"))
	}
	return json.RawMessage(text), nil
}

func (c *invocation) checkTemplate(name string) error {
	t, _, err := c.template(name, nil)
	var defects []diag.Defect
	var parse *template.ParseError
	switch {
	case errors.As(err, &parse):
		defects = parse.Defects
	case err != nil:
		return inFile(name, err)
	default:
		defects = t.Defects()
	}
	if c.json {
		if err := c.printJSON(map[string]any{"file": name, "defects": defectList(defects)}); err != nil {
			return err
		}
	} else {
		for _, d := range defects {
			if err := c.printf("%s: %s\n", printable(name), printable(d.String())); err != nil {
				return err
			}
		}
	}
	if len(defects) > 0 {
		return &exitError{status: exitProblem}
	}
	return nil
}

func recalcCommand(c *invocation, set *flag.FlagSet) func([]string) error {
	out := set.String("o", "", "write the workbook to `file`")
	inPlace := set.Bool("in-place", false, "rewrite the input")
	set.BoolVar(&c.force, "force", false, "replace an existing output")
	set.BoolVar(&c.json, "json", false, "print the counts as JSON")
	full := set.Bool("full", false, "calculate every formula, not only what changed")
	decrypt := set.Bool("decrypt", false, "write an encrypted input without encryption")
	threads := set.Int("threads", 0, "calculate on at most `n` threads")
	c.passwordOptions(set)
	return func(operands []string) error {
		in, err := one(operands, "workbook")
		if err != nil {
			return err
		}
		path, rewrite, err := c.destination(in, *out, *inPlace)
		if err != nil {
			return err
		}
		if c.set["threads"] && *threads < 1 {
			return usagef("-threads is at least 1")
		}
		if c.json && path == "-" {
			return usagef("-json and -o - both write to standard output")
		}
		f, err := c.open(in)
		if err != nil {
			return err
		}
		defer f.Close()
		wb := f.Workbook()
		if wb == nil {
			return inFile(in, errors.New("not a workbook"))
		}
		to := f.Format()
		if !rewrite && path != "-" {
			if to, err = f.FormatFor(path); err != nil {
				return inFile(path, err)
			}
		}
		var opts []spreadsheet.CalcOption
		if *full {
			opts = append(opts, spreadsheet.Full())
		}
		if *threads > 0 {
			opts = append(opts, spreadsheet.WithWorkers(*threads))
		}
		result, err := wb.RecalculateContext(c.ctx, opts...)
		if err != nil {
			return inFile(in, err)
		}
		var save []onedocument.Option
		if *decrypt {
			save = append(save, onedocument.WithoutEncryption())
		}
		c.warnDecrypted(in, f.Encrypted() && (*decrypt || isOutput(to)))
		o := c.outputs()
		defer o.discard()
		var losses *diag.LossReport
		err = o.add(path, rewrite, func(w io.Writer) error {
			losses, err = f.WriteContext(c.ctx, w, to, save...)
			return inFile(in, err)
		})
		if err != nil {
			return err
		}
		f.Close()
		if err := o.commit(); err != nil {
			return err
		}
		c.warnLosses(in, f.Losses())
		c.warnLosses(path, losses)
		for _, cycle := range result.Circular {
			c.warnf("%s: circular reference: %s", in, strings.Join(cycle, ", "))
		}
		if result.Unsettled {
			c.warnf("%s: the calculation did not settle", in)
		}
		for _, k := range result.Kept {
			c.warnf("%s: %s kept its stored value: %s needs a service", in, k.Cell, k.Function)
		}
		if c.json {
			cycles := result.Circular
			if cycles == nil {
				cycles = [][]string{}
			}
			out := map[string]any{
				"formulas": result.Formulas, "evaluated": result.Evaluated, "circular": len(cycles),
				"cycles": cycles, "settled": !result.Unsettled,
			}
			if len(result.Kept) > 0 {
				kept := []string{}
				for _, k := range result.Kept {
					kept = append(kept, k.Cell)
				}
				out["kept"] = kept
			}
			return c.printJSON(out)
		}
		return nil
	}
}

// isOutput reports a format that holds pages or text made from a file, which
// is not encrypted.
func isOutput(f format.Format) bool {
	switch f {
	case format.PDF, format.SVG, format.PNG, format.JPEG, format.TIFF, format.WebP, format.Text:
		return true
	}
	return false
}
