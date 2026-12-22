package odf

import (
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// ManifestEntry is one line of META-INF/manifest.xml (Part 2, 4).
type ManifestEntry struct {
	Path, MediaType, Version string
	Encrypted                bool
}

// readManifest parses the manifest and returns the media type it gives the
// package. A missing or damaged manifest is a defect, not an error, unless it
// exceeds a limit.
func (p *Package) readManifest() (string, error) {
	e := p.byName[manifestPart]
	if e == nil {
		p.repair("packaging.odf-no-manifest", manifestPart, "the manifest is missing")
		return "", nil
	}
	data, err := p.load(e)
	if err != nil {
		return "", err
	}
	doc, err := markup.Parse(data, markup.WithLimits(p.lim), markup.WithPart(manifestPart))
	if err != nil || !doc.Root().Is(NSManifest, "manifest") {
		p.repair("packaging.odf-bad-manifest", manifestPart, "the manifest cannot be read")
		return "", nil
	}
	p.manifest, e.tree = doc, doc
	root := ""
	for n := range doc.Root().Elements() {
		if !n.Is(NSManifest, "file-entry") {
			continue
		}
		path, ok := n.Attr(NSManifest, "full-path")
		switch {
		case !ok:
			p.log.Add(diag.Defect{Code: "packaging.odf-manifest-entry", Severity: diag.Dropped,
				Message: "a line of the manifest names no file", Location: diag.Location{Part: manifestPart}})
		case path != "/" && !strings.HasSuffix(path, "/") && p.byName[path] == nil:
			p.repair("packaging.odf-missing-file", manifestPart, "the manifest lists a file that is not there")
		}
		if path == "/" {
			root, _ = n.Attr(NSManifest, "media-type")
		}
		if enc := n.Child(NSManifest, "encryption-data"); !enc.IsZero() {
			if f := p.byName[path]; f != nil {
				size, _ := n.Attr(NSManifest, "size")
				f.enc = &encryption{data: enc, size: size}
			}
		}
	}
	return root, nil
}

// Manifest returns the lines of the manifest. A flat document has none.
func (p *Package) Manifest() []ManifestEntry {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.manifest == nil {
		return nil
	}
	var out []ManifestEntry
	for n := range p.manifest.Root().Elements() {
		if !n.Is(NSManifest, "file-entry") {
			continue
		}
		var m ManifestEntry
		m.Path, _ = n.Attr(NSManifest, "full-path")
		m.MediaType, _ = n.Attr(NSManifest, "media-type")
		m.Version, _ = n.Attr(NSManifest, "version")
		m.Encrypted = !n.Child(NSManifest, "encryption-data").IsZero()
		out = append(out, m)
	}
	return out
}

func (p *Package) manifestVersion() string {
	for _, m := range p.Manifest() {
		if m.Path == "/" {
			return m.Version
		}
	}
	return ""
}

func (p *Package) line(path string) markup.Node {
	for n := range p.manifest.Root().Elements() {
		if v, _ := n.Attr(NSManifest, "full-path"); v == path && n.Is(NSManifest, "file-entry") {
			return n
		}
	}
	return markup.Node{}
}

// list adds or retypes a line of the manifest, creating the manifest a damaged
// package lacks. p.mu is held.
func (p *Package) list(path, mediaType string) error {
	if p.manifest == nil {
		if err := p.makeManifest(); err != nil {
			return err
		}
	}
	n := p.line(path)
	if n.IsZero() {
		root := p.manifest.Root()
		prefix := root.Prefix()
		if prefix != "" {
			prefix += ":"
		}
		var err error
		n, err = root.AppendXML("<" + prefix + "file-entry " + prefix + `full-path="` + markup.Escape(path) + `" ` +
			prefix + `media-type=""/>`)
		if err != nil {
			return err
		}
	}
	return n.SetAttr(NSManifest, "media-type", mediaType)
}

func (p *Package) unlist(path string) {
	if p.manifest == nil {
		return
	}
	if n := p.line(path); !n.IsZero() {
		_ = n.Remove()
	}
}

// makeManifest builds the manifest of a package that has none. p.mu is held.
func (p *Package) makeManifest() error {
	doc, err := markup.Parse([]byte(xmlHeader + `<manifest:manifest xmlns:manifest="` + NSManifest +
		`" manifest:version="1.3"><manifest:file-entry manifest:full-path="/" manifest:version="1.3" manifest:media-type="` +
		markup.Escape(p.mediaType) + `"/></manifest:manifest>`))
	if err != nil {
		return err
	}
	p.manifest = doc
	e := p.byName[manifestPart]
	if e == nil {
		e = &entry{name: manifestPart}
		p.entries = append(p.entries, e)
		p.byName[manifestPart] = e
	}
	e.tree, e.zip, e.read = doc, nil, true
	p.changed = true
	for _, f := range p.entries {
		if f.name != mimetypePart && f.name != manifestPart && !f.isDir() {
			if err := p.list(f.name, guessType(f.name)); err != nil {
				return err
			}
		}
	}
	return nil
}
