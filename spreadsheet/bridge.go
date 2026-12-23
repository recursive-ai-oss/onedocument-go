package spreadsheet

import (
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/opc"
)

func init() {
	bridge.Open = func(p *opc.Package, lim diag.Limits, defects []diag.Defect) (any, error) {
		w, err := open(p, config{lim: lim.WithDefaults()})
		if err != nil {
			return nil, err
		}
		for _, d := range defects {
			w.log.Add(d)
		}
		return w, nil
	}
	bridge.Origin = func(w any) *any { return &w.(*Workbook).origin }
}
