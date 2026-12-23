package spreadsheet_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// Every call that can fail, on a sheet the workbook does not have and on its
// cells, says that the sheet is what is missing.
func TestMissingSheetSaysSo(t *testing.T) {
	sheet := spreadsheet.New().Sheet("Nowhere")
	cell := sheet.Cell("B2")
	failure := reflect.TypeOf((*error)(nil)).Elem()
	for _, on := range []any{sheet, cell, sheet.CellAt(2, 2), sheet.Row(2), sheet.Column(2)} {
		v := reflect.ValueOf(on)
		for i := range v.NumMethod() {
			m := v.Method(i)
			sig := m.Type()
			at := -1
			for o := range sig.NumOut() {
				if sig.Out(o) == failure {
					at = o
				}
			}
			if at < 0 {
				continue
			}
			name := v.Type().String() + "." + v.Type().Method(i).Name
			var args []reflect.Value
			for a := range sig.NumIn() {
				if sig.IsVariadic() && a == sig.NumIn()-1 {
					break
				}
				arg := reflect.Zero(sig.In(a))
				if sig.In(a) == reflect.TypeOf((*context.Context)(nil)).Elem() {
					arg = reflect.ValueOf(context.Background())
				}
				args = append(args, arg)
			}
			func() {
				defer func() {
					if p := recover(); p != nil {
						t.Errorf("%s panics: %v", name, p)
					}
				}()
				err, _ := m.Call(args)[at].Interface().(error)
				if err == nil || !errors.Is(err, diag.ErrInvalid) || !strings.Contains(err.Error(), "the workbook has no sheet of that name") {
					t.Errorf("%s: %v", name, err)
				}
			}()
		}
	}
	// A bad address on a sheet that is there is something else.
	s, err := spreadsheet.New().AddSheet("Here")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []spreadsheet.Cell{s.Cell("2B"), s.CellAt(0, 1)} {
		if err := c.SetNumber(1); err == nil || !strings.Contains(err.Error(), "no cell at that address") {
			t.Errorf("bad address: %v", err)
		}
	}
}

// Excel refuses a file in which a table lies over the sheet's filter.
func TestTableAndSheetFilterDoNotOverlap(t *testing.T) {
	s := spreadsheet.New().SheetAt(0)
	area, err := spreadsheet.ParseRange("A1:B3")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetAutoFilter(area); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTable("Scores", area, spreadsheet.TableOptions{}); err != nil {
		t.Fatal(err)
	}
	if at, ok := s.AutoFilter(); ok {
		t.Errorf("the sheet filter is left at %v", at)
	}
	if err := s.SetAutoFilter(area); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("a filter over a table: %v", err)
	}
}
