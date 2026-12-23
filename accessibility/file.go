package accessibility

import (
	"context"
	"os"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// CheckFile checks the Office Open XML document, workbook or presentation at
// path, telling which it is from its content. The fixes of its findings act on
// an opened file that is not kept: to apply them, open the file with its own
// package and check that. Other formats fail with [diag.ErrUnsupported].
func CheckFile(path string, opts ...Option) (*Report, error) {
	info, err := detectFile(path)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	switch info.Format.Kind() {
	case format.Document:
		d, err := document.OpenFile(path)
		if err != nil {
			return nil, err
		}
		defer d.Close()
		return CheckDocumentContext(ctx, d, opts...)
	case format.Spreadsheet:
		w, err := spreadsheet.OpenFile(path)
		if err != nil {
			return nil, err
		}
		defer w.Close()
		return CheckWorkbookContext(ctx, w, opts...)
	case format.Presentation:
		p, err := presentation.OpenFile(path)
		if err != nil {
			return nil, err
		}
		defer p.Close()
		return CheckPresentationContext(ctx, p, opts...)
	}
	return nil, diag.NewError(diag.ErrUnsupported, "accessibility.format", diag.Location{},
		"the file is not a document, workbook or presentation")
}

func detectFile(path string) (format.Info, error) {
	f, err := os.Open(path)
	if err != nil {
		return format.Info{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return format.Info{}, err
	}
	return format.Detect(f, st.Size(), diag.Limits{})
}
