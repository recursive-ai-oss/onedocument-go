// Package common holds what reading the two Office 2003 XML formats shares:
// the source tree, the record of defects and losses, the values of attributes,
// link targets and the document properties.
package common

import (
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// The namespaces the two formats share.
const (
	NSOffice = "urn:schemas-microsoft-com:office:office"
	nsData   = "uuid:C2F41010-65B3-11d1-A29F-00AA00C14882"
)

// Parse reads a file whose root element must be the given one. The tree keeps
// the file as it was.
func Parse(data []byte, space, local string, lim diag.Limits) (*markup.Document, error) {
	d, err := markup.Parse(data, markup.WithLimits(lim))
	if err != nil {
		return nil, err
	}
	root := d.Root()
	if root.LocalName() != local || root.NamespaceURI() != space {
		return nil, diag.NewError(diag.ErrFormat, "xml2003.root", diag.At("", 0),
			"the root element is not "+local+" of "+space)
	}
	return d, nil
}

// ReadAll reads a whole file, refusing one past the size limit before
// allocating for it.
func ReadAll(r io.ReaderAt, size int64, lim diag.Limits) ([]byte, error) {
	lim = lim.WithDefaults()
	if size < 0 {
		return nil, diag.NewError(diag.ErrInvalid, "xml2003.size", diag.Location{}, "the size is negative")
	}
	if size > lim.MaxPartSize {
		return nil, limits.Exceeded("MaxPartSize", lim.MaxPartSize, diag.Location{})
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(io.NewSectionReader(r, 0, size), b); err != nil {
		return nil, err
	}
	return b, nil
}

// Reopen returns the limits under which a converted package is opened. The
// package was made from an input that the caller's limits already bounded, so
// the bounds that measure the package itself are widened.
func Reopen(lim diag.Limits) diag.Limits {
	lim = lim.WithDefaults()
	lim.MaxExpansionRatio = math.MaxInt64 / 2
	lim.MaxTotalSize = math.MaxInt64 / 2
	lim.MaxPartSize = max(lim.MaxPartSize, math.MaxInt32)
	lim.MaxXMLDepth += 32
	lim.MaxXMLNodes = max(lim.MaxXMLNodes, 1<<26)
	lim.MaxParts = max(lim.MaxParts, 1<<20)
	return lim
}

// Conversion collects what one conversion has to say about its input.
type Conversion struct {
	Stop *stop.Check // nil where nothing ends the work
	Lim  diag.Limits
	Log  *diag.Log
	Loss diag.LossReport
}

// NewConversion starts a conversion whose defects also go to log.
func NewConversion(lim diag.Limits) *Conversion {
	lim = lim.WithDefaults()
	return &Conversion{Lim: lim, Log: diag.NewLog(lim.MaxDefects)}
}

// At is the place of a node in the file.
func At(n markup.Node) diag.Location {
	if n.IsZero() {
		return diag.Location{}
	}
	return diag.At("", n.Offset())
}

// Repaired records damage at a node.
func (c *Conversion) Repaired(n markup.Node, code, message string) {
	c.Log.Add(diag.Defect{Code: "xml2003." + code, Severity: diag.Repaired, Message: message, Location: At(n)})
}

// Omit records something that is not carried over.
func (c *Conversion) Omit(n markup.Node, code, message string) {
	c.Loss.Add(code, diag.Omitted, At(n), message)
}

// Unmapped records an element with no counterpart.
func (c *Conversion) Unmapped(n markup.Node) {
	c.Omit(n, "unmapped", "elements with no counterpart are left out, such as "+Shorten(n.QName()))
}

// Shorten bounds text from a file that is quoted in a message.
func Shorten(s string) string {
	if len(s) <= 64 {
		return s
	}
	i := 64
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i] + "…"
}

// Int reads a whole number. A number with a fraction is rounded and reported
// by ok being true and exact false.
func Int(s string) (v int64, exact, ok bool) {
	s = strings.TrimSpace(s)
	if v, err := strconv.ParseInt(s, 10, 64); err == nil {
		return v, true, true
	}
	f, ok := Float(s)
	if !ok || math.Abs(f) > 1<<53 {
		return 0, false, false
	}
	return int64(math.Round(f)), false, true
}

// Float reads a finite number written with digits.
func Float(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" || strings.Trim(s, "+-.0123456789eE") != "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

// Escape writes text for element content or a quoted attribute value.
// Characters XML 1.0 cannot hold are replaced.
func Escape(s string) string {
	clean := true
	for i := 0; i < len(s); i++ {
		if b := s[i]; b < 0x20 || b >= 0x7f || b == '&' || b == '<' || b == '>' || b == '"' || b == '\'' {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '&':
			b.WriteString("&amp;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '"':
			b.WriteString("&quot;")
		case r == '\t':
			b.WriteString("&#9;")
		case r == '\n':
			b.WriteString("&#10;")
		case r == '\r':
			b.WriteString("&#13;")
		case r < 0x20 || r == 0xFFFE || r == 0xFFFF:
			b.WriteRune(utf8.RuneError)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Attr writes one attribute with a leading space.
func Attr(b *strings.Builder, name, value string) {
	b.WriteByte(' ')
	b.WriteString(name)
	b.WriteString(`="`)
	b.WriteString(Escape(value))
	b.WriteByte('"')
}

// SafeLink reports whether a link target may be carried into a converted file:
// a relative reference, or an address of a scheme that opens a page, a message
// or a file and runs nothing.
func SafeLink(target string) bool {
	// Programs that follow links ignore spaces and control characters around
	// and inside a scheme.
	t := strings.Map(func(r rune) rune {
		if r <= 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, target)
	i := strings.IndexAny(t, ":/\\?#")
	if i < 0 || t[i] != ':' {
		return true
	}
	if i == 1 {
		return true // a drive letter
	}
	switch strings.ToLower(t[:i]) {
	case "http", "https", "mailto", "ftp", "ftps", "file", "news", "nntp", "tel":
		return true
	}
	return false
}

// Time reads a date and time of the forms both formats write (ISO 8601).
func Time(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01-02T15:04:05Z07:00", "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil && t.Year() >= 1 && t.Year() <= 9999 {
			return t, true
		}
	}
	return time.Time{}, false
}

var propertyFields = map[string]docprops.Field{
	"Title": docprops.Title, "Subject": docprops.Subject, "Author": docprops.Creator,
	"Keywords": docprops.Keywords, "Description": docprops.Description, "LastAuthor": docprops.LastModifiedBy,
	"Category": docprops.Category, "Revision": docprops.Revision, "Created": docprops.Created,
	"LastSaved": docprops.Modified, "LastPrinted": docprops.LastPrinted,
}

// The extended properties that are written as they are (ECMA-376 Part 1, 22.2).
var propertyElements = map[string]bool{"Company": true, "Manager": true, "HyperlinkBase": true}

// Properties copies o:DocumentProperties and o:CustomDocumentProperties, the
// children of root, into a package.
func (c *Conversion) Properties(root markup.Node, pkg *opc.Package) error {
	core := root.Child(NSOffice, "DocumentProperties")
	custom := root.Child(NSOffice, "CustomDocumentProperties")
	if core.IsZero() && custom.IsZero() {
		return nil
	}
	p, err := docprops.FromPackage(pkg)
	if err != nil {
		return err
	}
	if !core.IsZero() {
		for e := range core.Elements() {
			name, value := e.LocalName(), e.Text()
			if value == "" {
				continue
			}
			if f, ok := propertyFields[name]; ok {
				switch f {
				case docprops.Created, docprops.Modified, docprops.LastPrinted:
					t, ok := Time(value)
					if !ok {
						c.Repaired(e, "bad-date", "a property's date is not a date and is left out")
						continue
					}
					err = p.SetTime(f, t)
				default:
					err = p.Set(f, value)
				}
			} else if propertyElements[name] {
				err = p.SetElement(name, value)
			} else {
				continue // counts and versions the application derives
			}
			if err != nil {
				c.Repaired(e, "bad-property", "a property cannot be stored: "+Shorten(name))
			}
		}
	}
	n := 0
	for e := range custom.Elements() {
		if n++; n > 10_000 {
			c.Omit(e, "properties", "custom properties past the first 10,000 are left out")
			break
		}
		kind, _ := e.Attr(nsData, "dt")
		text := e.Text()
		var value any = text
		switch kind {
		case "float", "number", "r4", "r8":
			if f, ok := Float(text); ok {
				value = f
			} else {
				c.Repaired(e, "bad-number", "a custom property is not a number and is kept as text")
			}
		case "int", "i4":
			if v, exact, ok := Int(text); ok && exact && int64(int32(v)) == v {
				value = int32(v)
			} else {
				c.Repaired(e, "bad-number", "a custom property is not a whole number and is kept as text")
			}
		case "boolean":
			value = strings.TrimSpace(text) == "1" || strings.EqualFold(strings.TrimSpace(text), "true")
		case "dateTime.tz", "dateTime":
			if t, ok := Time(text); ok {
				value = t
			} else {
				c.Repaired(e, "bad-date", "a custom property is not a date and is kept as text")
			}
		}
		if err := p.SetCustom(XMLName(e.LocalName()), value); err != nil {
			c.Repaired(e, "bad-property", "a custom property cannot be stored")
		}
	}
	return nil
}

// XMLName undoes the _xHHHH_ escapes by which the formats write a property
// name that is not an XML name.
func XMLName(s string) string {
	var b strings.Builder
	for {
		i := strings.Index(s, "_x")
		if i < 0 || len(s) < i+7 || s[i+6] != '_' {
			break
		}
		v, err := strconv.ParseUint(s[i+2:i+6], 16, 16)
		if err != nil {
			b.WriteString(s[:i+2])
			s = s[i+2:]
			continue
		}
		b.WriteString(s[:i])
		b.WriteRune(rune(v))
		s = s[i+7:]
	}
	b.WriteString(s)
	return b.String()
}
