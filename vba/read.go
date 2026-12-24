package vba

import (
	"encoding/binary"
	"errors"
	"strconv"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/codepage"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/ole"
)

// Records of the dir stream ([MS-OVBA] 2.3.4.2).
const (
	recSysKind       = 0x01
	recLCID          = 0x02
	recCodePage      = 0x03
	recName          = 0x04
	recDocString     = 0x05
	recHelpFile      = 0x06
	recHelpContext   = 0x07
	recLibFlags      = 0x08
	recVersion       = 0x09
	recConstants     = 0x0C
	recRegistered    = 0x0D
	recProject       = 0x0E
	recModules       = 0x0F
	recTerminator    = 0x10
	recCookie        = 0x13
	recLCIDInvoke    = 0x14
	recReferenceName = 0x16
	recModuleName    = 0x19
	recStreamName    = 0x1A
	recModuleDoc     = 0x1C
	recModuleHelp    = 0x1E
	recProcedural    = 0x21
	recClass         = 0x22
	recReadOnly      = 0x25
	recPrivate       = 0x28
	recModuleEnd     = 0x2B
	recModuleCookie  = 0x2C
	recControl       = 0x2F
	recExtended      = 0x30
	recOffset        = 0x31
	recStreamUnicode = 0x32
	recOriginal      = 0x33
	recConstantsW    = 0x3C
	recHelpFile2     = 0x3D
	recRefNameW      = 0x3E
	recDocStringW    = 0x40
	recNameW         = 0x47
	recModuleDocW    = 0x48
	recCompat        = 0x4A
)

type reader struct {
	lim    diag.Limits
	f      *ole.File
	prefix string // of the project storage
	p      *Project
	budget int64 // decompressed bytes left
}

func (r *reader) defect(code string, sev diag.Severity, part, msg string) {
	if len(r.p.defects) < r.lim.MaxDefects {
		r.p.defects = append(r.p.defects, diag.Defect{Code: code, Severity: sev, Message: msg, Location: diag.Location{Part: part}})
	}
}

// stream returns the content of a stream of the project, or false.
func (r *reader) stream(name string) ([]byte, bool, error) {
	path := r.prefix + "/" + name
	e, ok := r.f.Stat(path)
	if !ok || e.Storage {
		return nil, false, nil
	}
	if e.Size > r.lim.MaxPartSize {
		return nil, false, limits.Exceeded("MaxPartSize", r.lim.MaxPartSize, diag.Location{Part: path})
	}
	b, err := r.f.ReadFile(path)
	return b, err == nil, err
}

// expand decompresses within the total budget of one project, which many
// modules that name one stream would otherwise exceed many times over.
func (r *reader) expand(data []byte) (out []byte, damaged bool, err error) {
	out, err = Decompress(data, min(r.lim.MaxPartSize, max(r.budget, 1)))
	if errors.Is(err, diag.ErrLimit) {
		return nil, false, limits.Exceeded("MaxExpansionRatio", r.lim.MaxExpansionRatio, diag.Location{})
	}
	r.budget -= int64(len(out))
	return out, err != nil, nil
}

// hasProject reports whether the storage at prefix looks like a project root
// storage ([MS-OVBA] 2.2.1).
func hasProject(f *ole.File, prefix string) bool {
	if e, ok := f.Stat(prefix + "/VBA"); ok && e.Storage {
		return true
	}
	e, ok := f.Stat(prefix + "/PROJECT")
	return ok && !e.Storage
}

