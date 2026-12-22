// Package officecrypt opens and writes password-protected Office files
// ([MS-OFFCRYPTO]).
//
// An encrypted Office Open XML file is a compound file holding the whole
// package: [Open] and [Encrypt] handle it, and [Inspect] says how any Office
// file is encrypted. The binary .xls, .doc and .ppt formats encrypt parts of
// their streams in place: their readers and writers walk the records and use
// [ParseFilePass], [OpenDOC] or [OpenHeader] for the cipher. OpenDocument
// encrypts each entry of its package: see [ODFEntry]. The password hashes of
// write protection are [PasswordHash] and the functions next to it.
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
