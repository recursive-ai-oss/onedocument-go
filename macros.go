package onedocument

import (
	"bytes"
	"context"
	"io"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/officecrypt"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/vba"
)

// hasMacros reports whether the file is of a macro-enabled kind, as a binary
// file with a VBA project is once read.
func (f *File) hasMacros() bool {
	var is format.Format
	switch m := f.model.(type) {
	case *document.Document:
		is = m.Format()
	case *spreadsheet.Workbook:
		is = m.Format()
	case *presentation.Presentation:
		is = m.Format()
	}
	return is.HasMacros()
}

// withoutLegacyMacros readies a binary file with macros for being written in
// a format that holds none. It returns the file to write, which for an Office
// Open XML format is a copy without the VBA project, and what that loses.
func (f *File) withoutLegacyMacros(ctx context.Context, to format.Format) (*File, *diag.LossReport, error) {
	var code string
	switch f.format {
	case format.XLS, format.XLSLegacy:
		code = "xls.macros"
	case format.DOC:
		code = "doc.macros"
	case format.PPT:
		code = "ppt.macros"
	default:
		return f, nil, nil
	}
	switch to {
	// These hold a project; the XLS writer reports for itself that it writes
	// none, and pages and plain text are renderings, not copies of the file.
	case format.DOCM, format.DOTM, format.XLSM, format.XLTM, format.XLAM, format.XLSB, format.XLS,
		format.PPTM, format.POTM, format.PPSM, format.PPAM, format.FlatDOCX, format.FlatXLSX, format.FlatPPTX:
		return f, nil, nil
	}
	if isRendering(to) || !f.hasMacros() {
		return f, nil, nil
	}
	losses := &diag.LossReport{}
	losses.Add(code, diag.Omitted, diag.Location{}, "the format holds no macros")
	switch to {
	case format.DOCX, format.DOTX, format.XLSX, format.XLTX, format.PPTX, format.POTX, format.PPSX:
	default:
		// The writers of other formats take what they can of the model.
		return f, losses, nil
	}
	model, err := f.stripped(ctx)
	if err != nil {
		return nil, nil, err
	}
	copied := *f
	copied.model = model
	return &copied, losses, nil
}

// stripped is a copy of the model that has no VBA project.
func (f *File) stripped(ctx context.Context) (model, error) {
	var saved bytes.Buffer
	var err error
	switch m := f.model.(type) {
	case *document.Document:
		_, err = m.WriteToContext(ctx, &saved, officecrypt.WithoutEncryption())
	case *spreadsheet.Workbook:
		_, err = m.WriteToContext(ctx, &saved, officecrypt.WithoutEncryption())
	case *presentation.Presentation:
		_, err = m.WriteToContext(ctx, &saved, officecrypt.WithoutEncryption())
	}
	if err != nil {
		return nil, err
	}
	pkg, err := opc.Open(bytes.NewReader(saved.Bytes()), int64(saved.Len()), opc.WithLimits(f.lim))
	if err != nil {
		return nil, err
	}
	if _, err := vba.RemoveFromPackage(pkg, vba.WithLimits(f.lim)); err != nil {
		return nil, err
	}
	var clean bytes.Buffer
	if _, err := io.WriterTo(pkg).WriteTo(&clean); err != nil {
		return nil, err
	}
	// Opened again, so that the model knows it has none.
	r, size := bytes.NewReader(clean.Bytes()), int64(clean.Len())
	var out model
	switch f.model.(type) {
	case *document.Document:
		out, err = document.Open(r, size, document.WithLimits(f.lim))
	case *spreadsheet.Workbook:
		out, err = spreadsheet.Open(r, size, spreadsheet.WithLimits(f.lim))
	default:
		out, err = presentation.Open(r, size, presentation.WithLimits(f.lim))
	}
	if err != nil {
		return nil, err
	}
	out.SetEncryption(f.model.Encryption())
	return out, nil
}
