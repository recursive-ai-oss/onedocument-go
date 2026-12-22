package rtf_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/rtf"
)

func TestLimits(t *testing.T) {
	deep := []byte(`{\rtf1` + strings.Repeat("{", 50_000))
	if _, err := rtf.Parse(deep); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("nesting: %v", err)
	}
	if _, err := rtf.Deencapsulate([]byte(`{\rtf1\fromtext ` + strings.Repeat("{", 50_000))); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("nesting while de-encapsulating: %v", err)
	}
	if _, err := rtf.Parse([]byte(`{\rtf1 aaaa}`), rtf.WithLimits(diag.Limits{MaxPartSize: 4})); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("size: %v", err)
	}
	if _, err := rtf.Parse([]byte(`{\rtf1{a}{b}}`), rtf.WithLimits(diag.Limits{MaxXMLNodes: 3})); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("tokens: %v", err)
	}
	big := rtf.Compress(bytes.Repeat([]byte("a"), 1<<20))
	if _, err := rtf.Decompress(big, rtf.DecompressOptions{MaxOutput: 1000}); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("output: %v", err)
	}
	if _, err := rtf.Decompress(big, rtf.DecompressOptions{MaxRatio: 2}); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("ratio: %v", err)
	}
	// A stored size and a \bin length far past the data allocate nothing.
	stored := rtf.Store([]byte("abc"))
	stored[7] = 0x7f
	if res, err := rtf.Decompress(stored, rtf.DecompressOptions{}); err != nil || string(res.Data) != "abc" || len(res.Defects) == 0 {
		t.Errorf("stored: %q %v %v", res.Data, res.Defects, err)
	}
	f, err := rtf.Parse([]byte(`{\rtf1\bin2000000000 x}`))
	if err != nil || len(f.Defects()) == 0 {
		t.Errorf("binary: %v", err)
	}
}

func TestCompressRoundTrip(t *testing.T) {
	for _, n := range []int{0, 1, 7, 8, 9, 17, 18, 4095, 4096, 4097, 20000} {
		for _, data := range [][]byte{bytes.Repeat([]byte("a"), n), []byte(strings.Repeat(`\par hello `, n))[:n]} {
			res, err := rtf.Decompress(rtf.Compress(data), rtf.DecompressOptions{MaxRatio: 100})
			if err != nil || !res.CRCVerified || len(res.Defects) != 0 || !bytes.Equal(res.Data, data) {
				t.Fatalf("length %d: %v %v, %d bytes back", n, err, res.Defects, len(res.Data))
			}
		}
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{`{\rtf1 a\'e9\bin3 abc{\*\x y}}`, `{\rtf1\fromhtml1 {\*\htmltag64 <p>}\htmlrtf x\htmlrtf0\u-10179 ?}`,
		`{\rtf1 \li99999999999 \'z}}}`, `{\rtf`, `\`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		rtf.Deencapsulate(data)
		file, err := rtf.Parse(data)
		if err == nil && !bytes.Equal(file.Bytes(), data) {
			t.Errorf("the tree of %q writes %q", data, file.Bytes())
		}
	})
}

func FuzzDecompress(f *testing.F) {
	f.Add(rtf.Compress([]byte(`{\rtf1 hello hello hello}`)))
	f.Add(rtf.Store([]byte("x")))
	f.Fuzz(func(t *testing.T, data []byte) {
		res, err := rtf.Decompress(data, rtf.DecompressOptions{MaxOutput: 1 << 20})
		if err == nil && len(res.Data) > 1<<20 {
			t.Error("over the bound")
		}
		back, err := rtf.Decompress(rtf.Compress(data), rtf.DecompressOptions{MaxRatio: 100})
		if err != nil || !bytes.Equal(back.Data, data) {
			t.Errorf("round trip of %q: %v", data, err)
		}
	})
}

func FuzzEncapsulate(f *testing.F) {
	f.Add("<html><head><style>p{}</style></head><body><p a=\"b>\">x &amp; y\r\n</p><!-- c --></body></html>")
	f.Add("  2 < 3 \\ {par}\t\u00a0\U0001F600\x00")
	f.Fuzz(func(t *testing.T, s string) {
		s = strings.ToValidUTF8(s, "?")
		for _, data := range [][]byte{rtf.EncapsulateHTML(s), rtf.EncapsulateText(s)} {
			res, err := rtf.Deencapsulate(data)
			if err != nil || res.Content != s {
				t.Errorf("%q came back as %q (%v) from %q", s, res.Content, err, data)
			}
		}
	})
}
