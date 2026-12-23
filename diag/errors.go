// Package diag holds what every layer of the module shares when something is
// wrong with an input: the error categories, the located defects that tolerant
// reading returns, and the resource limits applied to untrusted files.
//
// Telling failures apart. Errors match a category with errors.Is; the zero
// Limits are the defaults.
//
//	_, err := document.OpenFile("report.docx", document.WithLimits(diag.Limits{MaxParts: 1}))
//	var limit *diag.LimitError
//	if errors.As(err, &limit) {
//		fmt.Println(limit.Limit, errors.Is(err, diag.ErrLimit))
//	}
package diag

import (
	"errors"
	"strconv"
	"strings"
)

// The error categories. Every error this module returns for a bad input matches
// exactly one of them with [errors.Is]; errors of the caller's own readers and
// writers, and context cancellation, are passed through unchanged.
var (
	// ErrFormat reports input that is malformed, truncated or not a format
	// that can be read.
	ErrFormat = errors.New("onedocument: malformed or unrecognised input")
	// ErrPassword reports encrypted input opened without a password, or with
	// the wrong one.
	ErrPassword = errors.New("onedocument: password required or incorrect")
	// ErrEncryption reports encrypted data that cannot be decrypted or fails
	// its integrity check. Encryption data that is malformed is ErrFormat.
	ErrEncryption = errors.New("onedocument: encryption cannot be processed")
	// ErrLimit reports input that exceeds a limit. For one of the [Limits] the
	// error is a [*LimitError]; a package with limits of its own, such as calc
	// and numfmt, matches this with its own errors.
	ErrLimit = errors.New("onedocument: resource limit exceeded")
	// ErrUnsupported reports a well-formed input that uses something this
	// module does not handle.
	ErrUnsupported = errors.New("onedocument: unsupported feature")
	// ErrInvalid reports a call that cannot be carried out, such as adding a
	// part under an invalid name or inserting XML that is not well formed.
	ErrInvalid = errors.New("onedocument: invalid argument")
)

// Severity says what reading did about a [Defect].
type Severity uint8

const (
	// Repaired means the input was wrong and was read as evidently intended.
	Repaired Severity = iota + 1
	// Dropped means something could not be used and was ignored.
	Dropped
	// Fatal means reading could not continue; the defect is carried by an
	// [*Error].
	Fatal
)

// String returns "repaired", "dropped" or "fatal".
func (s Severity) String() string {
	switch s {
	case Repaired:
		return "repaired"
	case Dropped:
		return "dropped"
	case Fatal:
		return "fatal"
	}
	return "severity(" + strconv.Itoa(int(s)) + ")"
}

// Location says where in the input a [Defect] was found. The zero value of each
// field means "not known", except Offset, which is meaningful only when
// HasOffset is set.
type Location struct {
	// Part is the part or stream name, such as "/word/document.xml".
	Part string
	// Offset is a byte offset in Part, or in the input when Part is empty.
	Offset    int64
	HasOffset bool
	// Sheet and Cell name a worksheet cell, such as "Sales" and "B2".
	Sheet, Cell string
}

// At returns the location of a byte offset in a part.
func At(part string, offset int64) Location {
	return Location{Part: part, Offset: offset, HasOffset: true}
}

// String formats the location for messages; it is empty for the zero value.
func (l Location) String() string {
	var b strings.Builder
	b.WriteString(l.Part)
	if l.Sheet != "" || l.Cell != "" {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(l.Sheet)
		b.WriteByte('!')
		b.WriteString(l.Cell)
	}
	if l.HasOffset {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString("at byte ")
		b.WriteString(strconv.FormatInt(l.Offset, 10))
	}
	return b.String()
}

// Defect is one thing wrong with an input. Reading is tolerant: what can be
// repaired or skipped is, and is returned as a Defect rather than hidden.
type Defect struct {
	// Code is a stable, lower-case, dot-separated identifier such as
	// "packaging.duplicate-part-name". The first segment names the layer. A
	// code is never reused for another meaning.
	Code     string
	Severity Severity
	// Message is an English sentence for people; do not parse it.
	Message  string
	Location Location
}

