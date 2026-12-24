package opc

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"recursiveai.org/go/onedocument/internal/atomicfile"
	"recursiveai.org/go/onedocument/internal/zipio"
)

type counter struct {
	w io.Writer
	n int64
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// WriteTo writes the package in the form it was read from: zip, or Flat OPC.
// The same package and changes always give the same bytes.
func (p *Package) WriteTo(w io.Writer) (int64, error) {
	return p.WriteToContext(context.Background(), w)
}

// WriteToContext is [Package.WriteTo], abandoned between parts when ctx is
// done.
func (p *Package) WriteToContext(ctx context.Context, w io.Writer) (int64, error) {
	if p.flat != nil {
		return p.writeFlat(ctx, w)
	}
	return p.writeZip(ctx, w)
}

// WriteZipTo writes the package as a zip, whatever it was read from.
func (p *Package) WriteZipTo(w io.Writer) (int64, error) { return p.writeZip(context.Background(), w) }

// WriteFlatTo writes the package as Flat OPC, whatever it was read from.
func (p *Package) WriteFlatTo(w io.Writer) (int64, error) {
	return p.writeFlat(context.Background(), w)
}

// sync brings the stored items up to date with the content types and the
// relationships that have been changed, and returns the items to write with the
// content that replaces their own.
func (p *Package) sync() ([]*item, map[*item][]byte) {
	items := slices.Clone(p.items)
	fresh := map[*item][]byte{}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, k := range slices.Sorted(maps.Keys(p.loaded)) {
		r := p.loaded[k]
		if !r.changed {
			continue
		}
		it := p.rels[k]
		switch {
		case r.Len() == 0:
			// A Relationships part is removed with its last relationship.
			items = slices.DeleteFunc(items, func(o *item) bool { return o == it })
			continue
		case it == nil:
			it = &item{kind: relsItem, name: relationshipsName(r.owner)}
			at := len(items)
			if r.owner == "" {
				at = slices.IndexFunc(items, func(o *item) bool { return o.kind == typesItem }) + 1
			}
			items = slices.Insert(items, at, it)
			p.types.set(it.name, relationshipsType)
		}
		fresh[it] = r.marshal()
	}
	for _, it := range items {
		if it.kind == typesItem && (p.types.changed || it.entry == nil) {
			fresh[it] = p.types.marshal()
		}
	}
	return items, fresh
}

func (p *Package) writeZip(ctx context.Context, w io.Writer) (int64, error) {
	items, fresh := p.sync()
	if !slices.ContainsFunc(items, func(it *item) bool { return it.kind == typesItem }) {
		// A package read from Flat OPC has no content types stream yet.
		it := &item{kind: typesItem, name: contentTypesName}
		items = slices.Insert(items, 0, it)
		fresh[it] = p.types.marshal()
	}
	c := &counter{w: w}
	zw := zipio.NewWriter(c)
	if err := zw.SetComment(p.comment); err != nil {
		return c.n, err
	}
	ahead := packAhead(zw, items, fresh)
	defer ahead.stop()
	for i, it := range items {
		if err := ctx.Err(); err != nil {
			return c.n, err
		}
		var err error
		if p, ok, failed := ahead.take(i); ok {
			if err = failed; err == nil {
				err = zw.AddPacked(itemHeader(it), p)
			}
		} else {
			err = writeItem(zw, it, fresh[it])
		}
		if err != nil {
			return c.n, err
		}
	}
	err := zw.Close()
	return c.n, err
}

func writeItem(zw *zipio.Writer, it *item, data []byte) error {
	data, source, copied := itemContent(it, data)
	if copied {
		return zw.Copy(it.entry)
	}
	h := itemHeader(it)
	if source == nil {
		return zw.Add(h, data)
	}
	dst, err := zw.Create(h)
	if err != nil {
		return err
	}
	if _, err := source.WriteTo(dst); err != nil {
		return err
	}
	return dst.Close()
}

// itemContent is what an item is written from: its bytes, a source that streams
// them, or the entry it was read from, which is copied as it is. fresh is the
// content made for this writing, if any.
func itemContent(it *item, fresh []byte) (data []byte, source io.WriterTo, copied bool) {
	if fresh != nil {
		return fresh, nil, false
	}
	if it.part != nil && it.part.writer != nil {
		return nil, it.part.writer, false
	}
	return it.data, nil, it.data == nil && it.entry != nil
}

func itemHeader(it *item) zipio.Header {
	e := it.entry
	if e == nil {
		return zipio.Header{Name: itemName(it.name), Method: zipio.Deflate}
	}
	h := zipio.Header{Name: e.Name, Comment: e.Comment, Method: e.Method, DOSDate: e.DOSDate,
		DOSTime: e.DOSTime, ExternalAttrs: e.ExternalAttrs}
	if h.Method != zipio.Store {
		h.Method = zipio.Deflate
	}
	return h
}

// SaveFile writes the package to a file in the form of [Package.WriteTo]. The
// content goes to a temporary file beside path, which is then renamed over it,
// so a failure leaves an existing file as it was. An existing file keeps its
// permissions. path may be the file the package was opened from.
func (p *Package) SaveFile(path string) error { return p.SaveFileContext(context.Background(), path) }

// SaveFileContext is [Package.SaveFile], abandoned when ctx is done.
func (p *Package) SaveFileContext(ctx context.Context, path string) error {
	return p.SaveFileFunc(ctx, path, func(w io.Writer) error {
		_, err := p.WriteToContext(ctx, w)
		return err
	})
}

// SaveFileFunc is [Package.SaveFileContext] with what goes into the file
// produced by write, such as the package encrypted. write may read the package.
// ctx is not passed to it.
func (p *Package) SaveFileFunc(ctx context.Context, path string, write func(io.Writer) error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	pending := atomicfile.NewTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	done := false
	defer func() {
		// Also when write panics.
		if !done {
			pending.Remove()
		}
	}()
	if err = write(pending); err != nil {
		if failed := pending.Err(); failed != nil {
			return failed
		}
		return err
	}
	tmp, err := pending.File()
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	mode := fs.FileMode(0o644)
	st, statErr := os.Stat(path)
	if statErr == nil {
		mode = st.Mode().Perm()
	}
	if err = tmp.Chmod(mode); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if p.file != nil && statErr == nil {
		if own, e := p.file.Stat(); e == nil && os.SameFile(own, st) {
			if err = p.detach(); err != nil {
				return err
			}
		}
	}
	return os.Rename(tmp.Name(), path)
}

// detach reads the whole input into memory and closes its file, which some
// systems require before it can be replaced.
func (p *Package) detach() error {
	data := make([]byte, p.size)
	if n, err := p.src.ReadAt(data, 0); n < len(data) {
		return err
	}
	p.src.mu.Lock()
	p.src.r = bytes.NewReader(data)
	p.src.mu.Unlock()
	return p.Close()
}
