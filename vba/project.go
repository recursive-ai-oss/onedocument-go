package vba

import (
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/ole"
)

// SysKind is the platform a project was written for ([MS-OVBA] 2.3.4.2.1.1).
type SysKind uint32

// The platforms.
const (
	Win16 SysKind = iota
	Win32
	Mac
	Win64
)

// String returns "win16", "win32", "mac" or "win64".
func (k SysKind) String() string {
	if k <= Win64 {
		return [...]string{"win16", "win32", "mac", "win64"}[k]
	}
	return "unknown"
}

// ModuleKind says what a module is.
type ModuleKind uint8

// The kinds of module. The zero value is written as Standard.
const (
	Standard ModuleKind = iota + 1 // procedures
	Class                          // a class
	Document                       // the code behind a document, workbook or sheet
	Designer                       // the code behind a form
)

// String returns "standard", "class", "document" or "designer".
func (k ModuleKind) String() string {
	switch k {
	case Class:
		return "class"
	case Document:
		return "document"
	case Designer:
		return "designer"
	}
	return "standard"
}

// Module is one module of a project.
type Module struct {
	// Name is the name code refers to it by.
	Name string
	// StreamName is the name of the stream that stores it; empty means Name.
	StreamName string
	Kind       ModuleKind
	ReadOnly   bool
	Private    bool
	DocString  string
	// HelpContext is the module's topic in the help file.
	HelpContext uint32
	// Source is the text as stored, with its Attribute lines and CR LF line
	// ends.
	Source string
	// TextOffset is the length of the compiled code stored before the source
	// in the file read. It is not written: a written module holds source only.
	TextOffset uint32
	// SourceAvailable reports whether the source could be read from the file.
	// A project holding a module without it, and with an empty Source, cannot
	// be written.
	SourceAvailable bool

	orig       string // Source as read
	raw        []byte // its compressed form, as read
	page       int    // the code page of raw
	origStream string // the stream it was read from
}

func (m *Module) stream() string {
	if m.StreamName != "" {
		return m.StreamName
	}
	return m.Name
}

// ExportName returns the file name the editor would export the module to: the
// name with .bas, .cls or .frm. The name comes from the file: check it before
// using it as a path.
func (m *Module) ExportName() string {
	switch m.Kind {
	case Class, Document:
		return m.Name + ".cls"
	case Designer:
		return m.Name + ".frm"
	}
	return m.Name + ".bas"
}

// Export returns the text of the module as the editor exports it: the source,
// after the class or form heading for the other kinds. A form's controls are
// kept in its designer storage and are not in the text.
func (m *Module) Export() string {
	switch m.Kind {
	case Class, Document:
		return "VERSION 1.0 CLASS\r\nBEGIN\r\n  MultiUse = -1  'True\r\nEND\r\n" + m.Source
	case Designer:
		return "VERSION 5.00\r\nBegin {C62A69F0-16DC-11CE-9E98-00AA00574A4F} " + m.Name + "\r\nEnd\r\n" + m.Source
	}
	return m.Source
}

// ReferenceKind says what a reference points to ([MS-OVBA] 2.3.4.2.2).
type ReferenceKind uint8

// The kinds of reference.
const (
	Registered       ReferenceKind = iota + 1 // an Automation type library
	ProjectReference                          // another project
	Control                                   // a twiddled control type library
	Original                                  // the library a control was made from
)

// String returns "registered", "project", "control" or "original".
func (k ReferenceKind) String() string {
	switch k {
	case Registered:
		return "registered"
	case ProjectReference:
		return "project"
	case Control:
		return "control"
	case Original:
		return "original"
	}
	return "unknown"
}

// Reference is a library or project the code refers to. Nothing it names is
// opened.
type Reference struct {
	Kind ReferenceKind
	Name string
	// Libid identifies the library: of a control the extended one, of an
	// original the one it was made from, of a project the absolute one.
	Libid string
	// RelativeLibid and the version are of a project reference.
	RelativeLibid string
	Major         uint32
	Minor         uint16
	// TwiddledLibid, TypeLib and Cookie are of a control.
	TwiddledLibid string
	TypeLib       [16]byte
	Cookie        uint32
	// Control is the control that follows an original, if it has one.
	Control *Reference
}