// readProject reads the project whose root storage is at root, "" or "/" for
// the root of the file; it returns nil when there is none.
func readProject(f *ole.File, root string, lim diag.Limits) (*Project, error) {
	prefix := strings.TrimSuffix(root, "/")
	if !hasProject(f, prefix) {
		return nil, nil
	}
	p := &Project{CodePage: 1252, SysKind: Win32, id: "{00000000-0000-0000-0000-000000000000}"}
	r := &reader{lim: lim, f: f, prefix: prefix, p: p}
	src, err := copyStorage(f, prefix, lim)
	if err != nil {
		return nil, err
	}
	p.src = src
	var stored int64
	for e := range src.Entries() {
		if !e.Storage {
			stored += e.Size
		}
	}
	r.budget = limits.Expanded(lim, stored)

	version := -1
	cache, ok, err := r.stream("VBA/_VBA_PROJECT")
	switch {
	case err != nil:
		return nil, err
	case !ok:
		r.defect("vba.version-stream-missing", diag.Repaired, "/VBA/_VBA_PROJECT", "there is no _VBA_PROJECT stream")
	case len(cache) < 7:
		r.defect("vba.version-stream-short", diag.Repaired, "/VBA/_VBA_PROJECT", "the _VBA_PROJECT stream is cut short")
	default:
		version = int(binary.LittleEndian.Uint16(cache[2:]))
	}

	if err := r.dir(); err != nil {
		return nil, err
	}
	if !codepage.Supported(p.CodePage) {
		r.defect("encoding.vba-code-page", diag.Repaired, "/VBA/dir", "code page "+strconv.Itoa(p.CodePage)+" is read as 1252")
	}
	if err := r.projectStream(); err != nil {
		return nil, err
	}
	if err := r.sources(); err != nil {
		return nil, err
	}

	listed := map[string]bool{"DIR": true, "_VBA_PROJECT": true}
	stale := false
	for _, m := range p.Modules {
		listed[strings.ToUpper(m.stream())] = true
		if m.TextOffset > 0 {
			p.HasPCode = true
			stale = stale || !m.SourceAvailable
		}
	}
	for e := range src.Entries() {
		name, inVBA := strings.CutPrefix(strings.ToUpper(e.Path), "/VBA/")
		if inVBA && !e.Storage && !listed[name] && !strings.HasPrefix(name, "__SRP_") {
			stale = true
		}
		if design, ok := strings.CutSuffix(e.Path, "/\x03VBFrame"); ok && strings.Count(design, "/") == 1 {
			p.Designers = append(p.Designers, design[1:])
		}
	}
	// 2.3.4.1: a version of 0xFFFF has no cache an application would use.
	p.MayDisagree = stale && version >= 0 && version != 0xFFFF
	for i, name := range []string{"\x05DigitalSignature", "\x05DigitalSignatureEx", "\x05DigitalSignatureExt"} {
		if _, ok := src.Stat(name); ok {
			p.addSignature(SignatureKind(i + 1))
		}
	}
	return p, nil
}

// copyStorage copies the storage at prefix into a file of its own.
func copyStorage(f *ole.File, prefix string, lim diag.Limits) (*ole.File, error) {
	path := prefix
	if path == "" {
		path = "/"
	}
	o, err := f.ObjectStorage(path)
	if err != nil {
		return nil, err
	}
	return o.Compound()
}

type record struct {
	id   uint16
	data []byte
}

// nextRecord reads the record at the start of b. PROJECTVERSION declares a
// size that leaves out its minor number (2.3.4.2.1.11).
func nextRecord(b []byte) (rec record, rest []byte, ok bool) {
	if len(b) < 6 {
		return rec, b, false
	}
	rec.id = binary.LittleEndian.Uint16(b)
	n := uint64(binary.LittleEndian.Uint32(b[2:]))
	if rec.id == recVersion {
		n = 6
	}
	if n > uint64(len(b)-6) {
		return rec, b, false
	}
	rec.data = b[6 : 6+n]
	return rec, b[6+n:], true
}

func u32(b []byte) uint32 {
	if len(b) < 4 {
		return 0
	}
	return binary.LittleEndian.Uint32(b)
}

func u16(b []byte) uint16 {
	if len(b) < 2 {
		return 0
	}
	return binary.LittleEndian.Uint16(b)
}

// sized reads a length and that many bytes.
func sized(b []byte) (value, rest []byte) {
	if len(b) < 4 {
		return nil, nil
	}
	n := min(uint64(u32(b)), uint64(len(b)-4))
	return b[4 : 4+n], b[4+n:]
}

