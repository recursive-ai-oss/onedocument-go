package docbin_test

import (
	"strings"
	"testing"
)

// Runs formatted alike are each converted and each counted in the report, and
// characters are escaped whether or not they are taken in one piece.
func TestRunsFormattedAlike(t *testing.T) {
	var f file
	for range 3 {
		// A character modifier that stands for nothing.
		f.paras = append(f.paras, para{runs: []textRun{{"a<&>\"é\U0001F600\tz", sprm(0x089F, 1)}}, mark: '\r'})
	}
	d, loss := saved(t, f.bytes())
	xml := documentXML(t, d)
	want := `<w:r><w:t xml:space="preserve">a&lt;&amp;&gt;&quot;é` + "\U0001F600" + `</w:t><w:tab/><w:t xml:space="preserve">z</w:t></w:r>`
	if n := strings.Count(xml, want); n != 3 {
		t.Errorf("%d of 3 runs as expected in %s", n, xml)
	}
	if l := loss.Losses(); len(l) != 1 || l[0].Count != 3 {
		t.Errorf("losses %+v", l)
	}
}
