package vba

import (
	"encoding/binary"
	"strconv"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/codepage"
	"recursiveai.org/go/onedocument/ole"
)

func invalid(code, msg string) error {
	return diag.NewError(diag.ErrInvalid, code, diag.Location{}, msg)
}

// check refuses a project that cannot be written without losing or breaking
// something.
func (p *Project) check() error {
	if p.broken {
		return invalid("vba.incomplete", "the module list could not be read in full, so the project cannot be rewritten")
	}
	if p.CodePage <= 0 || p.CodePage > 0xFFFF || len(p.Modules) > 0xFFFF {
		return invalid("vba.out-of-range", "the code page or the number of modules is out of range")
	}
	for _, s := range []string{p.Name, p.Description, p.HelpFile, p.Constants} {
		if strings.ContainsAny(s, "\x00\r\n") {
			return invalid("vba.bad-name", "a project property holds a line break or a null")
		}
	}
	seen := map[string]bool{}
	for _, m := range p.Modules {
		// A module name is a line of the PROJECT stream and names a stream
		// of at most 31 characters ([MS-CFB] 2.6.1).
		for _, name := range []string{m.Name, m.stream()} {
			if name == "" || len(utf16.Encode([]rune(name))) > 31 || strings.ContainsAny(name, "\x00\r\n=/\\:!\"[]") ||
				name[0] < ' ' {
				return invalid("vba.bad-name", "not a module name: "+strconv.Quote(name))
			}
		}
		stream := strings.ToUpper(m.stream())
		if stream == "DIR" || stream == "_VBA_PROJECT" || strings.HasPrefix(stream, "__SRP_") {
			return invalid("vba.bad-name", "the stream name "+m.stream()+" is taken by the project")
		}
		for _, key := range []string{"N" + strings.ToUpper(m.Name), "S" + stream} {
			if seen[key] {
				return invalid("vba.duplicate-module", "two modules are named "+m.Name)
			}
			seen[key] = true
		}
		if !m.SourceAvailable && m.Source == "" {
			return invalid("vba.source-unavailable", "the source of "+m.Name+" could not be read; set it or remove the module")
		}
	}
	return nil
}

// encode returns text in the project's code page, which must hold all of it.
func (p *Project) encode(s string) ([]byte, error) {
	b := codepage.Encode(p.CodePage, s)
	if codepage.Text(p.CodePage, b) != s {
		return nil, invalid("encoding.vba-code-page", "code page "+strconv.Itoa(p.CodePage)+" cannot hold the text")
	}
	return b, nil
}

type dirWriter struct {
	p *Project
	b []byte
}

func (w *dirWriter) record(id uint16, data []byte) {
	w.b = binary.LittleEndian.AppendUint16(w.b, id)
	w.b = binary.LittleEndian.AppendUint32(w.b, uint32(len(data)))
	w.b = append(w.b, data...)
}

func (w *dirWriter) num(id uint16, v uint32) {
	w.record(id, binary.LittleEndian.AppendUint32(nil, v))
}

func (w *dirWriter) text(id uint16, s string) { w.record(id, codepage.Encode(w.p.CodePage, s)) }

func wideBytes(s string) []byte {
	var b []byte
	for _, c := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, c)
	}
	return b
}

// both writes a string in the code page and again in UTF-16.
func (w *dirWriter) both(id, wide uint16, s string) {
	w.text(id, s)
	w.record(wide, wideBytes(s))
}

func (w *dirWriter) sized(b []byte, s string) []byte {
	v := codepage.Encode(w.p.CodePage, s)
	return append(binary.LittleEndian.AppendUint32(b, uint32(len(v))), v...)
}

func (w *dirWriter) reference(x *Reference) error {
	if x.Name != "" {
		w.both(recReferenceName, recRefNameW, x.Name)
	}
	switch x.Kind {
	case Registered:
		w.record(recRegistered, append(w.sized(nil, x.Libid), 0, 0, 0, 0, 0, 0))
	case ProjectReference:
		b := w.sized(w.sized(nil, x.Libid), x.RelativeLibid)
		b = binary.LittleEndian.AppendUint32(b, x.Major)
		w.record(recProject, binary.LittleEndian.AppendUint16(b, x.Minor))
	case Control:
		w.record(recControl, append(w.sized(nil, x.TwiddledLibid), 0, 0, 0, 0, 0, 0))
		if x.Name != "" {
			w.both(recReferenceName, recRefNameW, x.Name)
		}
		b := append(w.sized(nil, x.Libid), 0, 0, 0, 0, 0, 0)
		b = append(b, x.TypeLib[:]...)
		w.record(recExtended, binary.LittleEndian.AppendUint32(b, x.Cookie))
	case Original:
		w.text(recOriginal, x.Libid)
		if c := x.Control; c != nil {
			if c.Kind != Control {
				return invalid("vba.bad-reference", "only a control follows an original")
			}
			inner := *c
			inner.Control = nil
			return w.reference(&inner)
		}
	default:
		return invalid("vba.bad-reference", "a reference has no kind")
	}
	return nil
}

