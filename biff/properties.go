package biff

import (
	"strconv"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/internal/oleps"
	"recursiveai.org/go/onedocument/officecrypt"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func limitPart(b *book) error {
	return limits.Exceeded("MaxPartSize", b.lim.MaxPartSize, diag.Location{})
}

var summaryFields = map[uint32]docprops.Field{2: docprops.Title, 3: docprops.Subject, 4: docprops.Creator,
	5: docprops.Keywords, 6: docprops.Description, 8: docprops.LastModifiedBy, 9: docprops.Revision,
	0x0B: docprops.LastPrinted, 0x0C: docprops.Created, 0x0D: docprops.Modified, 0x12: docprops.Application}

var documentFields = map[uint32]docprops.Field{2: docprops.Category, 0x0E: docprops.Manager, 0x0F: docprops.Company,
	0x1A: docprops.ContentType, 0x1B: docprops.ContentStatus, 0x1C: docprops.Language, 0x1D: docprops.Version}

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
	if c, ok := b.src.cipher.(*officecrypt.Cipher); ok && c.Info().PropertiesEncrypted {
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
	var target *docprops.Properties
	lost := func() {
		b.loss.Add("xls.properties", diag.Omitted, diag.Location{}, "document properties with no counterpart are left out")
	}
	for _, name := range []string{"\x05SummaryInformation", "\x05DocumentSummaryInformation"} {
		if streams[name] == nil {
			continue
		}
		sets, _ := oleps.Read(streams[name])
		for _, set := range sets {
			var fields map[uint32]docprops.Field
			switch set.FMTID {
			case oleps.SummaryInformation:
				fields = summaryFields
			case oleps.DocSummaryInformation:
				fields = documentFields
			}
			for _, p := range set.Properties {
				custom := set.FMTID == oleps.UserDefined && p.Name != ""
				if p.Value == nil || p.Value == "" || !custom && fields[p.ID] == 0 {
					continue
				}
				if target == nil {
					var err error
					if target, err = w.Properties(); err != nil {
						return err
					}
				}
				var err error
				switch v := p.Value.(type) {
				case string:
					if custom {
						err = target.SetCustom(p.Name, v)
					} else {
						err = target.Set(fields[p.ID], v)
					}
				case int64:
					if custom {
						err = target.SetCustom(p.Name, v)
					} else {
						err = target.Set(fields[p.ID], strconv.FormatInt(v, 10))
					}
				case time.Time:
					if custom {
						err = target.SetCustom(p.Name, v)
					} else {
						err = target.SetTime(fields[p.ID], v)
					}
				default:
					if custom {
						err = target.SetCustom(p.Name, v)
					}
				}
				if err != nil {
					lost()
				}
			}
		}
	}
	return nil
}
