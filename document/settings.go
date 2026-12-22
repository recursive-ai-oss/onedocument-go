package document

import (
	"iter"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// Settings are the settings of a document that most programs care about
// (w:settings, ECMA-376 Part 1, 17.15). [Document.Protection] and
// [Document.WriteProtection] return the others.
type Settings struct {
	// TrackRevisions asks the application to track the changes users make.
	TrackRevisions bool
	// UpdateFields asks it to update the fields when it opens the document.
	UpdateFields      bool
	EvenAndOddHeaders bool
	MirrorMargins     bool
	AutoHyphenation   bool
	// DefaultTabStop is 720 twips where nothing sets it.
	DefaultTabStop Twips
	// Zoom is the magnification in percent, 100 where nothing sets it.
	Zoom int
	// CompatibilityMode is the version of Word whose layout is followed, such
	// as 15; 0 where nothing states it.
	CompatibilityMode int
}

// SettingsProperties are settings to change; see [Opt].
type SettingsProperties struct {
	TrackRevisions, UpdateFields, EvenAndOddHeaders, MirrorMargins, AutoHyphenation Opt[bool]
	DefaultTabStop                                                                  Opt[Twips]
	Zoom                                                                            Opt[int]
}

// Settings returns the settings of the document.
func (d *Document) Settings() Settings {
	root := d.settingsRoot()
	s := Settings{
		TrackRevisions: onChild(root, "trackRevisions"), UpdateFields: onChild(root, "updateFields"),
		EvenAndOddHeaders: onChild(root, "evenAndOddHeaders"), MirrorMargins: onChild(root, "mirrorMargins"),
		AutoHyphenation: onChild(root, "autoHyphenation"), DefaultTabStop: d.DefaultTabStop(), Zoom: 100,
	}
	if v, ok := intAttr(child(root, "zoom"), "percent"); ok {
		s.Zoom = v
	}
	for c := range kids(child(root, "compat")) {
		if isW(c, "compatSetting") && attrS(c, "name") == "compatibilityMode" {
			s.CompatibilityMode, _ = intAttr(c, "val")
		}
	}
	return s
}

// SetSettings changes every setting that is set in p, creating the settings
// part if needed.
func (d *Document) SetSettings(p SettingsProperties) error {
	root, err := d.ensurePart("settings", "")
	if err != nil {
		return err
	}
	t := writer(root)
	for _, f := range []struct {
		name  string
		value Opt[bool]
	}{{"trackRevisions", p.TrackRevisions}, {"updateFields", p.UpdateFields}, {"evenAndOddHeaders", p.EvenAndOddHeaders},
		{"mirrorMargins", p.MirrorMargins}, {"autoHyphenation", p.AutoHyphenation}} {
		on, ok := f.value.Get()
		if !ok {
			continue
		}
		x := ""
		if on {
			x = t.el(f.name, "")
		}
		if err := replaceChild(root, settingsOrder, f.name, x); err != nil {
			return err
		}
	}
	if v, ok := p.DefaultTabStop.Get(); ok {
		if v <= 0 {
			return invalid("docx.setting", "a tab stop distance is positive")
		}
		if err := replaceChild(root, settingsOrder, "defaultTabStop", t.el("defaultTabStop", "", "val", itoa(int(v)))); err != nil {
			return err
		}
	}
	if v, ok := p.Zoom.Get(); ok {
		if v < 10 || v > 500 {
			return invalid("docx.setting", "a zoom is 10 to 500 percent")
		}
		if err := replaceChild(root, settingsOrder, "zoom", t.el("zoom", "", "percent", itoa(v))); err != nil {
			return err
		}
	}
	return nil
}

// Variables iterates over the document variables, which DOCVARIABLE fields
// show (w:docVars).
func (d *Document) Variables() iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		for c := range kids(child(d.settingsRoot(), "docVars")) {
			if isW(c, "docVar") && !yield(attrS(c, "name"), val(c)) {
				return
			}
		}
	}
}

// SetVariable sets a document variable; an empty value removes it.
func (d *Document) SetVariable(name, value string) error {
	if name == "" {
		return invalid("docx.variable", "a variable needs a name")
	}
	if value == "" && d.related("settings") == nil {
		return nil
	}
	root, err := d.ensurePart("settings", "")
	if err != nil {
		return err
	}
	vars, err := ensure(root, settingsOrder, "docVars")
	if err != nil {
		return err
	}
	var old markup.Node
	for c := range vars.Elements() {
		if isW(c, "docVar") && strings.EqualFold(attrS(c, "name"), name) {
			old = c
		}
	}
	x := writer(root).el("docVar", "", "name", name, "val", value)
	switch {
	case value == "":
		if !old.IsZero() {
			err = old.Remove()
		}
	case old.IsZero():
		_, err = vars.AppendXML(x)
	default:
		_, err = old.ReplaceXML(x)
	}
	if err != nil {
		return err
	}
	return dropEmpty(vars)
}
