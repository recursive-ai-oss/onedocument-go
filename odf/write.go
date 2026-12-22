package odf

import (
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"recursiveai.org/go/onedocument/internal/zipio"
	"recursiveai.org/go/onedocument/markup"
)

// WriteTo saves the document in the form it has: a ZIP package or flat XML. A
// flat document that was not changed is written as it was read. A package
// copies the stored bytes of every entry that was not changed; mimetype is
// always first, stored, and the manifest is brought in line with the files.
//
// An encrypted document that was not changed is written as it was read. A
// changed one, and one [Package.SetPassword] was called on, is encrypted as
// LibreOffice does it now: the whole package as one entry, with AES-256-GCM
// and a key from Argon2id.
func (p *Package) WriteTo(w io.Writer) (int64, error) {
	c := &counter{w: w}
	if p.flat != nil {
		_, err := p.flat.WriteTo(c)
		return c.n, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return c.n, p.writeZip(c)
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

func (p *Package) modified() bool {
	if p.changed {
		return true
	}
	for _, e := range p.entries {
		if e.tree != nil && e.tree.Modified() {
			return true
		}
	}
	return false
}

func (p *Package) writeZip(w io.Writer) error {
	if p.encrypted {
		if !p.modified() {
			if p.outer != nil {
				return p.copyZip(w, p.outer)
			}
			return p.copyZip(w, p)
		}
		if err := p.unseal(); err != nil {
			return err
		}
	}
	if err := p.reconcile(); err != nil {
		return err
	}
	if p.seal != "" {
		return p.writeSealed(w)
	}
	return p.copyZip(w, p)
}

// copyZip writes the entries of source.
func (p *Package) copyZip(w io.Writer, source *Package) error {
	z := zipio.NewWriter(w)
	if err := z.SetComment(source.comment); err != nil {
		return err
	}
	if err := z.Add(zipio.Header{Name: mimetypePart, Method: zipio.Store}, []byte(source.mediaType)); err != nil {
		return err
	}
	for _, e := range source.entries {
		var err error
		switch {
		case e.name == mimetypePart:
			continue
		case e.tree != nil && e.tree.Modified():
			err = z.Add(zipio.Header{Name: e.name, Method: zipio.Deflate}, e.tree.Bytes())
		case e.zip != nil:
			err = z.Copy(e.zip)
		default:
			method := zipio.Deflate
			if e.isDir() || len(e.data) == 0 {
				method = zipio.Store
			}
			err = z.Add(zipio.Header{Name: e.name, Method: method}, e.data)
		}
		if err != nil {
			return err
		}
	}
	return z.Close()
}

// reconcile makes the manifest list exactly the files (Part 2, 3.2). A sound
// manifest is not touched. p.mu is held.
func (p *Package) reconcile() error {
	if p.manifest == nil {
		return p.makeManifest()
	}
	listed := map[string]bool{}
	var drop []markup.Node
	for n := range p.manifest.Root().Elements() {
		if !n.Is(NSManifest, "file-entry") {
			continue
		}
		path, _ := n.Attr(NSManifest, "full-path")
		switch {
		case path == "/":
			if t, _ := n.Attr(NSManifest, "media-type"); t != p.mediaType {
				if err := n.SetAttr(NSManifest, "media-type", p.mediaType); err != nil {
					return err
				}
			}
		case listed[path], path == mimetypePart, path == manifestPart,
			!strings.HasSuffix(path, "/") && p.byName[path] == nil:
			drop = append(drop, n)
		}
		listed[path] = true
	}
	for _, n := range drop {
		if err := n.Remove(); err != nil {
			return err
		}
	}
	for _, e := range p.entries {
		if !listed[e.name] && !e.isDir() && e.name != mimetypePart && !strings.HasPrefix(e.name, "META-INF/") {
			if err := p.list(e.name, guessType(e.name)); err != nil {
				return err
			}
		}
	}
	return nil
}

func guessType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".xml":
		return "text/xml"
	case ".rdf":
		return "application/rdf+xml"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".svg":
		return "image/svg+xml"
	}
	return ""
}

// SaveFile writes the document to a file through a temporary file beside it,
// which then takes its place.
func (p *Package) SaveFile(name string) error {
	f, err := os.CreateTemp(filepath.Dir(name), ".odf-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = p.WriteTo(f)
	if e := f.Chmod(0o644); err == nil {
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), name)
}
