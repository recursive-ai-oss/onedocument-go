// Package origin keeps the file a document was converted from, so that saving
// the document back to OpenDocument does not rewrite what nobody changed.
package origin

import (
	"bytes"
	"maps"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/odf"
)

// Source is the file a document was converted from.
type Source struct {
	data []byte
	// Whole reports that the conversion lost and repaired nothing, so that the
	// document holds everything the file does.
	whole bool
}

// Keep remembers the file of a package that has just been converted, or
// returns nil when there is nothing to keep: an encrypted file is never
// copied, since the copy would be asked for without its password.
func Keep(p *odf.Package, loss *diag.LossReport, defects int) *Source {
	if p.Encrypted() {
		return nil
	}
	var b bytes.Buffer
	if _, err := p.WriteTo(&b); err != nil {
		return nil
	}
	return &Source{data: b.Bytes(), whole: len(loss.Losses()) == 0 && defects == 0 && !scripted(p)}
}

// scripted reports that a document holds macros, which no conversion carries.
// Such a file is never written back whole: whoever saves the document must not
// get code that the document did not show.
func scripted(p *odf.Package) bool {
	for f := range p.Files() {
		if strings.HasPrefix(f.Name, "Basic/") || strings.HasPrefix(f.Name, "Scripts/") {
			return true
		}
	}
	scripts, err := p.Elements("scripts")
	if err != nil {
		return true
	}
	for _, s := range scripts {
		if !s.FirstElement().IsZero() {
			return true
		}
	}
	return false
}

// Apply returns the package to save in place of out, the export of a document
// converted from s. again converts and exports the file of s as it was. When
// that gives what out holds, the document is unchanged and the file itself is
// returned. flat says which form is being written. Otherwise out is returned, with the files of s that no conversion
// reads carried over.
func (s *Source) Apply(out *odf.Package, flat bool, loss *diag.LossReport, lim diag.Limits,
	again func(*odf.Package) (*odf.Package, *diag.LossReport, error)) (*odf.Package, error) {
	source, err := odf.OpenBytes(s.data, odf.WithLimits(lim))
	if err != nil {
		return nil, err
	}
	if s.whole && len(loss.Losses()) == 0 && source.MediaType() == out.MediaType() && source.Flat() == flat {
		first, err := odf.OpenBytes(s.data, odf.WithLimits(lim))
		if err != nil {
			return nil, err
		}
		before, _, err := again(first)
		if err != nil {
			return nil, err
		}
		same, err := equal(before, out)
		if err != nil || same {
			return source, err
		}
	}
	if flat || source.Flat() {
		return out, nil
	}
	for f := range source.Files() {
		// Settings of the user interface and metadata of the package (Part 2,
		// 4): nothing of the content of the document is in them.
		if !strings.HasPrefix(f.Name, "Configurations2/") && f.Name != "manifest.rdf" || out.Has(f.Name) {
			continue
		}
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		data, err := source.Read(f.Name)
		if err != nil {
			return nil, err
		}
		if err := out.Set(f.Name, f.MediaType, data); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func equal(a, b *odf.Package) (bool, error) {
	x, err := contents(a)
	if err != nil {
		return false, err
	}
	y, err := contents(b)
	if err != nil {
		return false, err
	}
	return maps.Equal(x, y), nil
}

func contents(p *odf.Package) (map[string]string, error) {
	out := map[string]string{}
	for f := range p.Files() {
		data, err := p.Read(f.Name)
		if err != nil {
			return nil, err
		}
		out[f.Name] = string(data)
	}
	return out, nil
}
