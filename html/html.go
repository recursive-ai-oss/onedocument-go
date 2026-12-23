// Package html holds what the HTML readers and writers share: the options for
// writing a page. Package html/htmldoc reads HTML into a word-processing
// document and writes a document as HTML; html/htmlsheet writes a workbook and
// html/htmlslides a presentation.
//
// The options go to the writers:
//
//	doc := document.New()
//	if _, err := htmldoc.Write(os.Stdout, doc, html.Fragment()); err != nil {
//		return err
//	}
//
// A written page holds nothing that runs: every name, font, colour, address
// and piece of text from the file is escaped for the place it is written to,
// and links keep only the schemes http, https, mailto, tel, ftp and ftps,
// relative targets and places in the page. Links to local files and network
// paths are left out unless [KeepLocalLinks] is given.
package html

import "recursiveai.org/go/onedocument/internal/htmlwrite"

// Image is a picture of the file being written, as it is offered to the
// function of [WithImages]. Name is a file name such as "image1.png", not used
// twice in one page.
type Image struct {
	Name        string
	ContentType string
	Data        []byte
}

// Option changes how a page is written. Without options a whole page is
// written, pictures are held in it as data: addresses, and hidden content is
// left out.
type Option interface{ apply(*htmlwrite.Config) }

type optionFunc func(*htmlwrite.Config)

func (f optionFunc) apply(c *htmlwrite.Config) { f(c) }

// The writers of the subpackages take the options as this package's type.
func init() {
	htmlwrite.Apply = func(o any, c *htmlwrite.Config) { o.(Option).apply(c) }
}

// Fragment writes the content alone, without the html, head and body elements
// and without a style sheet.
func Fragment() Option { return optionFunc(func(c *htmlwrite.Config) { c.Fragment = true }) }

// IncludeHidden writes hidden text, hidden sheets, rows, columns and slides
// too.
func IncludeHidden() Option {
	return optionFunc(func(c *htmlwrite.Config) { c.IncludeHidden = true })
}

// KeepLocalLinks writes links to files of this computer or of another one:
// file: addresses, drive paths, network paths such as \\host\share or //host
// and paths that begin with a backslash. Without it they are written as their
// text, because following one can open a file or send the reader's
// credentials to a server.
func KeepLocalLinks() Option {
	return optionFunc(func(c *htmlwrite.Config) { c.LocalLinks = true })
}

// WithTitle gives the title of the page in place of the file's own.
func WithTitle(title string) Option {
	return optionFunc(func(c *htmlwrite.Config) { c.Title = title })
}

// WithImages offers every picture to sink, which returns the address to write
// for it, or false to keep the picture in the page. The address is written as
// given: it is the caller's.
func WithImages(sink func(Image) (address string, ok bool)) Option {
	return optionFunc(func(c *htmlwrite.Config) {
		if sink != nil {
			c.Sink = func(i htmlwrite.Image) (string, bool) { return sink(Image(i)) }
		} else {
			c.Sink = nil
		}
	})
}
