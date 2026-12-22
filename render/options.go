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
	// Hidden also paints hidden slides.
	Hidden bool
}

// Option configures painting.
type Option interface{ apply(*Config) }

type option func(*Config)

func (o option) apply(c *Config) { o(c) }

// NewConfig applies options to the defaults: an empty font set, the default
// limits, [DefaultMaxPages] and no hidden slides.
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

// WithHiddenSlides also paints the slides that are hidden from the show.
func WithHiddenSlides() Option { return option(func(c *Config) { c.Hidden = true }) }
