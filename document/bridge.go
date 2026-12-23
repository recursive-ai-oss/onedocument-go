package document

import (
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/bridge"
)

func init() {
	bridge.AddDocumentDefects = func(v any, defects []diag.Defect) {
		for _, d := range defects {
			v.(*Document).log.Add(d)
		}
	}
}
