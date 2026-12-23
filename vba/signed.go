package vba

import (
	"bytes"
	"cmp"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/codepage"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/ole"
	"recursiveai.org/go/onedocument/ole/propset"
)

// WriteSignedContent writes the bytes of a project that a signature of the
// given kind digests ([MS-OVBA] 2.4.2), for a caller to hash:
//
//   - [LegacySignature]: the content normalized data (2.4.2.1), whose MD5 is
//     the content hash (2.4.2.3);
//   - [AgileSignature]: that, then the forms normalized data (2.4.2.2), as
//     the agile content hash takes them (2.4.2.4);
//   - [V3Signature]: the V3 content normalized data (2.4.2.5), then the
//     normalized PROJECT stream (2.4.2.6), as the V3 content hash takes them
//     (2.4.2.7).
//
// The project's root storage is at root in f: "" or "/" for a vbaProject.bin,
// the storage of the macros in a binary document. A project that cannot be
// read whole, such as one with a module whose stream is missing, is an error
// matching [diag.ErrFormat]: a digest of part of it would mean nothing.
// [WithLimits] applies, and bounds what is written by MaxTotalSize.
func WriteSignedContent(w io.Writer, f *ole.File, root string, kind SignatureKind, opts ...Option) error {
	if kind < LegacySignature || kind > V3Signature {
		return diag.NewError(diag.ErrInvalid, "vba.signature-kind", diag.Location{}, "no such kind of signature")
	}
	lim := newConfig(opts).lim.WithDefaults()
	prefix := strings.TrimSuffix(root, "/")
	if !hasProject(f, prefix) {
		return signedFault(prefix, "there is no project")
	}
	s := &signedContent{
		reader: reader{lim: lim, f: f, prefix: prefix, p: &Project{}, budget: lim.MaxTotalSize},
		w:      w, left: lim.MaxTotalSize, kind: kind,
	}
	if err := s.dir(); err != nil {
		return err
	}
	switch kind {
	case AgileSignature:
		return s.forms()
	case V3Signature:
		return s.project(true)
	}
	return nil
}

func signedFault(part, msg string) error {
	return diag.NewError(diag.ErrFormat, "vba.signed-content", diag.Location{Part: part}, msg)
}

type signedContent struct {
	reader
	w    io.Writer
	left int64 // bytes that may still be written
	kind SignatureKind

	// page is the code page of the project.
	page int
	// streams maps a module name, in upper case, to the name of its stream.
	streams map[string]string
}

func (s *signedContent) write(parts ...[]byte) error {
	for _, b := range parts {
		if s.left -= int64(len(b)); s.left < 0 {
			return limits.Exceeded("MaxTotalSize", s.lim.MaxTotalSize, diag.Location{})
		}
		if _, err := s.w.Write(b); err != nil {
			return err
		}
	}
	return nil
}

// signedModule is what the dir stream says about one module.
type signedModule struct {
	name, wideName []byte
	stream         string
	offset         uint32
	// types are the records that V3 takes before the source, as stored.
	procedural, readOnly, private []byte
}

