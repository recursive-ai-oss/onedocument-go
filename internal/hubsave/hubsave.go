// Package hubsave is how the typed models of the three kinds of file are saved.
package hubsave

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/atomicfile"
	"recursiveai.org/go/onedocument/internal/unseal"
	"recursiveai.org/go/onedocument/officecrypt"
	"recursiveai.org/go/onedocument/opc"
)

// Target says what a save under path writes: one of the family's formats, as
// its extension names it, and whether as Flat OPC, which ".xml" names. Without
// an extension the model keeps the format and form it has.
func Target(path string, family []format.Format, current format.Format, flat bool) (format.Format, bool, error) {
	ext := filepath.Ext(path)
	switch {
	case ext == "":
		return current, flat, nil
	case strings.EqualFold(ext, ".xml"):
		return current, true, nil
	}
	if to := format.ByExtension(path); slices.Contains(family, to) {
		return to, false, nil
	}
	return 0, false, diag.NewError(diag.ErrUnsupported, "unsupported.extension", diag.Location{},
		"this kind of file is not saved with the extension "+ext+"; other formats are written by their packages or by conversion")
}

type counter struct {
	w io.Writer
	n int64
}

func (c *counter) Write(b []byte) (int, error) {
	n, err := c.w.Write(b)
	c.n += int64(n)
	return n, err
}

// Write runs write, encrypting what it produces when p is not nil.
func Write(ctx context.Context, w io.Writer, p *officecrypt.Protection, flat bool, write func(io.Writer) (int64, error)) (int64, error) {
	if p == nil {
		return write(w)
	}
	if flat {
		return 0, unseal.Refuse(p, "a Flat OPC file")
	}
	var plain bytes.Buffer
	if _, err := write(&plain); err != nil {
		return 0, err
	}
	c := &counter{w: w}
	err := p.Seal(ctx, c, plain.Bytes())
	return c.n, err
}

// File writes pkg to path, in the flat or the zip form, encrypted when p is not
// nil. A failure leaves an existing file as it was.
func File(ctx context.Context, path string, pkg *opc.Package, p *officecrypt.Protection, flat bool) error {
	if p == nil && flat == pkg.Flat() {
		return pkg.SaveFileContext(ctx, path)
	}
	return pkg.SaveFileFunc(ctx, path, func(w io.Writer) error {
		w = atomicfile.Writer(ctx, w)
		_, err := Write(ctx, w, p, flat, func(w io.Writer) (int64, error) {
			if flat {
				return pkg.WriteFlatTo(w)
			}
			return pkg.WriteZipTo(w)
		})
		return err
	})
}
