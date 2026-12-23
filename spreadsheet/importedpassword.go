package spreadsheet

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"slices"

	"recursiveai.org/go/onedocument/internal/bridge"
)

type passwordKey bridge.PasswordKey

func (k *passwordKey) check(password string) bool {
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

// verify is check as an error.
func (k *passwordKey) verify(password string) error {
	if k.check(password) {
		return nil
	}
	return wrongPassword()
}

func (k *passwordKey) clone() *passwordKey {
	if k == nil {
		return nil
	}
	return &passwordKey{Algorithm: k.Algorithm, Digest: bytes.Clone(k.Digest)}
}

func keep(k bridge.PasswordKey) *passwordKey {
	if !slices.Contains([]string{"SHA-1", "SHA-256"}, k.Algorithm) || len(k.Digest) == 0 {
		return nil
	}
	return (*passwordKey)(&k).clone()
}

// passwordKey returns the key another format's reader stored, while the sheet
// is protected and has no password of its own. [Sheet.Protect] and
// [Sheet.Unprotect] discard it; saving as Excel keeps the sheet protected,
// without a password.
func (s *Sheet) passwordKey() (bridge.PasswordKey, bool) {
	if _, on := s.Protection(); !on || s.key == nil || s.ownPassword() {
		return bridge.PasswordKey{}, false
	}
	return bridge.PasswordKey(*s.key.clone()), true
}

func (w *Workbook) passwordKey() (bridge.PasswordKey, bool) {
	n := w.book.root().Child(nsMain, "workbookProtection")
	if n.IsZero() || w.key == nil || attr(n, "workbookHashValue") != "" || attr(n, "workbookPassword") != "" {
		return bridge.PasswordKey{}, false
	}
	return bridge.PasswordKey(*w.key.clone()), true
}

// setLegacyPassword records the verifier of older files on the protection.
func (s *Sheet) setLegacyPassword(verifier string) error {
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

func (w *Workbook) setLegacyPassword(verifier string) error {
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
