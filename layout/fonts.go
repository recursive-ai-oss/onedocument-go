package layout

import (
	"cmp"
	"errors"
	"io/fs"
	"iter"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/textcore"
	"recursiveai.org/go/onefont"
)

// SubstitutionKind says how close the font used is to the one asked for.
type SubstitutionKind uint8

// The kinds of substitution.
const (
	// Exact is the family that was asked for.
	Exact SubstitutionKind = iota
	// MetricCompatible is a family designed with the same advance widths, so
	// lines break where they would.
	MetricCompatible
	// Approximate is a similar design with other widths.
	Approximate
	// Generic is whatever there is.
	Generic
)

// String returns "exact", "metric-compatible", "approximate" or "generic".
func (k SubstitutionKind) String() string {
	switch k {
	case Exact:
		return "exact"
	case MetricCompatible:
		return "metric-compatible"
	case Approximate:
		return "approximate"
	}
	return "generic"
}

// Substitution records that a family was not available and another was used.
type Substitution struct {
	Requested, Actual string
	Kind              SubstitutionKind
}

// Families designed to the metrics of another.
var metricCompatible = map[string]string{
	"arial": "liberation sans", "helvetica": "liberation sans",
	"times new roman": "liberation serif", "times": "liberation serif",
	"courier new": "liberation mono", "courier": "liberation mono",
	"calibri": "carlito", "cambria": "caladea",
}

// Stand-ins whose widths differ.
var approximate = map[string]string{
	"aptos": "carlito", "aptos display": "carlito", "aptos narrow": "carlito", "calibri light": "carlito",
	"segoe ui": "carlito", "aptos serif": "liberation serif", "georgia": "liberation serif",
	"constantia": "liberation serif", "palatino linotype": "liberation serif",
	"arial narrow": "liberation sans", "tahoma": "liberation sans", "verdana": "liberation sans",
	"trebuchet ms": "liberation sans", "consolas": "liberation mono", "lucida console": "liberation mono",
	"cascadia code": "liberation mono", "cascadia mono": "liberation mono",
}

// fontEntry is one face of a set, parsed when first needed.
type fontEntry struct {
	family       string
	bold, italic bool
	// own marks a font put in front by preferring: it serves its own family,
	// and stands in for others only when the set has nothing else.
	own     bool
	once    sync.Once
	load    func() (*onefont.Face, error)
	face    *onefont.Face
	metrics onefont.Metrics
}

func (e *fontEntry) get() *onefont.Face {
	e.once.Do(func() {
		if f, err := e.load(); err == nil {
			e.face, e.metrics = f, f.Metrics()
		}
	})
	return e.face
}

// Fonts is the set of fonts layout may draw with. The zero value is an empty
// set. Add to it before using it: adding while a layout runs is a race.
type Fonts struct {
	entries  []*fontEntry
	fallback []*fontEntry
	provider *provided
	// hints maps a family, in lower case, to the kind of its design.
	hints map[string]string
}

// NewFonts returns an empty set.
func NewFonts() *Fonts { return &Fonts{} }

// Add adds a TrueType or OpenType font, or every face of a collection, under
// the family name the font states. The data is retained. It fails with
// [diag.ErrFormat] for data that is not a font.
func (f *Fonts) Add(data []byte) error {
	entries, err := parseFaces(data, "")
	if err != nil {
		return err
	}
	f.entries = append(f.entries, entries...)
	return nil
}

// AddFallback adds a font like [Fonts.Add] and also offers it, before the
// others, for characters that the font of a piece of text does not have.
func (f *Fonts) AddFallback(data []byte) error {
	entries, err := parseFaces(data, "")
	if err != nil {
		return err
	}
	f.entries = append(f.entries, entries...)
	f.fallback = append(f.fallback, entries...)
	return nil
}

// Fallback offers a family already in the set for characters that other fonts
// lack, in the order of the calls. It reports whether the set has the family.
func (f *Fonts) Fallback(family string) bool {
	found := false
	for _, e := range f.entries {
		if strings.EqualFold(e.family, family) {
			f.fallback, found = append(f.fallback, e), true
		}
	}
	return found
}

func parseFaces(data []byte, family string) ([]*fontEntry, error) {
	n, err := onefont.NumFaces(data)
	if err != nil {
		return nil, diag.NewError(diag.ErrFormat, "layout.font", diag.Location{}, err.Error())
	}
	var out []*fontEntry
	for i := range min(n, 64) {
		face, err := onefont.Parse(data, onefont.WithFace(i))
		if err != nil {
			return nil, diag.NewError(diag.ErrFormat, "layout.font", diag.Location{}, err.Error())
		}
		m := face.Metrics()
		name := family
		if name == "" {
			name = face.Name(onefont.NameFamily)
		}
		e := &fontEntry{family: name, bold: m.IsBold, italic: m.IsItalic, load: func() (*onefont.Face, error) { return face, nil }}
		out = append(out, e)
	}
	return out, nil
}

// maxFontFile bounds one font file read from a directory.
const maxFontFile = 128 << 20