func utf16Text(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

func (r *reader) dir() error {
	p := r.p
	dropped := func(code, msg string) {
		p.broken = true
		r.defect(code, diag.Dropped, "/VBA/dir", msg)
	}
	packed, ok, err := r.stream("VBA/dir")
	if err != nil {
		return err
	}
	if !ok {
		dropped("vba.dir-missing", "there is no dir stream, so no modules are listed")
		return nil
	}
	data, damaged, err := r.expand(packed)
	if err != nil {
		return err
	}
	if damaged {
		if len(data) == 0 {
			dropped("vba.bad-compression", "the dir stream cannot be decompressed")
			return nil
		}
		r.defect("vba.bad-compression", diag.Repaired, "/VBA/dir", "the dir stream is damaged; what decoded before the damage is used")
	}

	var (
		m        *Module    // being read
		ref      *Reference // the last added, for the records that belong to it
		name     string     // of the reference that follows
		named    bool
		extended bool // the next name belongs to a control's extended record
		count    = -1
		ended    bool
		unknown  bool
	)
	text := func(b []byte) string { return codepage.Text(p.CodePage, b) }
	wide := func(dst *string, b []byte) {
		if len(b) > 1 {
			*dst = utf16Text(b)
		}
	}
	add := func(x Reference) error {
		if len(p.References) >= r.lim.MaxRecords {
			return limits.Exceeded("MaxRecords", int64(r.lim.MaxRecords), diag.Location{Part: "/VBA/dir"})
		}
		x.Name, name, named = name, "", false
		p.References = append(p.References, x)
		ref = &p.References[len(p.References)-1]
		return nil
	}
	for len(data) > 0 && !ended {
		rec, rest, ok := nextRecord(data)
		if !ok {
			break
		}
		data = rest
		b := rec.data
		switch rec.id {
		case recSysKind:
			p.SysKind = SysKind(u32(b))
		case recCompat:
			p.CompatVersion = u32(b)
		case recLCID:
			p.LCID = u32(b)
		case recLCIDInvoke:
			p.LCIDInvoke = u32(b)
		case recCodePage:
			p.CodePage = int(u16(b))
		case recName:
			p.Name = text(b)
		case recDocString:
			p.Description = text(b)
		case recDocStringW:
			wide(&p.Description, b)
		case recHelpFile:
			p.HelpFile = text(b)
		case recHelpFile2, recModuleHelp:
			if m != nil && rec.id == recModuleHelp {
				m.HelpContext = u32(b)
			}
		case recHelpContext:
			p.HelpContext = u32(b)
		case recLibFlags:
			p.LibFlags = u32(b)
		case recVersion:
			p.VersionMajor, p.VersionMinor = u32(b), u16(b[4:])
		case recConstants:
			p.Constants = text(b)
		case recConstantsW:
			wide(&p.Constants, b)
		case recReferenceName:
			name, named = text(b), true
			extended = ref != nil && (ref.Kind == Control && ref.TypeLib == [16]byte{} || ref.Control != nil && ref.Control.TypeLib == [16]byte{})
		case recRefNameW:
			if named {
				wide(&name, b)
			}
		case recRegistered:
			lib, _ := sized(b)
			if err := add(Reference{Kind: Registered, Libid: text(lib)}); err != nil {
				return err
			}
		case recProject:
			absolute, more := sized(b)
			relative, more := sized(more)
			x := Reference{Kind: ProjectReference, Libid: text(absolute), RelativeLibid: text(relative), Major: u32(more)}
			if len(more) >= 6 {
				x.Minor = u16(more[4:])
			}
			if err := add(x); err != nil {
				return err
			}
		case recOriginal:
			if err := add(Reference{Kind: Original, Libid: text(b)}); err != nil {
				return err
			}
		case recControl:
			lib, _ := sized(b)
			c := Reference{Kind: Control, TwiddledLibid: text(lib)}
			if ref != nil && ref.Kind == Original && ref.Control == nil {
				c.Name, name, named = name, "", false
				ref.Control = &c
			} else if err := add(c); err != nil {
				return err
			}
		case recExtended:
			c := ref
			if c != nil && c.Kind == Original {
				c = c.Control
			}
			if c != nil && c.Kind == Control {
				lib, more := sized(b)
				c.Libid = text(lib)
				// Six reserved bytes, the original type library and a cookie.
				if len(more) >= 26 {
					copy(c.TypeLib[:], more[6:])
					c.Cookie = u32(more[22:])
				}
				if extended {
					name, named, extended = "", false, false
				}
			}
		case recModules:
			count = int(u16(b))
		case recCookie, recModuleCookie:
		case recModuleName:
			if len(p.Modules) >= r.lim.MaxRecords {
				return limits.Exceeded("MaxRecords", int64(r.lim.MaxRecords), diag.Location{Part: "/VBA/dir"})
			}
			m = &Module{Name: text(b), Kind: Standard}
		case recTerminator:
			ended = true
		case recNameW, recStreamName, recStreamUnicode, recModuleDoc, recModuleDocW, recOffset, recProcedural, recClass,
			recReadOnly, recPrivate, recModuleEnd:
			if m == nil {
				break
			}
			switch rec.id {
			case recNameW:
				wide(&m.Name, b)
			case recStreamName:
				m.StreamName = text(b)
			case recStreamUnicode:
				wide(&m.StreamName, b)
			case recModuleDoc:
				m.DocString = text(b)
			case recModuleDocW:
				wide(&m.DocString, b)
			case recOffset:
				m.TextOffset = u32(b)
			case recClass:
				m.Kind = Class
			case recReadOnly:
				m.ReadOnly = true
			case recPrivate:
				m.Private = true
			case recModuleEnd:
				p.Modules = append(p.Modules, m)
				m = nil
			}
		default:
			unknown = true
		}
	}
	if unknown {
		r.defect("vba.unknown-record", diag.Repaired, "/VBA/dir", "records the specification does not define are skipped")
	}
	switch {
	case !ended:
		p.broken = true
		r.defect("vba.dir-cut-short", diag.Repaired, "/VBA/dir", "the dir stream ends before its terminator")
	case count != len(p.Modules):
		r.defect("vba.module-count", diag.Repaired, "/VBA/dir", "the module count does not agree with the modules listed")
	}
	return nil
}

// unquote removes the quotes of a PROJECT value, in which a quote is doubled.
func unquote(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return strings.ReplaceAll(s[1:len(s)-1], `""`, `"`)
	}
	return s
}

