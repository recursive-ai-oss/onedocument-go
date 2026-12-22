package render

import (
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/layout"
)

// Config is what the options say. The packages that paint a kind of document
// read it with [NewConfig].
type Config struct {
	// Fonts draw all text.
	Fonts *layout.Fonts
	// Limits bound what is read from the file while painting.
	Limits diag.Limits
	// MaxPages stops painting after that many pages.
	MaxPages int
	// Hidden also paints hidden slides and sheets.
	Hidden bool
	// LocalLinks keeps links to files and network paths.
	LocalLinks bool
	// Outputs are what a presentation prints, in order; none means its
	// slides.
	Outputs []Output
	// PerPage is the number of slides on a handout page.
	PerPage int
}

// Option configures painting.
type Option interface{ apply(*Config) }

type option func(*Config)

func (o option) apply(c *Config) { o(c) }

// NewConfig applies options to the defaults: an empty font set, the default
// limits, [DefaultMaxPages] and nothing hidden.
func NewConfig(options ...Option) Config {
	var c Config
	for _, o := range options {
		o.apply(&c)
	}
	if c.Fonts == nil {
		c.Fonts = layout.NewFonts()
	}
	if c.MaxPages <= 0 {
		c.MaxPages = DefaultMaxPages
	}
	return c
}

// WithFonts sets the fonts to draw with. Painting fails on text without one.
func WithFonts(f *layout.Fonts) Option { return option(func(c *Config) { c.Fonts = f }) }

// WithLimits sets the limits for what painting reads from the file.
func WithLimits(l diag.Limits) Option { return option(func(c *Config) { c.Limits = l }) }

// WithMaxPages stops after n pages; zero or less means [DefaultMaxPages].
func WithMaxPages(n int) Option { return option(func(c *Config) { c.MaxPages = n }) }

// WithHidden also paints the slides that are hidden from the show, and the
// hidden sheets of a workbook.
func WithHidden() Option { return option(func(c *Config) { c.Hidden = true }) }

// Output is something a presentation prints.
type Output uint8

// The outputs.
const (
	// Slides is one page for each slide, at the size of the slide.
	Slides Output = iota
	// NotesPages is one page for each slide with its speaker notes below it.
	NotesPages
	// Handouts are pages of several slides each.
	Handouts
)

// WithOutput chooses what a presentation prints; several outputs follow one
// another.
func WithOutput(outputs ...Output) Option {
	return option(func(c *Config) { c.Outputs = outputs })
}

// WithHandoutsPerPage sets the number of slides on a handout page: 1, 2, 3, 4,
// 6 or 9. Without it there are 6.
func WithHandoutsPerPage(n int) Option { return option(func(c *Config) { c.PerPage = n }) }

// WithLocalLinks keeps file addresses and network paths (\\host\share) as
// links, which are otherwise left as text. It is for documents from a source
// that is trusted: opening such a link can run a program or hand the reader's
// credentials to the host. Script and data addresses are never kept.
func WithLocalLinks() Option { return option(func(c *Config) { c.LocalLinks = true }) }
