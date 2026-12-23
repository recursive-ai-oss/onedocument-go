package vba

import (
	"encoding/binary"
	"slices"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/ole"
	"recursiveai.org/go/onedocument/ole/propset"
)

// StoredSignature is one signature kept for the project of a binary file.
type StoredSignature struct {
	Kind SignatureKind
	// Data is a DigSigInfoSerialized structure ([MS-OSHARED] 2.3.2.1), what
	// the signature part of a package holds.
	Data []byte
}

// StoredProject is the project of a binary file as its signatures see it.
type StoredProject struct {
	// File is the compound file that holds the project: the file asked about,
	// or for a presentation usually one that was stored inside it.
	File *ole.File
	// Root is the storage of the project within File, as
	// [WriteSignedContent] takes it.
	Root string
	// Signatures are the signatures kept for the project, oldest form first.
	// A damaged file may hold two of one form.
	Signatures []StoredSignature
}

// FindStoredProject finds the project of a binary Word file, workbook or
// presentation and the signatures kept for it. A Word file can hold all three
// forms, in the document variables Sign, SigAgile and SigV3 ([MS-DOC]
// 2.9.298); a workbook or presentation holds the legacy form alone, in a
// property of its document summary ([MS-OSHARED] 2.3.2.4).
//
// It returns nil and no error when f has no project or is none of these. An
// encrypted document or presentation, and an encrypted workbook in which no
// signature can be seen, are errors matching [diag.ErrUnsupported].
// [WithLimits] applies.
func FindStoredProject(f *ole.File, opts ...Option) (*StoredProject, error) {
	lim := newConfig(opts).lim.WithDefaults()
	switch hostOf(f) {
	case packageHost:
		// An encrypted package.
		return nil, errEncrypted
	case wordHost:
		if encrypted, err := wordEncrypted(f, lim); err != nil || encrypted {
			return nil, orEncrypted(err)
		}
		if !hasProject(f, docStorage) {
			return nil, nil
		}
		u, err := readStwUser(f, lim)
		if err != nil {
			return nil, err
		}
		p := &StoredProject{File: f, Root: docStorage}
		if u == nil {
			return p, nil
		}
		if u.damaged {
			return nil, errVariables
		}
		for _, k := range wordVariables {
			for _, v := range u.valuesOf(k.name) {
				p.Signatures = append(p.Signatures, StoredSignature{k.kind, unwrapWord(v)})
			}
		}
		return p, nil
	case excelHost, powerPointHost:
		p := &StoredProject{File: f, Root: xlsStorage}
		encrypted := false
		if hostOf(f) == powerPointHost {
			ppt, err := readPresentation(f, lim)
			if err != nil {
				return nil, err
			}
			if ppt != nil && ppt.source != nil {
				p.File, p.Root = ppt.source, ""
			}
		} else {
			var err error
			if encrypted, err = workbookEncrypted(f, lim); err != nil {
				return nil, err
			}
		}
		if !hasProject(p.File, p.Root) {
			return nil, nil
		}
		data, err := propertySignature(f, lim)
		switch {
		case err != nil:
			return nil, err
		case data != nil:
			p.Signatures = []StoredSignature{{LegacySignature, unwrapBlob(data)}}
		case encrypted:
			return nil, errEncrypted
		}
		return p, nil
	}
	return nil, nil
}

// StoreSignatures keeps the signatures for the project of a binary file, in
// place of all those it had; none removes them. It does not make or check a
// signature. A workbook or presentation takes the legacy form alone. A file
// without a project is an error matching [diag.ErrInvalid]; an encrypted or
// damaged one, and a form the file has no place for, are
// [diag.ErrUnsupported]. On an error f is unchanged. [WithLimits] applies.
func StoreSignatures(f *ole.File, signatures []StoredSignature, opts ...Option) error {
	lim := newConfig(opts).lim.WithDefaults()
	for i, s := range signatures {
		if s.Kind < LegacySignature || s.Kind > V3Signature || len(s.Data) == 0 ||
			slices.ContainsFunc(signatures[:i], func(o StoredSignature) bool { return o.Kind == s.Kind }) {
			return diag.NewError(diag.ErrInvalid, "vba.signatures", diag.Location{}, "each signature needs data and a form of its own")
		}
		if int64(len(s.Data)) > lim.MaxPartSize {
			return &diag.LimitError{Limit: "MaxPartSize", Max: lim.MaxPartSize}
		}
	}
	if slices.ContainsFunc(f.Defects(), func(d diag.Defect) bool { return d.Severity != diag.Repaired }) {
		return diag.NewError(diag.ErrUnsupported, "unsupported.vba-damaged", diag.Location{},
			"the file is damaged, and writing it again could lose content")
	}
	host := hostOf(f)
	// Finding the project also refuses encrypted files.
	p, err := FindStoredProject(f, WithLimits(lim))
	if err != nil {
		return err
	}
	if p == nil {
		return diag.NewError(diag.ErrInvalid, "vba.no-project", diag.Location{}, "the file has no VBA project")
	}
	if host == wordHost {
		return storeWord(f, signatures, lim)
	}
	if host == excelHost {
		if encrypted, err := workbookEncrypted(f, lim); err != nil || encrypted {
			return orEncrypted(err)
		}
	}
	var legacy []byte
	for _, s := range signatures {
		if s.Kind != LegacySignature {
			return errForm
		}
		legacy = wrapBlob(s.Data)
	}
	return setPropertySignature(f, legacy, lim)
}

