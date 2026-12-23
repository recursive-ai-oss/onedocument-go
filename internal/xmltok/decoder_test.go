package xmltok

import (
	"errors"
	"io"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
)

func read(s string, maxName int) error {
	d := &Decoder{MaxName: maxName}
	d.Reset([]byte(s), true)
	for {
		if _, err := d.Next(); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

// Runs of plain bytes are skipped eight at a time: what needs a look must be
// found wherever it stands among them.
func TestSpecialBytesAtEveryOffset(t *testing.T) {
	for n := range 20 {
		pad := strings.Repeat("x", n)
		for _, bad := range []string{"&nope;", "]]>", "\x00", "\xff"} {
			if read("<a>"+pad+bad+pad+"</a>", 0) == nil {
				t.Errorf("text: %q after %d bytes", bad, n)
			}
		}
		for _, bad := range []string{"&nope;", "<", "\x00", "\xff"} {
			if read(`<a b="`+pad+bad+pad+`"/>`, 0) == nil {
				t.Errorf("attribute: %q after %d bytes", bad, n)
			}
		}
		if err := read(`<a b="`+pad+"]]>&amp;"+pad+`">`+pad+"&lt;] ]"+pad+"</a>", 0); err != nil {
			t.Error(err)
		}
	}
}

func TestNameLimit(t *testing.T) {
	for s, over := range map[string]bool{
		"<abcd/>": false, "<abcde/>": true, `<a:cd xmlns:a="u"></a:cd>`: false, `<a:cde xmlns:a="u"/>`: true,
		"<a bcde='1'/>": false, "<a bcdef='1'/>": true,
	} {
		if strings.Contains(s, "xmlns") {
			// The declaration's own name is longer than the limit under test.
			s = strings.Replace(s, `xmlns:a="u"`, "", 1)
			d := &Decoder{MaxName: 4, Fragment: true}
			d.Reset([]byte(s), true)
			d.Declare("a", "u")
			_, err := d.Next()
			if errors.Is(err, diag.ErrLimit) != over {
				t.Errorf("%s: %v", s, err)
			}
			continue
		}
		if err := read(s, 4); errors.Is(err, diag.ErrLimit) != over {
			t.Errorf("%s: %v", s, err)
		}
	}
}

func TestEndTags(t *testing.T) {
	for s, ok := range map[string]bool{
		"<ab></ab>": true, "<ab></ab >": true, "<ab></abc>": false, "<ab></a>": false,
		"<ab></ab": false, "<ab></ab/>": false, "</ab>": false,
	} {
		if err := read(s, 0); (err == nil) != ok {
			t.Errorf("%s: %v", s, err)
		}
	}
}
