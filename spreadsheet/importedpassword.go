package spreadsheet

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"slices"
)

// PasswordKey is the password of a protected sheet or workbook as another
// format stores it: a digest of the password in UTF-8, without salt.
// SpreadsheetML cannot express it, because it hashes UTF-16.
type PasswordKey struct {
	// Algorithm is "SHA-1" or "SHA-256".
	Algorithm string
	Digest    []byte
}

func (k *PasswordKey) check(password string) bool {
	var sum []byte
	switch k.Algorithm {
	case "SHA-1":
		h := sha1.Sum([]byte(password))
		sum = h[:]
	case "SHA-256":
		h := sha256.Sum256([]byte(password))
		sum = h[:]
	}
	return len(sum) > 0 && subtle.ConstantTimeCompare(sum, k.Digest) == 1
}

func (k *PasswordKey) clone() *PasswordKey {
	if k == nil {
		return nil
	}
	return &PasswordKey{Algorithm: k.Algorithm, Digest: bytes.Clone(k.Digest)}
}

func keep(k PasswordKey) *PasswordKey {
	if !slices.Contains([]string{"SHA-1", "SHA-256"}, k.Algorithm) || len(k.Digest) == 0 {
		return nil
	}
	return k.clone()
}

// SetPasswordKey gives a protected sheet the password a converted file held.
// [Sheet.HasPassword] and [Sheet.CheckPassword] then answer for it, and a
// writer of the other format can store it again. Saving as Excel keeps the
// sheet protected, without a password. [Sheet.Protect] and [Sheet.Unprotect]
// discard the key. Unknown algorithms are ignored.
func (s *Sheet) SetPasswordKey(k PasswordKey) { s.key = keep(k) }

// PasswordKey returns what [Sheet.SetPasswordKey] stored, while the sheet is
// protected and has no password of its own.
func (s *Sheet) PasswordKey() (PasswordKey, bool) {
	if _, on := s.Protection(); !on || s.key == nil || s.ownPassword() {
		return PasswordKey{}, false
	}
	return *s.key.clone(), true
}

// SetPasswordKey is [Sheet.SetPasswordKey] for the protection of the workbook.
func (w *Workbook) SetPasswordKey(k PasswordKey) { w.key = keep(k) }

// PasswordKey is [Sheet.PasswordKey] for the protection of the workbook.
func (w *Workbook) PasswordKey() (PasswordKey, bool) {
	n := w.book.root().Child(nsMain, "workbookProtection")
	if n.IsZero() || w.key == nil || attr(n, "workbookHashValue") != "" || attr(n, "workbookPassword") != "" {
		return PasswordKey{}, false
	}
	return *w.key.clone(), true
}

// SetLegacyPassword gives a protected sheet the 16-bit verifier of older
// Excel files, four hexadecimal digits (ECMA-376 Part 4, 14.7.1), when only
// that is known and not the password itself.
func (s *Sheet) SetLegacyPassword(verifier string) error {
	if err := s.Load(); err != nil {
		return err
	}
	n := s.frame.Root().Child(nsMain, "sheetProtection")
	if n.IsZero() {
		return invalid("xlsx.not-protected", "the sheet is not protected")
	}
	if err := n.SetAttr("", "password", verifier); err != nil {
		return err
	}
	s.changed()
	return nil
}

// SetLegacyPassword is [Sheet.SetLegacyPassword] for the protection of the
// workbook.
func (w *Workbook) SetLegacyPassword(verifier string) error {
	n := w.book.root().Child(nsMain, "workbookProtection")
	if n.IsZero() {
		return invalid("xlsx.not-protected", "the workbook is not protected")
	}
	if err := n.SetAttr("", "workbookPassword", verifier); err != nil {
		return err
	}
	w.book.touch()
	return nil
}
