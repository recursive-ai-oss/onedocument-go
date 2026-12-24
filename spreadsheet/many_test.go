package spreadsheet_test

import (
	"runtime"
	"strconv"
	"testing"

	"recursiveai.org/go/onedocument/spreadsheet"
)

// Adding a style or a rule does not read all those added before it.
func TestAddingManyStyles(t *testing.T) {
	const n = 600
	styles := spreadsheet.New().Styles()
	style := func(i int) spreadsheet.Style {
		return spreadsheet.Style{NumberFormat: "0;" + strconv.Itoa(i), Font: spreadsheet.Font{Name: "f" + strconv.Itoa(i)}}
	}
	ids := map[int]bool{}
	allocations := mallocs(func() {
		for i := range n {
			id, err := styles.Add(style(i))
			if err != nil {
				t.Fatal(err)
			}
			ids[id] = true
		}
	})
	if len(ids) != n {
		t.Errorf("%d formats for %d styles", len(ids), n)
	}
	if id, err := styles.Add(style(7)); err != nil || styles.Style(id).Font.Name != "f7" {
		t.Errorf("asked again: %d %v", id, err)
	}
	t.Log(allocations)
	if allocations > 400*n {
		t.Errorf("%d allocations for %d styles", allocations, n)
	}
}

func TestAddingManyConditionalFormats(t *testing.T) {
	const n = 500
	s, err := spreadsheet.New().AddSheet("S")
	if err != nil {
		t.Fatal(err)
	}
	at, err := spreadsheet.ParseRange("A1:A9")
	if err != nil {
		t.Fatal(err)
	}
	add := func(priority int) {
		rule := spreadsheet.ConditionalRule{Type: "duplicateValues", Priority: priority}
		if err := s.AddConditionalFormat([]spreadsheet.Range{at}, rule); err != nil {
			t.Fatal(err)
		}
	}
	allocations := mallocs(func() {
		for range n / 2 {
			add(0)
		}
	})
	add(5000)
	add(0)
	formats := s.ConditionalFormats()
	if first, last := formats[0].Rules[0].Priority, formats[len(formats)-1].Rules[0].Priority; first != 1 || last != 5001 {
		t.Errorf("priorities %d and %d", first, last)
	}
	t.Log(allocations)
	if allocations > 200*n/2 {
		t.Errorf("%d allocations for %d rules", allocations, n/2)
	}
}

// mallocs counts the allocations of one call.
func mallocs(work func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	work()
	runtime.ReadMemStats(&after)
	return after.Mallocs - before.Mallocs
}
