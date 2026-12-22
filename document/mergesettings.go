package document

import (
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// MailMergeSettings is the mail merge a main document is set up for (w:mailMerge,
// ECMA-376 Part 1, 17.14). The library keeps it and never opens the data
// source it names.
type MailMergeSettings struct {
	// Type is the kind of main document: "formLetters", the default,
	// "mailingLabels", "envelopes", "catalog" (a directory), "email" or
	// "fax".
	Type string
	// DataType is the kind of data source: "textFile", the default,
	// "database", "spreadsheet", "query", "odbc" or "native".
	DataType             string
	ConnectString, Query string
	// DataSource and HeaderSource are the addresses of the file holding the
	// records and of the one holding the field names, "" for none.
	DataSource, HeaderSource string
	// KeepBlankLines keeps the paragraphs that merge fields leave empty.
	KeepBlankLines bool
	// Destination is "newDocument", "printer", "email" or "fax", or "" when
	// not said.
	Destination string
	// AddressField names the field that holds e-mail addresses or fax
	// numbers, and Subject is the subject of the messages.
	AddressField, Subject string
	// AsAttachment sends the document attached to a message, not as its text.
	AsAttachment bool
	// ViewMergedData shows a record in place of the field names.
	ViewMergedData bool
	// ActiveRecord is the record shown, counting from 1; 0 when not said.
	ActiveRecord int
}

var mailMergeOrder = order("mainDocumentType linkToQuery dataType connectString query dataSource headerSource " +
	"doNotSuppressBlankLines destination addressFieldName mailSubject mailAsAttachment viewMergedData activeRecord checkErrors odso")

const (
	relMergeSource = relBase + "mailMergeSource"
	relMergeHeader = relBase + "mailMergeHeaderSource"
)

// MailMergeSettings returns the mail merge the document is set up for, and
// false when it is not a main document.
func (d *Document) MailMergeSettings() (MailMergeSettings, bool) {
	m := child(d.settingsRoot(), "mailMerge")
	if m.IsZero() {
		return MailMergeSettings{}, false
	}
	get := func(name string) string {
		v, _ := childVal(m, name)
		return v
	}
	s := MailMergeSettings{
		Type: get("mainDocumentType"), DataType: get("dataType"), ConnectString: get("connectString"), Query: get("query"),
		KeepBlankLines: onChild(m, "doNotSuppressBlankLines"), Destination: get("destination"),
		AddressField: get("addressFieldName"), Subject: get("mailSubject"), AsAttachment: onChild(m, "mailAsAttachment"),
		ViewMergedData: onChild(m, "viewMergedData"),
	}
	s.ActiveRecord, _ = childInt(m, "activeRecord")
	if part := d.related("settings"); part != nil {
		if rels, err := part.Relationships(); err == nil {
			for name, to := range map[string]*string{"dataSource": &s.DataSource, "headerSource": &s.HeaderSource} {
				id, _ := child(m, name).Attr(nsR, "id")
				if r, ok := rels.ByID(id); ok {
					*to = r.Target
				}
			}
		}
	}
	return s, true
}

// SetMailMergeSettings makes the document a mail merge main document set up as
// s says, creating the settings part if needed. What the document's mail merge
// settings hold that s does not state, such as the column mapping, is kept.
func (d *Document) SetMailMergeSettings(s MailMergeSettings) error {
	if s.Type == "" {
		s.Type = "formLetters"
	}
	if s.DataType == "" {
		s.DataType = "textFile"
	}
	for _, c := range []struct{ value, allowed string }{
		{s.Type, "formLetters mailingLabels envelopes catalog email fax"},
		{s.DataType, "textFile database spreadsheet query odbc native"},
		{s.Destination, "newDocument printer email fax"},
	} {
		if c.value != "" && !strings.Contains(" "+c.allowed+" ", " "+c.value+" ") {
			return invalid("docx.mail-merge", c.value+" is none of "+c.allowed)
		}
	}
	if s.ActiveRecord < 0 {
		return invalid("docx.mail-merge", "records are counted from 1")
	}
	root, err := d.ensurePart("settings", "")
	if err != nil {
		return err
	}
	m, err := ensure(root, settingsOrder, "mailMerge")
	if err != nil {
		return err
	}
	t := writer(root)
	set := func(name, value string) {
		x := ""
		if value != "" {
			x = t.el(name, "", "val", value)
		}
		if err == nil {
			err = replaceChild(m, mailMergeOrder, name, x)
		}
	}
	flag := func(name string, on bool) {
		x := ""
		if on {
			x = t.el(name, "")
		}
		if err == nil {
			err = replaceChild(m, mailMergeOrder, name, x)
		}
	}
	set("mainDocumentType", s.Type)
	set("dataType", s.DataType)
	set("connectString", s.ConnectString)
	set("query", s.Query)
	flag("doNotSuppressBlankLines", s.KeepBlankLines)
	set("destination", s.Destination)
	set("addressFieldName", s.AddressField)
	set("mailSubject", s.Subject)
	flag("mailAsAttachment", s.AsAttachment)
	flag("viewMergedData", s.ViewMergedData)
	active := ""
	if s.ActiveRecord > 0 {
		active = itoa(s.ActiveRecord)
	}
	set("activeRecord", active)
	if err != nil {
		return err
	}
	part := d.related("settings")
	if err := setSource(part, m, "dataSource", relMergeSource, s.DataSource); err != nil {
		return err
	}
	return setSource(part, m, "headerSource", relMergeHeader, s.HeaderSource)
}

// setSource points an element of the mail merge settings at an address, or
// removes it.
func setSource(part *opc.Part, m markup.Node, name, typ, target string) error {
	rels, err := part.Relationships()
	if err != nil {
		return err
	}
	if id, ok := m.Child(nsW, name).Attr(nsR, "id"); ok {
		if r, found := rels.ByID(id); found && r.Target == target {
			return nil
		}
		rels.Remove(id)
	}
	if target == "" {
		return removeAll(m, name)
	}
	t := writer(m)
	r := rels.AddExternal(typ, target)
	return replaceChild(m, mailMergeOrder, name, "<"+t.p+":"+name+` xmlns:r="`+nsR+`" r:id="`+r.ID+`"/>`)
}

// RemoveMailMergeSettings makes the document an ordinary one again: its mail
// merge settings and the references to the data source go. The fields stay.
func (d *Document) RemoveMailMergeSettings() error {
	if child(d.settingsRoot(), "mailMerge").IsZero() {
		return nil
	}
	if part := d.related("settings"); part != nil {
		rels, err := part.Relationships()
		if err != nil {
			return err
		}
		var ids []string
		for r := range rels.All() {
			if r.Type == relMergeSource || r.Type == relMergeHeader {
				ids = append(ids, r.ID)
			}
		}
		for _, id := range ids {
			rels.Remove(id)
		}
	}
	return d.removeSetting("mailMerge")
}
