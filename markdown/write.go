package markdown

import "recursiveai.org/go/onedocument/internal/mdwrite"

// Picture is a picture of the file being written, as it is offered to the
// function of [WithImages]. Name is a file name such as "image1.png", not used
// twice in one file.
type Picture = mdwrite.Image

// WriteOption changes how a file is written as Markdown. Without options
// hidden content is left out and pictures are named "media/imageN.ext", their
// bytes not written.
type WriteOption = mdwrite.Option

// IncludeHidden writes hidden text, hidden sheets, rows, columns and slides
// too.
func IncludeHidden() WriteOption {
	return mdwrite.Make(func(c *mdwrite.Config) { c.IncludeHidden = true })
}

// KeepLocalLinks writes links to files of this computer or of another one:
// file: addresses, drive paths, network paths such as \\host\share or //host
// and paths that begin with a backslash. Without it they are written as their
// text.
func KeepLocalLinks() WriteOption {
	return mdwrite.Make(func(c *mdwrite.Config) { c.LocalLinks = true })
}

// WithImages offers every picture to sink, which returns the address to write
// for it, or false for the default name.
func WithImages(sink func(Picture) (address string, ok bool)) WriteOption {
	return mdwrite.Make(func(c *mdwrite.Config) { c.Sink = sink })
}
