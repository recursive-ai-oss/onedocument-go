package template

import (
	"strconv"

	"recursiveai.org/go/onedocument/diag"
)

// The codes of the defects. Parsing reports the first group; rendering the
// second.
const (
	codeUnclosedTag     = "template.unclosed-tag"
	codeUnclosedBlock   = "template.unclosed-block"
	codeUnexpectedTag   = "template.unexpected-tag"
	codeUnknownTag      = "template.unknown-tag"
	codeEmptyExpression = "template.empty-expression"
	codeSyntax          = "template.expression-syntax"
	codeBadFor          = "template.bad-for"
	codeBadOption       = "template.bad-option"
	codeUnknownScope    = "template.unknown-scope"
	codeScopeInvalid    = "template.scope-invalid"
	codeUnknownFunction = "template.unknown-function"
	codeScopeUnusable   = "template.scope-unusable"

	codeMissingData      = "template.missing-data"
	codeExpressionError  = "template.expression-error"
	codeNotACollection   = "template.not-a-collection"
	codeIncludeDenied    = "template.include-denied"
	codeIncludeNotFound  = "template.include-not-found"
	codeIncludeNotInline = "template.include-not-inline"
	codeImageUnsupported = "template.image-unsupported"
	codeMarkupDropped    = "template.markup-dropped"
	codeImageInvalid     = "template.image-invalid"
	codeNotBound         = "template.tag-not-bound"
	codeSheetOverflow    = "template.sheet-overflow"
	codeSheetName        = "template.sheet-name-repaired"
)

// ParseError is the error of a template that cannot be rendered. It matches
// [diag.ErrFormat].
type ParseError struct {
	// Defects lists every problem found, in the order of the document. The
	// offset of a location counts the characters of the text of the paragraph.
	// Those of severity [diag.Fatal] are the errors.
	Defects []diag.Defect
}

// Error describes the first error and says how many there are.
func (e *ParseError) Error() string {
	n, first := 0, diag.Defect{}
	for _, d := range e.Defects {
		if d.Severity == diag.Fatal {
			if n == 0 {
				first = d
			}
			n++
		}
	}
	s := "onedocument: " + first.String()
	if n > 1 {
		s += " (and " + strconv.Itoa(n-1) + " more)"
	}
	return s
}

// Unwrap returns [diag.ErrFormat] and a [*diag.Error] for the first error.
func (e *ParseError) Unwrap() []error {
	for _, d := range e.Defects {
		if d.Severity == diag.Fatal {
			return []error{&diag.Error{Category: diag.ErrFormat, Defect: d}}
		}
	}
	return []error{diag.ErrFormat}
}

func limitError(name string, max int64) error {
	return &diag.LimitError{Limit: name, Max: max}
}

func invalid(code, message string) error {
	return diag.NewError(diag.ErrInvalid, code, diag.Location{}, message)
}
