package markdown

import "recursiveai.org/go/onedocument/internal/mdwrite"

// Picture is a picture of the file being written, as it is offered to the
// function of [WithImages]. Name is a file name such as "image1.png", not used
// twice in one file.
type Picture struct {
	Name        string
	ContentType string
	Data        []byte
}

// WriteOption changes how a file is written as Markdown. Without options
// hidden content is left out and pictures are named "media/imageN.ext", their
// bytes not written.
type WriteOption interface{ applyWrite(*mdwrite.Config) }

type writeOptionFunc func(*mdwrite.Config)

func (f writeOptionFunc) applyWrite(c *mdwrite.Config) { f(c) }

// The writers of the subpackages take the options as this package's type.
func init() {
	mdwrite.Apply = func(o any, c *mdwrite.Config) { o.(WriteOption).applyWrite(c) }
}

// IncludeHidden writes hidden text, hidden sheets, rows, columns and slides
// too.
func IncludeHidden() WriteOption {
	return writeOptionFunc(func(c *mdwrite.Config) { c.IncludeHidden = true })
}

// KeepLocalLinks writes links to files of this computer or of another one:
// file: addresses, drive paths, network paths such as \\host\share or //host
// and paths that begin with a backslash. Without it they are written as their
// text.
func KeepLocalLinks() WriteOption {
	return writeOptionFunc(func(c *mdwrite.Config) { c.LocalLinks = true })
}

// WithImages offers every picture to sink, which returns the address to write
// for it, or false for the default name.
func WithImages(sink func(Picture) (address string, ok bool)) WriteOption {
	return writeOptionFunc(func(c *mdwrite.Config) {
		if sink != nil {
			c.Sink = func(i mdwrite.Image) (string, bool) { return sink(Picture(i)) }
		} else {
			c.Sink = nil
		}
	})
}
