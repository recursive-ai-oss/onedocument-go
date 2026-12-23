// Package bridge lets the packages of other file formats build a workbook from
// parts and keep what they need to write it back, without adding to the public
// API. Package spreadsheet sets the functions.
package bridge

import (
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/opc"
)

var (
	// Open returns the *spreadsheet.Workbook stored in p, with defects found
	// while p was made.
	Open func(p *opc.Package, lim diag.Limits, defects []diag.Defect) (any, error)
	// Origin returns the place where a *spreadsheet.Workbook keeps what the
	// package that read it put there.
	Origin func(workbook any) *any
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
