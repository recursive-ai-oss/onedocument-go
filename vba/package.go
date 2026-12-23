package vba

import (
	"errors"
	"path"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/ole"
	"recursiveai.org/go/onedocument/opc"
)

// The relationships and content types of a project in a package
// ([MS-OFFMACRO2] 2.2).
const (
	relProject      = "http://schemas.microsoft.com/office/2006/relationships/vbaProject"
	relWordData     = "http://schemas.microsoft.com/office/2006/relationships/wordVbaData"
	typeProject     = "application/vnd.ms-office.vbaProject"
	typeSignature   = "application/vnd.ms-office.vbaProjectSignature"
	signatureSuffix = "/vbaProjectSignature"
)

// mainTypes are the content types of the main part with and without a project.
var mainTypes = []struct {
	with, without         string
	withForm, withoutForm format.Format
}{
	{"application/vnd.ms-word.document.macroEnabled.main+xml", "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml", format.DOCM, format.DOCX},
	{"application/vnd.ms-word.template.macroEnabledTemplate.main+xml", "application/vnd.openxmlformats-officedocument.wordprocessingml.template.main+xml", format.DOTM, format.DOTX},
	{"application/vnd.ms-excel.sheet.macroEnabled.main+xml", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml", format.XLSM, format.XLSX},
	{"application/vnd.ms-excel.template.macroEnabled.main+xml", "application/vnd.openxmlformats-officedocument.spreadsheetml.template.main+xml", format.XLTM, format.XLTX},
	{"application/vnd.ms-powerpoint.presentation.macroEnabled.main+xml", "application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml", format.PPTM, format.PPTX},
	{"application/vnd.ms-powerpoint.template.macroEnabled.main+xml", "application/vnd.openxmlformats-officedocument.presentationml.template.main+xml", format.POTM, format.POTX},
	{"application/vnd.ms-powerpoint.slideshow.macroEnabled.main+xml", "application/vnd.openxmlformats-officedocument.presentationml.slideshow.main+xml", format.PPSM, format.PPSX},
	// Add-ins and binary workbooks have no form without macros.
	{"application/vnd.ms-excel.addin.macroEnabled.main+xml", "", format.XLAM, format.XLAM},
	{"application/vnd.ms-powerpoint.addin.macroEnabled.main+xml", "", format.PPAM, format.PPAM},
	{"application/vnd.ms-excel.sheet.binary.macroEnabled.main", "", format.XLSB, format.XLSB},
}

// packageProject returns the main part, its relationships and the project part
// it names, which is nil when there is none.
func packageProject(pkg *opc.Package) (main *opc.Part, rels *opc.Relationships, part *opc.Part, err error) {
	if main = pkg.MainPart(); main == nil {
		return nil, nil, nil, diag.NewError(diag.ErrFormat, "packaging.no-main-part", diag.Location{}, "the package has no main part")
	}
	if rels, err = main.Relationships(); err != nil {
		return nil, nil, nil, err
	}
	if rel, ok := rels.First(relProject); ok {
		part = rels.Part(rel)
	}
	return main, rels, part, nil
}

// signatureKind tells a signature part by its content type.
func signatureKind(contentType string) (SignatureKind, bool) {
	switch strings.TrimPrefix(contentType, typeSignature) {
	case contentType:
		return 0, false
	case "":
		return LegacySignature, true
	case "Agile":
		return AgileSignature, true
	case "V3":
		return V3Signature, true
	}
	return 0, false
}

// ReadPackage returns the VBA project of an OOXML or XLSB package, such as the
// one [recursiveai.org/go/onedocument/document.Document.Package] returns, or
// nil when it has none. A part that holds no project gives nil and a defect.
func ReadPackage(pkg *opc.Package, opts ...Option) (*Project, []diag.Defect, error) {
	return readPackage(pkg, newConfig(opts).lim)
}

func readPackage(pkg *opc.Package, lim diag.Limits) (*Project, []diag.Defect, error) {
	_, _, part, err := packageProject(pkg)
	if err != nil || part == nil {
		return nil, nil, err
	}
	data, err := part.Data()
	if err != nil {
		return nil, nil, err
	}
	unreadable := []diag.Defect{{Code: "packaging.vba-project", Severity: diag.Dropped,
		Message: "the part is not a compound file with a VBA project", Location: diag.Location{Part: part.Name()}}}
	f, err := ole.OpenBytes(data, ole.WithLimits(lim))
	if errors.Is(err, diag.ErrLimit) {
		return nil, nil, err
	}
	if err != nil {
		return nil, unreadable, nil
	}
	p, err := readProject(f, "", lim)
	if err != nil {
		return nil, nil, err
	}
	if p == nil {
		return nil, unreadable, nil
	}
	p.defects = append(f.Defects(), p.defects...)
	rels, err := part.Relationships()
	if err != nil {
		return nil, nil, err
	}
	for rel := range rels.All() {
		if target := rels.Part(rel); target != nil {
			if kind, ok := signatureKind(target.ContentType()); ok {
				p.addSignature(kind)
			}
		}
	}
	return p, p.Defects(), nil
}

// SetPackage writes p as the project of an OOXML or XLSB package, in place of
// the one there or as a new one, and removes the signature of the old one. A
// main part of a kind without macros becomes the macro-enabled kind, so the
// file needs the matching extension. See [Project.Compound] for what is
// written and what fails. Call it on a package no document is editing.
func SetPackage(pkg *opc.Package, p *Project) (*diag.LossReport, error) {
	report := &diag.LossReport{}
	main, rels, part, err := packageProject(pkg)
	if err != nil {
		return nil, err
	}
	f, err := p.Compound()
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	if _, err := f.WriteTo(&b); err != nil {
		return nil, err
	}
	if part == nil {
		folder := path.Dir(main.Name())
		name := path.Join(folder, "vbaProject.bin")
		for i := 1; pkg.Part(name) != nil; i++ {
			name = path.Join(folder, "vbaProject"+strconv.Itoa(i)+".bin")
		}
		if part, err = pkg.Add(name, typeProject, []byte(b.String())); err != nil {
			return nil, err
		}
		rels.Add(relProject, part)
	} else {
		part.SetData([]byte(b.String()))
		removed, err := removeSignatures(pkg, part)
		if err != nil {
			return nil, err
		}
		if removed {
			signatureLost(report)
		}
	}
	for _, t := range mainTypes {
		if t.without != "" && main.ContentType() == t.without {
			return report, main.SetContentType(t.with)
		}
	}
	return report, nil
}

func removeSignatures(pkg *opc.Package, project *opc.Part) (removed bool, err error) {
	rels, err := project.Relationships()
	if err != nil {
		return false, err
	}
	for _, rel := range slices.Collect(rels.All()) {
		target := rels.Part(rel)
		if !strings.Contains(rel.Type, signatureSuffix) {
			if target == nil {
				continue
			}
			if _, ok := signatureKind(target.ContentType()); !ok {
				continue
			}
		}
		if target != nil {
			pkg.Remove(target.Name())
		}
		rels.Remove(rel.ID)
		removed = true
	}
	return removed, nil
}

// RemoveFromPackage takes the VBA project out of an OOXML or XLSB package,
// with its signatures and Word's data about its macros, and gives the main part
// the content type of the format without macros. Add-ins and binary workbooks
// have no such format: they keep their type, and the report says so. Nothing
// else in the package changes. Call it on a package no document is editing.
func RemoveFromPackage(pkg *opc.Package, opts ...Option) (*Report, error) {
	lim := newConfig(opts).lim
	main, rels, part, err := packageProject(pkg)
	if err != nil {
		return nil, err
	}
	report := &Report{HadProject: part != nil}
	target := ""
	for _, t := range mainTypes {
		switch main.ContentType() {
		case t.with:
			report.Source, report.Output, target = t.withForm, t.withoutForm, t.without
		case t.without:
			report.Source, report.Output = t.withoutForm, t.withoutForm
		}
	}
	if part == nil {
		report.Output = report.Source
		return report, nil
	}
	// What can still be read is reported; a project too large to read is
	// removed all the same.
	if p, _, err := readPackage(pkg, lim); err == nil && p != nil {
		report.describe(p)
	}
	if _, err := removeSignatures(pkg, part); err != nil {
		return nil, err
	}
	projectRels, err := part.Relationships()
	if err != nil {
		return nil, err
	}
	for _, from := range []*opc.Relationships{projectRels, rels} {
		for _, rel := range slices.Collect(from.All()) {
			if rel.Type != relWordData && rel.Type != relProject {
				continue
			}
			if t := from.Part(rel); t != nil {
				pkg.Remove(t.Name())
			}
			from.Remove(rel.ID)
		}
	}
	for _, q := range slices.Collect(pkg.Parts()) {
		if q.ContentType() == typeProject {
			pkg.Remove(q.Name())
		}
	}
	pkg.RemoveDefaultContentType("bin")
	if target != "" {
		if err := main.SetContentType(target); err != nil {
			return nil, err
		}
	} else {
		report.leave("vba.no-macro-free-type", "there is no form of this format without macros; the file keeps its type")
	}
	return report, nil
}

// signatureLost records that writing a project took its signatures with it.
func signatureLost(report *diag.LossReport) {
	report.Add("vba.signature", diag.Omitted, diag.Location{},
		"the signatures of the project no longer hold and were removed; sign the project again")
}