// dir walks the records of the dir stream in their stored order.
func (s *signedContent) dir() error {
	packed, ok, err := s.stream("VBA/dir")
	if err != nil {
		return err
	}
	if !ok {
		return signedFault("/VBA/dir", "there is no dir stream")
	}
	data, damaged, err := s.expand(packed)
	if err != nil {
		return err
	}
	if damaged {
		return signedFault("/VBA/dir", "the dir stream is damaged")
	}
	s.streams = map[string]string{}
	v3 := s.kind == V3Signature
	s.page = 1252
	var (
		m        *signedModule
		modules  int
		original bool // within a reference that began with an original record
		ended    bool
	)
	for len(data) > 0 && !ended {
		rec, rest, ok := nextRecord(data)
		if !ok {
			break
		}
		raw := data[:len(data)-len(rest)]
		data = rest
		b := rec.data
		// V3 takes whole records, the headers of some and nothing of others.
		var take []byte
		switch rec.id {
		case recSysKind, recCodePage, recDocString, recDocStringW, recHelpFile, recHelpFile2,
			recHelpContext, recModules, recCookie:
			take = raw[:6]
			if rec.id == recCodePage {
				s.page = int(u16(b))
			}
		case recLCID, recLCIDInvoke, recLibFlags, recVersion, recConstantsW:
			take = raw
		case recName, recConstants:
			take = raw
			if !v3 {
				if err := s.write(b); err != nil {
					return err
				}
			}
		case recReferenceName, recRefNameW:
			if m == nil && !original {
				take = raw
			}
		case recRegistered:
			original, take = false, raw
			// The record's size is left out, its own lengths are not.
			take = append(slices.Clone(raw[:2]), b...)
			if !v3 {
				if err := s.write([]byte{0x7B}); err != nil {
					return err
				}
			}
		case recProject:
			original = false
			take = append(slices.Clone(raw[:2]), b...)
			if !v3 {
				// The bytes of the lengths, names and version up to the
				// first that is zero (2.4.2.1).
				head, _, _ := bytes.Cut(b, []byte{0})
				if err := s.write(head); err != nil {
					return err
				}
			}
		case recOriginal:
			original, take = true, raw
		case recControl:
			if !original {
				take = append(slices.Clone(raw[:2]), b...)
			}
		case recExtended:
			if !original {
				take = append(slices.Clone(raw[:2]), b...)
			}
			original = false
		case recModuleName:
			m, original = &signedModule{name: b}, false
		case recTerminator:
			ended, take = true, raw
		case recNameW, recStreamName, recStreamUnicode, recOffset, recProcedural, recReadOnly, recPrivate, recModuleEnd:
			if m == nil {
				break
			}
			switch rec.id {
			case recNameW:
				m.wideName = b
			case recStreamName:
				if m.stream == "" {
					m.stream = codepage.Text(s.page, b)
				}
			case recStreamUnicode:
				if len(b) > 1 {
					m.stream = utf16Text(b)
				}
			case recOffset:
				m.offset = u32(b)
			case recProcedural:
				m.procedural = raw
			case recReadOnly:
				m.readOnly = raw
			case recPrivate:
				m.private = raw
			case recModuleEnd:
				if modules++; modules > s.lim.MaxRecords {
					return limits.Exceeded("MaxRecords", int64(s.lim.MaxRecords), diag.Location{Part: "/VBA/dir"})
				}
				if m.stream == "" {
					m.stream = codepage.Text(s.page, m.name)
				}
				s.streams[strings.ToUpper(codepage.Text(s.page, m.name))] = m.stream
				if err := s.module(m); err != nil {
					return err
				}
				m = nil
			}
		}
		if v3 && take != nil {
			if err := s.write(take); err != nil {
				return err
			}
		}
	}
	if !ended {
		return signedFault("/VBA/dir", "the dir stream ends before its terminator")
	}
	return nil
}

// The attribute lines that every module of one kind has, which V3 passes over.
var defaultAttributes = []string{
	`Attribute VB_Base = "0{00020820-0000-0000-C000-000000000046}"`,
	"Attribute VB_GlobalNameSpace = False",
	"Attribute VB_Creatable = False",
	"Attribute VB_PredeclaredId = True",
	"Attribute VB_Exposed = True",
	"Attribute VB_TemplateDerived = False",
	"Attribute VB_Customizable = True",
}

func hasPrefixFold(b []byte, prefix string) bool {
	return len(b) >= len(prefix) && strings.EqualFold(string(b[:len(prefix)]), prefix)
}

// sourceLines splits module source at each CR, and at each LF that does not
// follow one.
func sourceLines(text []byte, line func([]byte) error) error {
	start := 0
	var previous byte
	for i, c := range text {
		if c == '\r' || c == '\n' && previous != '\r' {
			if err := line(text[start:i]); err != nil {
				return err
			}
			start = i + 1
		} else if c == '\n' {
			start = i + 1
		}
		previous = c
	}
	return line(text[start:])
}

func (s *signedContent) module(m *signedModule) error {
	part := "/VBA/" + m.stream
	var b []byte
	ok := false
	if !strings.Contains(m.stream, "/") {
		var err error
		if b, ok, err = s.reader.stream("VBA/" + m.stream); err != nil {
			return err
		}
	}
	if !ok || uint64(m.offset) >= uint64(len(b)) {
		return signedFault(part, "the source of a module is missing")
	}
	text, damaged, err := s.expand(b[m.offset:])
	if err != nil {
		return err
	}
	if damaged {
		return signedFault(part, "the source of a module is damaged")
	}
	if s.kind != V3Signature {
		return sourceLines(text, func(line []byte) error {
			if hasPrefixFold(line, "attribute") {
				return nil
			}
			return s.write(line)
		})
	}
	if err := s.write(m.procedural, m.readOnly, m.private); err != nil {
		return err
	}
	named := false
	lf := []byte{'\n'}
	err = sourceLines(text, func(line []byte) error {
		if hasPrefixFold(line, "attribute") &&
			(hasPrefixFold(line, "Attribute VB_Name = ") || slices.Contains(defaultAttributes, string(line))) {
			return nil
		}
		named = true
		return s.write(line, lf)
	})
	if err != nil || !named {
		return err
	}
	name := m.wideName
	if len(name) == 0 {
		name = m.name
	}
	return s.write(name, lf)
}

// forms writes the forms normalized data: the storage of each designer the
// PROJECT stream names (2.4.2.2).
func (s *signedContent) forms() error { return s.project(false) }