var errForm = diag.NewError(diag.ErrUnsupported, "unsupported.vba-signature-form", diag.Location{},
	"the file has no place for a signature of this form")

func orEncrypted(err error) error {
	if err != nil {
		return err
	}
	return errEncrypted
}

func hostOf(f *ole.File) host {
	has := func(name string) bool { _, ok := f.Stat(name); return ok }
	switch {
	case has("/EncryptedPackage"):
		return packageHost
	case has("/WordDocument"):
		return wordHost
	case has("/Workbook"), has("/Book"):
		return excelHost
	case has("/PowerPoint Document"):
		return powerPointHost
	}
	return bareHost
}

func wordEncrypted(f *ole.File, lim diag.Limits) (bool, error) {
	doc, err := readStream(f, "/WordDocument", lim)
	return len(doc) >= 12 && u16(doc[0x0A:])&0x0100 != 0, err
}

// workbookEncrypted looks for FilePass in the workbook globals.
func workbookEncrypted(f *ole.File, lim diag.Limits) (bool, error) {
	for _, name := range workbookStreams {
		b, err := readStream(f, name, lim)
		if err != nil {
			return false, err
		}
		for at := 0; at+4 <= len(b) && u16(b[at:]) != biffEOF; at += 4 + int(u16(b[at+2:])) {
			if u16(b[at:]) == biffFilePass {
				return true, nil
			}
		}
	}
	return false, nil
}

// The property of a workbook or presentation holds a DigSigBlob ([MS-OSHARED]
// 2.3.2.2), a Word variable a WordSigBlob (2.3.2.3). Both put eight bytes
// before the structure, and its offsets count them.

func unwrapBlob(b []byte) []byte {
	if len(b) >= 8 && u32(b[4:]) == 8 && uint64(u32(b)) <= uint64(len(b)-8) {
		return b[8 : 8+u32(b)]
	}
	return b
}

func wrapBlob(info []byte) []byte {
	if info == nil {
		return nil
	}
	padded := (len(info) + 3) &^ 3
	out := binary.LittleEndian.AppendUint32(nil, uint32(padded))
	out = binary.LittleEndian.AppendUint32(out, 8)
	out = append(out, info...)
	return append(out, make([]byte, padded-len(info))...)
}

func unwrapWord(b []byte) []byte {
	if len(b) >= 10 && u32(b[6:]) == 8 && uint64(u32(b[2:])) <= uint64(len(b)-10) {
		return b[10 : 10+u32(b[2:])]
	}
	return b
}

// wrapWord returns nil when the structure is too long for the 16-bit count of
// characters.
func wrapWord(info []byte) []byte {
	padded := len(info) + len(info)%2
	cch := (padded + 8) / 2
	if cch > 0xFFFF {
		return nil
	}
	out := binary.LittleEndian.AppendUint16(nil, uint16(cch))
	out = binary.LittleEndian.AppendUint32(out, uint32(len(info)))
	out = binary.LittleEndian.AppendUint32(out, 8)
	out = append(out, info...)
	return append(out, make([]byte, padded-len(info))...)
}

// propertySignature returns the signature property of the document summary,
// or nil when there is none.
func propertySignature(f *ole.File, lim diag.Limits) ([]byte, error) {
	b, err := readStream(f, propset.DocumentSummaryStreamName, lim)
	if err != nil || b == nil {
		return nil, err
	}
	s, _, err := propset.Read(b, propset.WithLimits(lim))
	if err != nil {
		return nil, err
	}
	if p, ok := s.Set(propset.DocumentSummaryInformation).Get(pidSignature); ok {
		if data, ok := p.Value.([]byte); ok && len(data) > 0 {
			return data, nil
		}
	}
	// What cannot be read might have been the signature.
	if propset.Damaged(b, propset.WithLimits(lim)) {
		return nil, errSummary
	}
	return nil, nil
}

var errSummary = diag.NewError(diag.ErrFormat, "vba.summary-damaged",
	diag.Location{Part: propset.DocumentSummaryStreamName}, "the document summary is damaged")

func setPropertySignature(f *ole.File, blob []byte, lim diag.Limits) error {
	if blob == nil {
		_, err := summarySignature(f, lim, true)
		return err
	}
	b, err := readStream(f, propset.DocumentSummaryStreamName, lim)
	if err != nil {
		return err
	}
	s := &propset.Stream{}
	if b != nil {
		if propset.Damaged(b, propset.WithLimits(lim)) {
			return errSummary
		}
		if s, _, err = propset.Read(b, propset.WithLimits(lim)); err != nil {
			return err
		}
	}
	set := s.Set(propset.DocumentSummaryInformation)
	if set == nil {
		// It is the first set of its stream ([MS-OSHARED] 2.3.3.2.2).
		set = propset.NewSet(propset.DocumentSummaryInformation)
		s.Sets = append([]*propset.Set{set}, s.Sets...)
	}
	if err := set.Set(pidSignature, propset.TypeBlob, blob); err != nil {
		return err
	}
	if b, err = s.Marshal(); err != nil {
		return err
	}
	return f.SetStream(propset.DocumentSummaryStreamName, b)
}
