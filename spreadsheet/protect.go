package spreadsheet

import (
	"encoding/base64"
	"strings"

	"recursiveai.org/go/onedocument/officecrypt"
)

// protectionHash writes the hash of a password: the fixed one of this package,
// or what the options ask for.
func protectionHash(e *elem, prefix, password, what string, opts []officecrypt.Option) error {
	if len(opts) == 0 {
		hashAttrs(e, prefix, password, what)
		return nil
	}
	h, err := officecrypt.NewPasswordHash(password, opts...)
	if err != nil {
		return err
	}
	e.set(attrName(prefix, "algorithmName"), h.Algorithm)
	e.set(attrName(prefix, "hashValue"), base64.StdEncoding.EncodeToString(h.Value))
	e.set(attrName(prefix, "saltValue"), base64.StdEncoding.EncodeToString(h.Salt))
	e.num(attrName(prefix, "spinCount"), h.SpinCount)
	return nil
}

// AddProtectedRange adds ranges that a user who knows the password may edit on
// the protected sheet; without a password anyone may. A range of the same name
// is replaced (ECMA-376 Part 1, 18.3.1.69).
func (s *Sheet) AddProtectedRange(name string, ranges []Range, password string, opts ...officecrypt.Option) error {
	if s == nil {
		return noSheet()
	}
	if name == "" || len(ranges) == 0 {
		return invalid("xlsx.protected-range", "a protected range needs a name and cells")
	}
	if err := s.Load(); err != nil {
		return err
	}
	e := el("protectedRange")
	if password != "" {
		if err := protectionHash(e, "", password, s.name+"!"+name, opts); err != nil {
			return err
		}
	}
	refs := make([]string, len(ranges))
	for i, g := range ranges {
		refs[i] = g.String()
	}
	e.set("sqref", strings.Join(refs, " "))
	e.set("name", name)
	list, err := ensure(s.frame.Root(), worksheetOrder, "protectedRanges")
	if err != nil {
		return err
	}
	for c := range list.Elements() {
		if attr(c, "name") == name {
			if err := c.Remove(); err != nil {
				return err
			}
			break
		}
	}
	if _, err := appendElem(list, e); err != nil {
		return err
	}
	s.changed()
	return nil
}

// Protect locks the structure and the windows of the workbook as p says,
// with a password if it is not "", replacing any protection there was.
// p.HasPassword and p.HasRevisionsPassword are ignored; a revisions password
// the workbook has stays. This does not encrypt. Passwords are hashed as by
// [Sheet.Protect].
func (w *Workbook) Protect(password string, p WorkbookProtection, opts ...officecrypt.Option) error {
	w.key = nil
	e := el("workbookProtection")
	if password != "" {
		if err := protectionHash(e, "workbook", password, "", opts); err != nil {
			return err
		}
	}
	w.keepRevisionsPassword(e)
	if p.LockRevision {
		e.set("lockRevision", "1")
	}
	if p.LockStructure {
		e.set("lockStructure", "1")
	}
	if p.LockWindows {
		e.set("lockWindows", "1")
	}
	if _, err := replaceChild(w.book.root(), workbookOrder, e); err != nil {
		return err
	}
	w.book.touch()
	return nil
}

// SetFileSharing sets the write reservation of the workbook: whether opening it
// read only is recommended, who reserved it, and the password that writing asks
// for (ECMA-376 Part 1, 18.2.12).
func (w *Workbook) SetFileSharing(recommended bool, user, password string, opts ...officecrypt.Option) error {
	e := el("fileSharing")
	if recommended {
		e.set("readOnlyRecommended", "1")
	}
	if user != "" {
		e.set("userName", user)
	}
	if password != "" {
		if err := protectionHash(e, "", password, "fileSharing", opts); err != nil {
			return err
		}
	}
	if _, err := replaceChild(w.book.root(), workbookOrder, e); err != nil {
		return err
	}
	w.book.touch()
	return nil
}