// dir is the content of the dir stream (2.3.4.2). Every offset is 0: a module
// stream holds source and nothing before it.
func (p *Project) dir() ([]byte, error) {
	w := &dirWriter{p: p}
	w.num(recSysKind, uint32(p.SysKind))
	if p.CompatVersion != 0 {
		w.num(recCompat, p.CompatVersion)
	}
	w.num(recLCID, p.LCID)
	w.num(recLCIDInvoke, p.LCIDInvoke)
	w.record(recCodePage, binary.LittleEndian.AppendUint16(nil, uint16(p.CodePage)))
	w.text(recName, p.Name)
	w.both(recDocString, recDocStringW, p.Description)
	w.text(recHelpFile, p.HelpFile)
	w.text(recHelpFile2, p.HelpFile)
	w.num(recHelpContext, p.HelpContext)
	w.num(recLibFlags, p.LibFlags)
	// PROJECTVERSION declares 4 bytes and has 6 (2.3.4.2.1.11).
	w.b = append(w.b, recVersion, 0, 4, 0, 0, 0)
	w.b = binary.LittleEndian.AppendUint32(w.b, p.VersionMajor)
	w.b = binary.LittleEndian.AppendUint16(w.b, p.VersionMinor)
	w.both(recConstants, recConstantsW, p.Constants)
	for i := range p.References {
		if err := w.reference(&p.References[i]); err != nil {
			return nil, err
		}
	}
	w.record(recModules, binary.LittleEndian.AppendUint16(nil, uint16(len(p.Modules))))
	w.record(recCookie, []byte{0xFF, 0xFF})
	for _, m := range p.Modules {
		w.text(recModuleName, m.Name)
		w.record(recNameW, wideBytes(m.Name))
		w.both(recStreamName, recStreamUnicode, m.stream())
		w.both(recModuleDoc, recModuleDocW, m.DocString)
		w.num(recOffset, 0)
		w.num(recModuleHelp, m.HelpContext)
		w.record(recModuleCookie, []byte{0xFF, 0xFF})
		if m.Kind <= Standard {
			w.record(recProcedural, nil)
		} else {
			w.record(recClass, nil)
		}
		if m.ReadOnly {
			w.record(recReadOnly, nil)
		}
		if m.Private {
			w.record(recPrivate, nil)
		}
		w.record(recModuleEnd, nil)
	}
	w.record(recTerminator, nil)
	return w.b, nil
}

