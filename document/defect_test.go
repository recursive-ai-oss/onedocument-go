package document

import (
	"testing"

	"recursiveai.org/go/onedocument/diag"
)

// What the reader works around is repaired; only what it cannot use is
// dropped. A fault of a section is located in the main part.
func TestDefectSeverityAndPlace(t *testing.T) {
	d := New()
	d.once("docx.header-missing", "0", "m")
	d.once("docx.part-unreadable", "/word/styles.xml", "m")
	found := d.Defects()
	if len(found) != 2 || found[0].Severity != diag.Repaired || found[0].Location.Part != "/word/document.xml" ||
		found[1].Severity != diag.Dropped {
		t.Error(found)
	}
}
