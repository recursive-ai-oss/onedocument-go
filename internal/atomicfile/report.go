package atomicfile

import (
	"context"
	"io"

	"recursiveai.org/go/onedocument/diag"
)

// WriteReport is [Write] for a writer of a file format, which reports what it
// could not hold. No report is returned when nothing was written.
func WriteReport(path string, write func(io.Writer) (*diag.LossReport, error)) (*diag.LossReport, error) {
	return WriteReportContext(context.Background(), path, write)
}

// WriteReportContext is [WriteReport] that leaves path as it was when ctx
// ends.
func WriteReportContext(ctx context.Context, path string, write func(io.Writer) (*diag.LossReport, error)) (*diag.LossReport, error) {
	var loss *diag.LossReport
	err := Write(ctx, path, nil, func(w io.Writer) (err error) {
		loss, err = write(w)
		return err
	})
	if err != nil {
		return nil, err
	}
	return loss, nil
}