// projectText is the PROJECT stream (2.3.1). Lines the project has no field
// for are kept, and so is the workspace of the modules that remain.
func (p *Project) projectText() string {
	id := p.id
	if id == "" || p.Protection != p.read && p.Protection.HasPassword() {
		// A password hash requires the null class identifier (2.3.1.2).
		id = "{00000000-0000-0000-0000-000000000000}"
	}
	secrets := p.secrets
	if p.Protection != p.read || id != p.id || secrets == [3]string{} {
		var state [4]byte
		for i, set := range []bool{p.Protection.UserProtected, p.Protection.HostProtected, p.Protection.VBEProtected} {
			if set {
				state[0] |= 1 << i
			}
		}
		password, visible := []byte(p.Protection.password), byte(0xFF)
		if len(password) == 0 {
			password = []byte{0}
		}
		if p.Protection.Hidden {
			visible = 0
		}
		secrets = [3]string{obfuscate(state[:], id), obfuscate(password, id), obfuscate([]byte{visible}, id)}
	}
	quote := func(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
	b := []string{"ID=" + quote(id)}
	for _, m := range p.Modules {
		switch m.Kind {
		case Class:
			b = append(b, "Class="+m.Name)
		case Designer:
			b = append(b, "BaseClass="+m.Name)
		case Document:
			b = append(b, "Document="+m.Name+"/&H00000000")
		default:
			b = append(b, "Module="+m.Name)
		}
	}
	var extra, sections []string
	kept := map[string]bool{}
	for _, m := range p.Modules {
		kept[strings.ToUpper(m.Name)] = true
	}
	section := ""
	for _, line := range p.lines {
		key, value, _ := strings.Cut(line, "=")
		switch {
		case strings.HasPrefix(line, "["):
			section = line
			sections = append(sections, line)
		case section == "[Workspace]":
			if kept[strings.ToUpper(key)] {
				sections = append(sections, line)
			}
		case section != "":
			sections = append(sections, line)
		case key == "Package":
			b = append(b, line)
		case key == "Document":
			// Keep a document module's type library version.
			name, _, _ := strings.Cut(value, "/")
			for i := range b {
				if b[i] == "Document="+name+"/&H00000000" {
					b[i] = line
				}
			}
		case key == "ExeName32" || key == "VersionCompatible32":
			extra = append(extra, line)
		}
	}
	if p.HelpFile != "" {
		b = append(b, "HelpFile="+quote(p.HelpFile))
	}
	b = append(b, "Name="+quote(p.Name), "HelpContextID="+quote(strconv.Itoa(int(int32(p.HelpContext)))))
	if p.Description != "" {
		b = append(b, "Description="+quote(p.Description))
	}
	if p.lines == nil {
		extra = []string{`VersionCompatible32="393222000"`}
		sections = []string{"[Host Extender Info]", "&H00000001={3832D640-CF90-11CF-8E43-00A0C911005A};VBE;&H00000000"}
	}
	b = append(append(b, extra...), "CMG="+quote(secrets[0]), "DPB="+quote(secrets[1]), "GC="+quote(secrets[2]))
	if len(sections) > 0 {
		b = append(append(b, ""), sections...)
	}
	return strings.Join(b, "\r\n") + "\r\n"
}

// Compound returns the project as a compound file whose root is the project
// root storage ([MS-OVBA] 2.2.1), which is what a vbaProject.bin part holds.
// The project is compiled anew by the application that opens it: no compiled
// code and no signature is written. It fails with [diag.ErrInvalid] for a
// project that was not read in full, for names that cannot be stored and for
// text the code page cannot hold.
func (p *Project) Compound() (*ole.File, error) {
	if err := p.check(); err != nil {
		return nil, err
	}
	for _, s := range []string{p.Name, p.Description, p.HelpFile, p.Constants} {
		if p.src == nil {
			if _, err := p.encode(s); err != nil {
				return nil, err
			}
		}
	}
	out := ole.New()
	if p.src != nil {
		if err := p.copyKept(out); err != nil {
			return nil, err
		}
	}
	streams := map[string][]byte{}
	for _, m := range p.Modules {
		if m.raw != nil && m.Source == m.orig && m.page == p.CodePage {
			streams["VBA/"+m.stream()] = m.raw
			continue
		}
		source, err := p.encode(m.Source)
		if err != nil {
			return nil, err
		}
		streams["VBA/"+m.stream()] = Compress(source)
	}
	dir, err := p.dir()
	if err != nil {
		return nil, err
	}
	streams["VBA/dir"] = Compress(dir)
	// Version 0xFFFF and no cache: nothing compiled is left (2.3.4.1).
	streams["VBA/_VBA_PROJECT"] = []byte{0xCC, 0x61, 0xFF, 0xFF, 0, 0, 0}
	streams["PROJECT"] = codepage.Encode(p.CodePage, p.projectText())
	var names []byte
	for _, m := range p.Modules {
		names = append(append(names, codepage.Encode(p.CodePage, m.Name)...), 0)
		names = append(append(names, wideBytes(m.Name)...), 0, 0)
	}
	streams["PROJECTwm"] = append(names, 0, 0)
	// In a fixed order, so that the same project gives the same file.
	order := []string{"PROJECT", "PROJECTwm", "VBA/_VBA_PROJECT", "VBA/dir"}
	for _, m := range p.Modules {
		order = append(order, "VBA/"+m.stream())
	}
	for _, name := range order {
		if err := out.SetStream(name, streams[name]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// copyKept copies what a rewritten project keeps of the storage it was read
// from: forms of modules that remain, license data and whatever else is there,
// but no module, cache or signature.
func (p *Project) copyKept(out *ole.File) error {
	forms := map[string]string{} // the storage read, to its name now or ""
	for _, name := range p.Designers {
		forms[strings.ToUpper(name)] = ""
	}
	for _, m := range p.Modules {
		from := m.origStream
		if from == "" {
			from = m.stream()
		}
		if _, ok := forms[strings.ToUpper(from)]; ok && m.Kind == Designer {
			forms[strings.ToUpper(from)] = m.stream()
		}
	}
	if err := out.SetStorage("/", p.src.Root().Metadata); err != nil {
		return err
	}
	for e := range p.src.Entries() {
		if e.Path == "/" {
			continue
		}
		first, rest, deeper := strings.Cut(e.Path[1:], "/")
		top, path := strings.ToUpper(first), e.Path
		to, form := forms[top]
		if form {
			if to == "" {
				continue
			}
			path = "/" + to
			if deeper {
				path += "/" + rest
			}
		}
		switch {
		case e.Storage:
			if err := out.SetStorage(path, e.Metadata); err != nil {
				return err
			}
			continue
		case top == "VBA", top == "PROJECT", top == "PROJECTWM", strings.HasPrefix(top, "\x05DIGITALSIGNATURE"):
			continue
		}
		data, err := p.src.ReadFile(e.Path)
		if err != nil {
			return err
		}
		if err := out.SetStream(path, data); err != nil {
			return err
		}
	}
	return nil
}
