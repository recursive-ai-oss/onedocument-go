package spreadsheet

import (
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// ProtectedRange is a part of a protected sheet that stays open to editing
// (ECMA-376 Part 1, 18.3.1.69).
type ProtectedRange struct {
	Name   string
	Ranges []Range
	// HasPassword says that editing the ranges asks for a password; see
	// [Sheet.CheckRangePassword].
	HasPassword bool
}

// ProtectedRanges returns the ranges added by [Sheet.AddProtectedRange] and
// those the file came with, in their order. A reference that cannot be read is
// left out of Ranges.
func (s *Sheet) ProtectedRanges() []ProtectedRange {
	var out []ProtectedRange
	for n := range s.root().Child(nsMain, "protectedRanges").Elements() {
		if !n.Is(nsMain, "protectedRange") {
			continue
		}
		r := ProtectedRange{Name: attr(n, "name"),
			HasPassword: attr(n, "hashValue") != "" || attr(n, "password") != ""}
		for _, ref := range strings.Fields(attr(n, "sqref")) {
			if g, err := ParseRange(ref); err == nil {
				r.Ranges = append(r.Ranges, g)
			}
		}
		out = append(out, r)
	}
	return out
}

func (s *Sheet) protectedRange(name string) markup.Node {
	for n := range s.root().Child(nsMain, "protectedRanges").Elements() {
		if n.Is(nsMain, "protectedRange") && attr(n, "name") == name {
			return n
		}
	}
	return markup.Node{}
}

// RemoveProtectedRange removes the protected range of that name, so its cells
// are protected like the rest of the sheet. It reports whether there was one.
func (s *Sheet) RemoveProtectedRange(name string) bool {
	if !s.ok() {
		return false
	}
	root := s.frame.Root()
	n := s.protectedRange(name)
	if n.IsZero() || n.Remove() != nil {
		return false
	}
	// The list may not be empty.
	if root.Child(nsMain, "protectedRanges").Child(nsMain, "protectedRange").IsZero() {
		removeChild(root, "protectedRanges")
	}
	s.changed()
	return true
}

// CheckRangePassword reports whether password opens the protected range of
// that name: nil if it does or the range has none, an error matching
// [diag.ErrPassword] if not, and one matching [diag.ErrInvalid] when there is
// no such range.
func (s *Sheet) CheckRangePassword(name, password string) error {
	if err := s.Load(); err != nil {
		return err
	}
	n := s.protectedRange(name)
	if n.IsZero() {
		return invalid("xlsx.protected-range", "there is no protected range of that name")
	}
	return verifyPassword(n, "", password, attr(n, "hashValue") != "" || attr(n, "password") != "")
}

func wrongPassword() error {
	return diag.NewError(diag.ErrPassword, "xlsx.wrong-password", diag.Location{}, "the password is not the right one")
}

// verifyPassword checks password against the verifier on n, if it has one.
func verifyPassword(n markup.Node, prefix, password string, protected bool) error {
	if !protected {
		return nil
	}
	ok, err := checkPassword(n, prefix, password)
	if err == nil && !ok {
		err = wrongPassword()
	}
	return err
}

// keepRevisionsPassword copies the password of change tracking from the
// workbook's protection to the element that is to replace it.
func (w *Workbook) keepRevisionsPassword(e *elem) {
	n := w.book.root().Child(nsMain, "workbookProtection")
	for _, name := range []string{"revisionsPassword", "revisionsAlgorithmName", "revisionsHashValue",
		"revisionsSaltValue", "revisionsSpinCount"} {
		if v, ok := n.Attr("", name); ok {
			e.set(name, v)
		}
	}
}

// CheckRevisionsPassword reports whether password turns off the protection of
// change tracking: nil if it does or there is no password, and an error
// matching [diag.ErrPassword] if not.
func (w *Workbook) CheckRevisionsPassword(password string) error {
	n := w.book.root().Child(nsMain, "workbookProtection")
	return verifyPassword(n, "revisions", password,
		attr(n, "revisionsHashValue") != "" || attr(n, "revisionsPassword") != "")
}

// FileSharing is the write reservation of a workbook (ECMA-376 Part 1,
// 18.2.12).
type FileSharing struct {
	// ReadOnlyRecommended asks whoever opens the file to open it read only.
	ReadOnlyRecommended bool
	// UserName is who reserved the file.
	UserName string
	// HasPassword says that writing to the file asks for a password; see
	// [Workbook.CheckFileSharingPassword].
	HasPassword bool
}

// FileSharing returns the write reservation, and whether there is one.
func (w *Workbook) FileSharing() (FileSharing, bool) {
	n := w.book.root().Child(nsMain, "fileSharing")
	if n.IsZero() {
		return FileSharing{}, false
	}
	return FileSharing{ReadOnlyRecommended: attrBool(n, "readOnlyRecommended", false), UserName: attr(n, "userName"),
		HasPassword: attr(n, "hashValue") != "" || attr(n, "reservationPassword") != ""}, true
}

// CheckFileSharingPassword reports whether password is the one writing asks
// for: nil if it is or none is asked for, and an error matching
// [diag.ErrPassword] if not.
func (w *Workbook) CheckFileSharingPassword(password string) error {
	n := w.book.root().Child(nsMain, "fileSharing")
	switch {
	case attr(n, "hashValue") != "":
		return verifyPassword(n, "", password, true)
	case attr(n, "reservationPassword") != "":
		return verifyPassword(n, "reservation", password, true)
	}
	return nil
}

// RemoveFileSharing removes the write reservation; no password is needed.
func (w *Workbook) RemoveFileSharing() {
	if removeChild(w.book.root(), "fileSharing") {
		w.book.touch()
	}
}