// SignatureKind names a form of VBA signature ([MS-OSHARED] 2.3.2).
type SignatureKind uint8

// The kinds of signature.
const (
	LegacySignature SignatureKind = iota + 1
	AgileSignature
	V3Signature
)

// String returns "legacy", "agile" or "v3".
func (k SignatureKind) String() string {
	switch k {
	case LegacySignature:
		return "legacy"
	case AgileSignature:
		return "agile"
	case V3Signature:
		return "v3"
	}
	return "unknown"
}

// Project is a VBA project. Changing it changes no file until it is written
// with [File.SetProject], [SetPackage] or [Project.Compound].
type Project struct {
	Name        string
	Description string
	HelpFile    string
	// Constants are the conditional compilation arguments, such as "A = 1".
	Constants string
	// CodePage encodes the source and the names. Text the page cannot hold
	// makes writing fail.
	CodePage   int
	SysKind    SysKind
	LCID       uint32
	LCIDInvoke uint32
	// CompatVersion is 0 when the project records none.
	CompatVersion uint32
	HelpContext   uint32
	LibFlags      uint32
	VersionMajor  uint32
	VersionMinor  uint16
	References    []Reference
	Modules       []*Module
	Protection    Protection

	// Designers are the names of the form storages of the file read. A form
	// is kept as long as a module has its stream name.
	Designers []string
	// Signatures are the signatures found. They are not verified, and none is
	// written: a signature does not outlive a change to what it signs.
	Signatures []SignatureKind
	// HasPCode reports compiled code stored with the source. It is never
	// decoded, and none is written.
	HasPCode bool
	// MayDisagree reports that the compiled code, which an application runs in
	// preference, may not be what the source shows.
	MayDisagree bool

	id      string // the ProjectCLSID
	lines   []string
	read    Protection // as read, with the text it was read from:
	secrets [3]string
	src     *ole.File // the project storage as read, at its root
	broken  bool      // the module list is incomplete
	defects []diag.Defect
}

// NewProject returns an empty project with the given name, in code page 1252.
func NewProject(name string) *Project {
	return &Project{Name: name, CodePage: 1252, SysKind: Win32, LCID: 0x409, LCIDInvoke: 0x409, VersionMajor: 1}
}

// Defects returns what was wrong with the project as it was read.
func (p *Project) Defects() []diag.Defect { return slices.Clone(p.defects) }

// Module returns the module with the name, compared without regard to case, or
// nil.
func (p *Project) Module(name string) *Module {
	for _, m := range p.Modules {
		if strings.EqualFold(m.Name, name) {
			return m
		}
	}
	return nil
}

// AddModule appends a module. Source that does not begin with its
// "Attribute VB_Name" line is given the attributes of a module of its kind.
func (p *Project) AddModule(name string, kind ModuleKind, source string) *Module {
	if !strings.HasPrefix(source, "Attribute VB_Name") {
		head := "Attribute VB_Name = \"" + name + "\"\r\n"
		if kind == Class {
			head += "Attribute VB_GlobalNameSpace = False\r\nAttribute VB_Creatable = False\r\n" +
				"Attribute VB_PredeclaredId = False\r\nAttribute VB_Exposed = False\r\n"
		}
		source = head + source
	}
	m := &Module{Name: name, Kind: kind, Source: source, SourceAvailable: true}
	p.Modules = append(p.Modules, m)
	return m
}

// RemoveModule takes out the module with the name and reports whether there
// was one.
func (p *Project) RemoveModule(name string) bool {
	n := len(p.Modules)
	p.Modules = slices.DeleteFunc(p.Modules, func(m *Module) bool { return strings.EqualFold(m.Name, name) })
	return len(p.Modules) != n
}

// RenameModule renames a module, its stream and its "Attribute VB_Name" line,
// and reports whether there was one. Code that refers to it is not changed.
func (p *Project) RenameModule(name, to string) bool {
	m := p.Module(name)
	if m == nil {
		return false
	}
	m.Source = strings.Replace(m.Source, "Attribute VB_Name = \""+m.Name+"\"", "Attribute VB_Name = \""+to+"\"", 1)
	m.Name, m.StreamName = to, ""
	return true
}
