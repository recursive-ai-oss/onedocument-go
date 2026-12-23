package pages_test

import (
	"fmt"
	"testing"
)

func TestRegions(t *testing.T) {
	result := lay(t, para("one", square)+para("two", "")+
		`<w:sectPr><w:type w:val="continuous"/><w:pgSz w:w="2000" w:h="2000"/><w:pgMar w:top="0" w:right="0" w:bottom="0" w:left="0"/><w:cols w:num="2"/></w:sectPr>`)
	page := result.Pages[0]
	var got []string
	for _, r := range page.Regions {
		got = append(got, fmt.Sprint(len(r.Columns)))
	}
	if fmt.Sprint(got) != "[1 2]" || page.Regions[0].Bottom != page.Regions[1].Top ||
		page.Regions[1].Bottom != page.Content.Y+page.Content.Height {
		t.Errorf("%v %+v", got, page.Regions)
	}
}
