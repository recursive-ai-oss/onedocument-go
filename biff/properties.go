package biff

import (
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/binarycrypt"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/ole/propset"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func limitPart(b *book) error {
	return limits.Exceeded("MaxPartSize", b.lim.MaxPartSize, diag.Location{})
}

// summaries returns the property set streams of the file, decrypted where the
// file encrypted them.
func (b *book) summaries() map[string][]byte {
	out := map[string][]byte{}
	f := b.src.file
	if f == nil {
		return out
	}
	read := func(name string) []byte {
		if e, ok := f.Stat(name); !ok || e.Storage || e.Size > b.lim.MaxPartSize {
			return nil
		}
		data, err := f.ReadFile(name)
		if err != nil {
			b.defect("xls.properties", "the document properties cannot be read")
		}
		return data
	}
	for _, name := range []string{"\x05SummaryInformation", "\x05DocumentSummaryInformation"} {
		if data := read(name); data != nil {
			out[name] = data
		}
	}
	// CryptoAPI may encrypt the properties into a stream of their own
	// ([MS-OFFCRYPTO] 2.3.5.4).
	if c, ok := b.src.cipher.(binarycrypt.PropertiesCipher); ok && c.PropertiesEncrypted() {
		if data := read("encryption"); data != nil {
			streams, err := c.DecryptSummary(data)
			if err != nil {
				b.defect("xls.properties", "the encrypted document properties cannot be read")
			}
			for _, s := range streams {
				if !s.Storage {
					out[s.Name] = s.Data
				}
			}
		}
	}
	return out
}

// properties carries the summary streams ([MS-OSHARED] 2.3.3) into the
// document properties of the workbook.
func (b *book) properties(w *spreadsheet.Workbook) error {
	streams := b.summaries()
	summary, documentSummary := streams[propset.SummaryStreamName], streams[propset.DocumentSummaryStreamName]
	if summary == nil && documentSummary == nil {
		return nil
	}
	target, err := w.Properties()
	if err != nil {
		return err
	}
	var losses diag.LossReport
	err = propset.ReadDocumentProperties(target, summary, documentSummary, &losses, propset.WithLimits(b.lim))
	// A value the package cannot hold is a loss, not a failure.
	if err != nil || !losses.Lossless() {
		b.loss.Add("xls.properties", diag.Omitted, diag.Location{}, "document properties with no counterpart are left out")
	}
	return nil
}