// project goes through the properties of the PROJECT stream. The designers'
// storages are written where they are named and, with properties, so is what
// each property says (2.4.2.6).
func (s *signedContent) project(properties bool) error {
	text, ok, err := s.stream("PROJECT")
	if err != nil {
		return err
	}
	if !ok {
		return signedFault("/PROJECT", "there is no PROJECT stream")
	}
	var children map[string][]ole.Entry
	section := ""
	extender := false
	return sourceLines(text, func(line []byte) error {
		line = bytes.TrimRight(line, "\x00")
		switch {
		case len(line) == 0:
			return nil
		case line[0] == '[':
			section = string(line)
			if properties && section == "[Host Extender Info]" && !extender {
				extender = true
				return s.write([]byte("Host Extender Info"))
			}
			return nil
		case section == "[Host Extender Info]" && properties:
			return s.write(line)
		case section != "":
			return nil
		}
		key, value, found := bytes.Cut(line, []byte{'='})
		if !found {
			return nil
		}
		value = []byte(unquote(string(value)))
		if string(key) == "BaseClass" {
			if children == nil {
				if children, err = s.children(); err != nil {
					return err
				}
			}
			name := codepage.Text(s.page, value)
			if stream, ok := s.streams[strings.ToUpper(name)]; ok {
				name = stream
			}
			if err := s.storage(children, s.prefix+"/"+name); err != nil {
				return err
			}
		}
		switch string(key) {
		case "ID", "Document", "CMG", "DPB", "GC":
			return nil
		}
		if !properties {
			return nil
		}
		return s.write(key, value)
	})
}

// children lists what each storage of the file holds, in the order of the
// compound file's directory: shorter names first, then by upper case.
func (s *signedContent) children() (map[string][]ole.Entry, error) {
	out := map[string][]ole.Entry{}
	n := 0
	for e := range s.f.Entries() {
		if n++; n > s.lim.MaxRecords {
			return nil, limits.Exceeded("MaxRecords", int64(s.lim.MaxRecords), diag.Location{})
		}
		parent := strings.ToUpper(strings.TrimSuffix(e.Path, "/"+e.Name))
		out[parent] = append(out[parent], e)
	}
	upper := func(name string) []uint16 { return utf16.Encode([]rune(strings.Map(unicode.ToUpper, name))) }
	for _, list := range out {
		slices.SortFunc(list, func(a, b ole.Entry) int {
			x, y := upper(a.Name), upper(b.Name)
			return cmp.Or(cmp.Compare(len(x), len(y)), slices.Compare(x, y))
		})
	}
	return out, nil
}

// storage writes the streams below a storage, each padded with zeros to a
// whole number of blocks of 1023 bytes.
func (s *signedContent) storage(children map[string][]ole.Entry, path string) error {
	var zeros [1023]byte
	stack := slices.Clone(children[strings.ToUpper(path)])
	slices.Reverse(stack)
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if e.Storage {
			below := children[strings.ToUpper(e.Path)]
			for i := len(below) - 1; i >= 0; i-- {
				stack = append(stack, below[i])
			}
			continue
		}
		if e.Size > s.lim.MaxPartSize {
			return limits.Exceeded("MaxPartSize", s.lim.MaxPartSize, diag.Location{Part: e.Path})
		}
		b, err := s.f.ReadFile(e.Path)
		if err != nil {
			return err
		}
		if err := s.write(b, zeros[:(len(zeros)-len(b)%len(zeros))%len(zeros)]); err != nil {
			return err
		}
	}
	return nil
}

// StoredSignature finds the project of a binary Word file or workbook and the
// signature kept for it: the storage that is the project's root, and a
// DigSigBlob or WordSigBlob ([MS-OSHARED] 2.3.2.2 and 2.3.2.3), which is nil
// when the project is not signed. The root is empty when there is no project.
// [WithLimits] applies.
func StoredSignature(f *ole.File, opts ...Option) (root string, signature []byte, err error) {
	lim := newConfig(opts).lim.WithDefaults()
	switch {
	case hasProject(f, docStorage):
		// The document variable "Sign" of a Word file.
		signature, _, err = wordSignature(f, lim, false)
		return docStorage, signature, err
	case hasProject(f, xlsStorage):
		b, err := readStream(f, propset.DocumentSummaryStreamName, lim)
		if err != nil || b == nil {
			return xlsStorage, nil, err
		}
		s, _, err := propset.Read(b, propset.WithLimits(lim))
		if err != nil {
			return xlsStorage, nil, err
		}
		if p, ok := s.Set(propset.DocumentSummaryInformation).Get(pidSignature); ok {
			signature, _ = p.Value.([]byte)
		}
		return xlsStorage, signature, nil
	}
	return "", nil, nil
}
