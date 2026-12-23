package officecrypt

// ODFCipher is the algorithm of an encrypted OpenDocument entry.
type ODFCipher uint8

// The ciphers of OpenDocument.
const (
	ODFBlowfishCFB ODFCipher = iota + 1
	ODFAES256CBC
	ODFAES256GCM
)

// WithODFCipher chooses the form an OpenDocument package is encrypted in, by
// the SetPassword of package odf. The default, [ODFAES256GCM], is the current
// one of LibreOffice, with Argon2id. The two older forms derive their key with
// PBKDF2 and are read by older programs: [ODFAES256CBC] with a SHA-256 start
// key and checksum, and [ODFBlowfishCFB] with SHA-1 and 64-bit feedback.
// Neither detects damage beyond the first 1024 bytes.
func WithODFCipher(cipher ODFCipher) Option {
	return option(func(c *config) { c.odfCipher = cipher })
}
