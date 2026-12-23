package layout

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"
	"strings"
	"sync"
)

// FontProvider gives the font that draws a family in a style: the data of a
// TrueType or OpenType font, or of a collection, whose face closest in weight
// and slant is used. It returns nil for a request it leaves to the set.
type FontProvider func(family string, bold, italic bool) []byte

// SetProvider puts a source of fonts of the caller's in front of the set: p is
// asked for every family a document names before the set is looked in, once for
// each family and style, and what it returns counts as the family asked for.
// Fonts a document embeds still come first for their own families. The data is
// retained. Data that is not a font is passed over. Calls of p do not overlap,
// and p must not use the set it serves. A nil p removes the provider. Call it
// before using the set, as [Fonts.Add].
func (f *Fonts) SetProvider(p FontProvider) {
	if p == nil {
		f.provider = nil
		return
	}
	f.provider = &provided{ask: p, found: map[providerKey]*fontEntry{}, parsed: map[[32]byte][]*fontEntry{}}
}

// maxProvided bounds the requests a provider is asked, as the names come from
// documents.
const maxProvided = 4096

type providerKey struct {
	family       string
	bold, italic bool
}

type provided struct {
	mu     sync.Mutex
	ask    FontProvider
	found  map[providerKey]*fontEntry
	parsed map[[32]byte][]*fontEntry
}

func (p *provided) entry(family string, bold, italic bool) *fontEntry {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := providerKey{strings.ToLower(family), bold, italic}
	if e, ok := p.found[key]; ok {
		return e
	}
	if len(p.found) >= maxProvided {
		return nil
	}
	var best *fontEntry
	if data := p.ask(family, bold, italic); len(data) > 0 {
		// The same font for several requests is one face, and so is written
		// once into a file.
		sum := sha256.Sum256(data)
		faces, ok := p.parsed[sum]
		if !ok {
			faces, _ = parseFaces(data, "")
			p.parsed[sum] = faces
		}
		best = closest(faces, bold, italic)
	}
	p.found[key] = best
	return best
}

// FontHint is what a document says about a font it names, which helps to choose
// a stand-in when the set lacks the family (ECMA-376 Part 1, 17.8.3).
type FontHint struct {
	Family string
	// Class is the w:family value of 17.8.3.10: "roman" has serifs, "swiss"
	// has none and "modern" has one width for all characters. Other values
	// say nothing.
	Class string
	// Panose is the PANOSE number of 17.8.3.13, twenty hexadecimal digits,
	// or empty. It decides before Class where it says anything.
	Panose string
}

// WithHints returns a set that chooses the stand-ins for missing families by
// what is said about them; f is not changed. Without a usable hint the choice
// is that of f.
func (f *Fonts) WithHints(hints ...FontHint) *Fonts {
	out := *f
	out.entries, out.fallback = slices.Clip(f.entries), slices.Clip(f.fallback)
	out.hints = maps.Clone(f.hints)
	for _, h := range hints {
		if kind := hintedKind(h); kind != "" {
			if out.hints == nil {
				out.hints = map[string]string{}
			}
			out.hints[strings.ToLower(h.Family)] = kind
		}
	}
	return &out
}

// hintedKind is "serif", "sans", "mono" or "".
func hintedKind(h FontHint) string {
	// PANOSE of Latin text (family kind 2): the second digit is the serif
	// style, 11 to 13 being without serifs, and a proportion of 9 is
	// monospaced.
	if p, err := hex.DecodeString(h.Panose); err == nil && len(p) == 10 && p[0] == 2 {
		switch {
		case p[3] == 9:
			return "mono"
		case p[1] >= 11 && p[1] <= 13:
			return "sans"
		case p[1] >= 2:
			return "serif"
		}
	}
	switch h.Class {
	case "roman":
		return "serif"
	case "swiss":
		return "sans"
	case "modern":
		return "mono"
	}
	return ""
}

// Families to stand in for a missing one of a kind, the first the set has.
var kindStandIns = map[string][]string{
	"serif": {"liberation serif", "caladea"},
	"sans":  {"liberation sans", "carlito"},
	"mono":  {"liberation mono"},
}
