package spreadsheet

import (
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/opc"
)

func init() {
	bridge.AddDefects = func(v any, defects []diag.Defect) {
		for _, d := range defects {
			v.(*Workbook).log.Add(d)
		}
	}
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
	bridge.Prepare = func(v any) error {
		w := v.(*Workbook)
		for _, s := range w.sheets {
			if s.part == nil || s.kind != Worksheet {
				continue
			}
			rels, err := s.part.Relationships()
			if err != nil {
				return err
			}
			if _, ok := rels.First(relTable); ok {
				// A sheet that cannot be read is written as it was.
				_ = s.Load()
			}
		}
		return w.prepare()
	}
	bridge.Origin = func(w any) *any { return &w.(*Workbook).origin }
}