// AddDir adds the fonts in a directory and its subdirectories. Files that are
// not fonts are passed over. A font's data is read again when it is first used.
func (f *Fonts) AddDir(dir string) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == dir {
				return err
			}
			return nil
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".ttf", ".otf", ".ttc":
		default:
			return nil
		}
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() || info.Size() > maxFontFile {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		entries, err := parseFaces(data, "")
		if err != nil {
			return nil
		}
		for i, e := range entries {
			e.load = func() (*onefont.Face, error) {
				data, err := os.ReadFile(path)
				if err != nil {
					return nil, err
				}
				return onefont.Parse(data, onefont.WithFace(i))
			}
		}
		f.entries = append(f.entries, entries...)
		return nil
	})
}

// AddSystem adds the fonts installed on the machine, from the usual font
// directories of its operating system. Layout then depends on what is
// installed. For a family that nothing is made to stand in for, the common
// Latin families are tried before the others of the machine, which may be made
// for another script.
func (f *Fonts) AddSystem() error {
	start := len(f.entries)
	defer func() { latinFirst(f.entries[start:]) }()
	home, _ := os.UserHomeDir()
	var dirs []string
	switch runtime.GOOS {
	case "windows":
		dirs = []string{filepath.Join(os.Getenv("WINDIR"), "Fonts"), filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "Windows", "Fonts")}
	case "darwin":
		dirs = []string{"/System/Library/Fonts", "/Library/Fonts", filepath.Join(home, "Library", "Fonts")}
	default:
		dirs = []string{"/usr/share/fonts", "/usr/local/share/fonts", filepath.Join(home, ".local", "share", "fonts"), filepath.Join(home, ".fonts")}
	}
	for _, dir := range dirs {
		if err := f.AddDir(dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// latinFirst moves the common Latin families to the front, keeping the order of
// the others.
func latinFirst(entries []*fontEntry) {
	rank := func(e *fontEntry) int {
		for i, family := range []string{"liberation sans", "arial", "dejavu sans", "noto sans"} {
			if strings.EqualFold(e.family, family) {
				return i
			}
		}
		return math.MaxInt
	}
	slices.SortStableFunc(entries, func(a, b *fontEntry) int { return cmp.Compare(rank(a), rank(b)) })
}

// preferring returns a set that looks in the given fonts before those of f,
// which is not changed. Each serves the family it is given: for a family the
// set lacks, or a character the font of a text lacks, the fonts of f are tried
// first. Data that is not a font is passed over.
func (f *Fonts) preferring(faces ...textcore.FontFace) *Fonts {
	var first []*fontEntry
	for _, face := range faces {
		if got, err := parseFaces(face.Data, face.Family); err == nil && len(got) > 0 {
			got[0].bold, got[0].italic, got[0].own = face.Bold, face.Italic, true
			first = append(first, got[0])
		}
	}
	return &Fonts{entries: append(first, f.entries...), fallback: f.fallback, provider: f.provider, hints: f.hints}
}

// standIns iterates over the fonts in the order they stand in for a family or
// a character: those put in front by Preferring come last.
func standIns(entries []*fontEntry) iter.Seq[*fontEntry] {
	return func(yield func(*fontEntry) bool) {
		for _, own := range []bool{false, true} {
			for _, e := range entries {
				if e.own == own && !yield(e) {
					return
				}
			}
		}
	}
}

// find returns the face of a family that is closest in weight and slant.
func (f *Fonts) find(family string, bold, italic bool) *fontEntry {
	var named []*fontEntry
	for _, e := range f.entries {
		if strings.EqualFold(e.family, family) {
			named = append(named, e)
		}
	}
	return closest(named, bold, italic)
}

// closest returns the usable face of those given that is closest in weight and
// slant.
func closest(faces []*fontEntry, bold, italic bool) *fontEntry {
	var best *fontEntry
	score := -1
	for _, e := range faces {
		s := 0
		if e.bold == bold {
			s += 2
		}
		if e.italic == italic {
			s++
		}
		if s > score && e.get() != nil {
			best, score = e, s
		}
	}
	return best
}

// match resolves a requested family. The entry is nil only for a set without a
// usable font.
func (f *Fonts) match(family string, bold, italic bool) (*fontEntry, SubstitutionKind) {
	e := f.find(family, bold, italic)
	if f.provider != nil && (e == nil || !e.own) {
		if p := f.provider.entry(family, bold, italic); p != nil {
			return p, Exact
		}
	}
	if e != nil {
		return e, Exact
	}
	key := strings.ToLower(family)
	if s, ok := metricCompatible[key]; ok {
		if e := f.find(s, bold, italic); e != nil {
			return e, MetricCompatible
		}
	}
	if s, ok := approximate[key]; ok {
		if e := f.find(s, bold, italic); e != nil {
			return e, Approximate
		}
	}
	for _, s := range kindStandIns[f.hints[key]] {
		if e := f.find(s, bold, italic); e != nil {
			return e, Generic
		}
	}
	for e := range standIns(f.entries) {
		if e.get() != nil {
			if g := f.find(e.family, bold, italic); g != nil {
				return g, Generic
			}
		}
	}
	return nil, Generic
}

// covering returns a face that has the character, or nil.
func (f *Fonts) covering(r rune, bold, italic bool) *fontEntry {
	for _, list := range [][]*fontEntry{f.fallback, f.entries} {
		for e := range standIns(list) {
			if face := e.get(); face != nil && face.GlyphIndex(r) != 0 {
				if g := f.find(e.family, bold, italic); g != nil && g.get().GlyphIndex(r) != 0 {
					return g
				}
				return e
			}
		}
	}
	return nil
}