// String formats the defect as "code: message (location)".
func (d Defect) String() string {
	s := d.Code + ": " + d.Message
	if loc := d.Location.String(); loc != "" {
		s += " (" + loc + ")"
	}
	return s
}

// Kind names the layer of the module that found a [Defect].
type Kind uint8

// The kinds.
const (
	KindPackaging   Kind = iota + 1 // the container: zip, packaging, compound file
	KindMarkup                      // XML
	KindStructure                   // what a format says its content must be
	KindLimit                       // one of the [Limits]
	KindUnsupported                 // something well formed that is not handled
	KindEncryption                  // decryption and integrity
	KindEncoding                    // the code page of text
	KindReference                   // something a file names that is not there
)

var kindNames = [...]string{KindPackaging: "packaging", KindMarkup: "markup", KindStructure: "structure",
	KindLimit: "limit", KindUnsupported: "unsupported", KindEncryption: "encryption", KindEncoding: "encoding",
	KindReference: "reference"}

// String returns the name of the kind, such as "packaging".
func (k Kind) String() string {
	if int(k) < len(kindNames) && kindNames[k] != "" {
		return kindNames[k]
	}
	return "kind(" + strconv.Itoa(int(k)) + ")"
}

// Kind returns the layer that found the defect, as told by the first segment
// of its code; codes of the formats are [KindStructure].
func (d Defect) Kind() Kind {
	layer, _, _ := strings.Cut(d.Code, ".")
	switch layer {
	case "packaging", "cfb":
		return KindPackaging
	case "xml":
		return KindMarkup
	case "limit":
		return KindLimit
	case "unsupported":
		return KindUnsupported
	case "encryption":
		return KindEncryption
	case "encoding":
		return KindEncoding
	case "reference":
		return KindReference
	}
	return KindStructure
}

// Error is an input error: a fatal defect together with its category.
type Error struct {
	// Category is one of the sentinel errors of this package.
	Category error
	Defect   Defect
	// Err is the underlying cause, or nil.
	Err error
}

// NewError returns an *Error with a fatal defect.
func NewError(category error, code string, loc Location, message string) *Error {
	return &Error{Category: category, Defect: Defect{Code: code, Severity: Fatal, Message: message, Location: loc}}
}

// Error implements the error interface.
func (e *Error) Error() string {
	s := "onedocument: " + e.Defect.String()
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

// Unwrap returns the category and, if there is one, the cause.
func (e *Error) Unwrap() []error {
	if e.Err != nil {
		return []error{e.Category, e.Err}
	}
	return []error{e.Category}
}

// LimitError reports an input that exceeds one of the [Limits]. It matches
// [ErrLimit].
type LimitError struct {
	// Limit is the name of the field of [Limits], such as "MaxXMLDepth".
	Limit string
	// Max is the value of the limit in force.
	Max      int64
	Location Location
}

// Error implements the error interface.
func (e *LimitError) Error() string {
	s := "onedocument: " + e.Limit + " limit of " + strconv.FormatInt(e.Max, 10) + " exceeded"
	if loc := e.Location.String(); loc != "" {
		s += " (" + loc + ")"
	}
	return s
}

// Is reports whether target is [ErrLimit].
func (e *LimitError) Is(target error) bool { return target == ErrLimit }

// Defect returns the fatal defect for the error, with a code such as
// "limit.max-xml-depth".
func (e *LimitError) Defect() Defect {
	return Defect{Code: "limit." + kebab(e.Limit), Severity: Fatal, Message: e.Limit + " exceeded", Location: e.Location}
}

// kebab turns "MaxXMLDepth" into "max-xml-depth".
func kebab(s string) string {
	upper := func(c byte) bool { return c >= 'A' && c <= 'Z' }
	var b []byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if upper(c) {
			if i > 0 && (!upper(s[i-1]) || i+1 < len(s) && !upper(s[i+1])) {
				b = append(b, '-')
			}
			c += 'a' - 'A'
		}
		b = append(b, c)
	}
	return string(b)
}
