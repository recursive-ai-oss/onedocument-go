// Package officecrypt opens and writes password-protected Office files
// ([MS-OFFCRYPTO]).
//
// The document packages decrypt and encrypt by themselves (WithPassword,
// WithEncryption). To treat a package as bytes:
//
//	plain, err := os.ReadFile("report.docx")
//	if err != nil {
//		return err
//	}
//	sealed, err := officecrypt.EncryptBytes(plain, "correct horse")
//	if err != nil {
//		return err
//	}
//	opened, err := officecrypt.DecryptBytes(sealed, "correct horse")
//	if err != nil {
//		return err
//	}
//	fmt.Println(bytes.Equal(plain, opened))
//
// An encrypted Office Open XML file is a compound file holding the whole
// package: [Open] and [Encrypt] handle it, and [Inspect] says how any Office
// file is encrypted. The binary .xls, .doc and .ppt formats encrypt parts of
// their streams in place: [DecryptBinary] and [EncryptXLS] handle those, and
// the readers and writers of the formats do so with the password given to
// them. OpenDocument encrypts each entry of its package: package odf does
// that. The password hashes of write protection are [PasswordHash] and the
// functions next to it.
//
// What the schemes do not protect:
//   - Only agile encryption detects changed ciphertext, and it does not
//     authenticate its own description, so it finds damage rather than
//     forgery.
//   - Standard encryption uses AES in ECB mode, which shows where the
//     plaintext repeats.
//   - RC4 with 40-bit keys can be broken by searching all keys, XOR
//     obfuscation by looking at it. Both, and RC4 CryptoAPI, leave record
//     structure and some streams readable.
//   - Write protection is not encryption.
//
// Nothing here can open certificate-only, extensible or rights-managed files.
package officecrypt
