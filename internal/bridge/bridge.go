// Package bridge lets the packages of other file formats build a workbook from
// parts and keep what they need to write it back, without adding to the public
// API. Package spreadsheet sets the functions.
package bridge

import (
	"context"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

var (
	// Open returns the *spreadsheet.Workbook stored in p, with defects found
	// while p was made.
	Open func(p *opc.Package, lim diag.Limits, defects []diag.Defect) (any, error)
	// Origin returns the place where a *spreadsheet.Workbook keeps what the
	// package that read it put there.
	Origin func(workbook any) *any
	// Shown returns the *spreadsheet.Workbook to read what the sheets of the
	// names show: workbook itself, or, when a formula of one of them has no
	// stored value, a copy with the results, for reading only. blank is the
	// number of formulas that stay without one. now, unless zero, is the time
	// volatile functions see.
	Shown func(ctx context.Context, workbook any, sheets []string, now time.Time) (shown any, blank int, err error)
	// Prepare brings the parts of a *spreadsheet.Workbook up to what a written
	// file needs, loading the sheets that have tables.
	Prepare func(workbook any) error
	// PresentationOrigin is Origin for a *presentation.Presentation. Package
	// presentation sets it.
	PresentationOrigin func(presentation any) *any
	// AddDefects adds what a reader of another format found wrong to those a
	// *spreadsheet.Workbook reports.
	AddDefects func(workbook any, defects []diag.Defect)
	// AddDocumentDefects is AddDefects for a *document.Document. Package
	// document sets it.
	AddDocumentDefects func(document any, defects []diag.Defect)
)

// PasswordKey is the password of a protected sheet or workbook as another
// format stores it: a digest of the password in UTF-8, without salt.
// SpreadsheetML cannot express it, because it hashes UTF-16.
type PasswordKey struct {
	// Algorithm is "SHA-1" or "SHA-256".
	Algorithm string
	Digest    []byte
}

// The target of the functions below is a *spreadsheet.Workbook or a
// *spreadsheet.Sheet.
var (
	// SetPasswordKey gives a protected sheet or workbook the password a
	// converted file held. Unknown algorithms are ignored.
	SetPasswordKey func(target any, k PasswordKey)
	// GetPasswordKey returns what SetPasswordKey stored, while the protection
	// is on and has no password of its own.
	GetPasswordKey func(target any) (PasswordKey, bool)
	// SetLegacyPassword gives a protected sheet or workbook the 16-bit
	// verifier of older Excel files, four hexadecimal digits (ECMA-376 Part 4,
	// 14.7.1).
	SetLegacyPassword func(target any, verifier string) error
	// AddChart puts a chart part into the drawing of a sheet, in a frame of the
	// size, in EMUs, with its top-left corner at a cell.
	AddChart func(sheet any, row, column int, width, height drawing.EMU, chart []byte, name, description string) error
	// EditDrawings calls f with the root element (xdr:wsDr) of each drawing of
	// a sheet; the drawing is written again when f reports a change.
	EditDrawings func(sheet any, f func(root markup.Node) (changed bool)) error
	// EditTextBoxes calls f with the paragraphs (a:p) of the text boxes and
	// shapes of each drawing of a sheet that has any.
	EditTextBoxes func(sheet any, f func(paragraphs []markup.Node) (changed bool)) error
)
