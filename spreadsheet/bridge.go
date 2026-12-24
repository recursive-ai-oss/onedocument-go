package spreadsheet

import (
	"context"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

func init() {
	bridge.SetPasswordKey = func(v any, k bridge.PasswordKey) {
		switch t := v.(type) {
		case *Workbook:
			t.key = keep(k)
		case *Sheet:
			t.key = keep(k)
		}
	}
	bridge.GetPasswordKey = func(v any) (bridge.PasswordKey, bool) {
		if w, ok := v.(*Workbook); ok {
			return w.passwordKey()
		}
		return v.(*Sheet).passwordKey()
	}
	bridge.SetLegacyPassword = func(v any, verifier string) error {
		if w, ok := v.(*Workbook); ok {
			return w.setLegacyPassword(verifier)
		}
		return v.(*Sheet).setLegacyPassword(verifier)
	}
	bridge.AddChart = func(v any, row, column int, width, height drawing.EMU, chart []byte, name, description string) error {
		_, err := v.(*Sheet).addChart(Ref{Row: row, Column: column}, width, height, chart, name, description)
		return err
	}
	bridge.EditDrawings = func(v any, f func(markup.Node) bool) error { return v.(*Sheet).editDrawings(f) }
	bridge.EditTextBoxes = func(v any, f func([]markup.Node) bool) error { return v.(*Sheet).editTextBoxes(f) }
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
	bridge.Shown = func(ctx context.Context, v any, sheets []string, now time.Time) (any, int, error) {
		return v.(*Workbook).shown(ctx, sheets, now)
	}
	bridge.TextFits = func(v any) error {
		if s, ok := v.(*Sheet); ok {
			return s.wb.textFits([]*Sheet{s})
		}
		w := v.(*Workbook)
		return w.textFits(w.sheets)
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