func projectLines(text string) []string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	return strings.Split(strings.TrimRight(text, "\n\x00"), "\n")
}

// The keys of module lines (2.3.1.3).
var moduleKeys = map[string]ModuleKind{"Module": Standard, "Class": Class, "Document": Document, "BaseClass": Designer}

// projectStream reads the PROJECT stream (2.3.1): the kinds of the modules
// and the protection.
func (r *reader) projectStream() error {
	p := r.p
	b, ok, err := r.stream("PROJECT")
	if err != nil {
		return err
	}
	if !ok {
		r.defect("vba.project-stream-missing", diag.Repaired, "/PROJECT", "there is no PROJECT stream")
		return nil
	}
	p.lines = projectLines(codepage.Text(p.CodePage, b))
	kinds := map[string]ModuleKind{}
	var secrets [3][]byte
	for _, line := range p.lines {
		if strings.HasPrefix(line, "[") {
			break
		}
		key, value, _ := strings.Cut(line, "=")
		if kind, ok := moduleKeys[key]; ok {
			if kind == Document {
				value, _, _ = strings.Cut(value, "/")
			}
			kinds[strings.ToUpper(value)] = kind
			continue
		}
		var at int
		switch key {
		case "ID":
			p.id = unquote(value)
			continue
		case "CMG":
			at = 0
		case "DPB":
			at = 1
		case "GC":
			at = 2
		default:
			continue
		}
		p.secrets[at] = unquote(value)
		data, ok := reveal(p.secrets[at])
		if !ok || at == 0 && len(data) != 4 || at != 0 && len(data) == 0 {
			p.Protection.Unreadable = true
			continue
		}
		secrets[at] = data
	}
	for _, m := range p.Modules {
		if kind, ok := kinds[strings.ToUpper(m.Name)]; ok {
			m.Kind = kind
		}
	}
	if state := secrets[0]; state != nil {
		p.Protection.UserProtected = state[0]&1 != 0
		p.Protection.HostProtected = state[0]&2 != 0
		p.Protection.VBEProtected = state[0]&4 != 0
	}
	p.Protection.password = string(secrets[1])
	p.Protection.Hidden = secrets[2] != nil && secrets[2][0] == 0
	if p.Protection.Unreadable {
		r.defect("vba.protection-unreadable", diag.Repaired, "/PROJECT", "the protection state cannot be decoded; the project counts as locked")
	}
	p.read = p.Protection
	return nil
}

func (r *reader) sources() error {
	for _, m := range r.p.Modules {
		m.origStream = m.stream()
		part := "/VBA/" + m.stream()
		var b []byte
		ok := false
		// A name with a slash is not a stream name, and must not be a path.
		if !strings.Contains(m.stream(), "/") {
			var err error
			if b, ok, err = r.stream("VBA/" + m.stream()); err != nil {
				return err
			}
		}
		switch {
		case !ok:
			r.defect("reference.vba-module-stream", diag.Dropped, part, "the module's stream is missing")
			continue
		case uint64(m.TextOffset) >= uint64(len(b)):
			r.defect("reference.vba-module-offset", diag.Dropped, part, "the source offset is outside the module stream")
			continue
		}
		packed := b[m.TextOffset:]
		text, damaged, err := r.expand(packed)
		if err != nil {
			return err
		}
		if damaged {
			if len(text) == 0 {
				r.defect("vba.bad-compression", diag.Dropped, part, "the source cannot be decompressed")
				continue
			}
			r.defect("vba.bad-compression", diag.Repaired, part, "the source is damaged; what decoded before the damage is kept")
		}
		m.Source = codepage.Text(r.p.CodePage, text)
		m.orig, m.raw, m.page, m.SourceAvailable = m.Source, packed, r.p.CodePage, true
	}
	return nil
}

func (p *Project) addSignature(k SignatureKind) {
	i := 0
	for ; i < len(p.Signatures) && p.Signatures[i] < k; i++ {
	}
	if i == len(p.Signatures) || p.Signatures[i] != k {
		p.Signatures = append(p.Signatures[:i], append([]SignatureKind{k}, p.Signatures[i:]...)...)
	}
}
