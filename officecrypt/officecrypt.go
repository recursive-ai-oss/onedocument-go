package officecrypt

import (
	"context"
	"crypto"
	"crypto/rand"
	"io"
	"strconv"

	"recursiveai.org/go/onedocument/diag"
)

// The passwords Office uses by itself for files that are encrypted only to
// stop them being edited. [Open] and the binary constructors try the one that
// applies when they are given no password.
const (
	// DefaultPassword is used by spreadsheets ([MS-OFFCRYPTO] 2.4.2.2).
	DefaultPassword = "VelvetSweatshop"
	// DefaultPresentationPassword is used by binary presentations
	// ([MS-OFFCRYPTO] 2.4.2.3).
	DefaultPresentationPassword = "/01Hannes Ruescher/01"
)

// maxPassword is the longest password the formats allow, in UTF-16 code units.
const maxPassword = 255

// Scheme is a way a file is encrypted.
type Scheme uint8

// The schemes. [Agile], [Standard] and [Extensible] wrap a whole Office Open
// XML package in a compound file; [RC4], [CryptoAPI] and [XOR] encrypt parts of
// the streams of a binary file in place.
const (
	// Unencrypted is a file that is not encrypted.
	Unencrypted Scheme = iota
	// Agile is the scheme Office 2010 and later write.
	Agile
	// Standard is the AES scheme of Office 2007.
	Standard
	// Extensible is encryption by a third-party module. It cannot be opened.
	Extensible
	// RC4 is the 40-bit RC4 of Office 97 to 2003.
	RC4
	// CryptoAPI is RC4 with SHA-1 and keys of 40 to 128 bits.
	CryptoAPI
	// XOR is XOR obfuscation.
	XOR
	// RightsManaged is information rights management, which needs a rights
	// server. It cannot be opened.
	RightsManaged
)

var schemeNames = [...]string{"none", "agile", "standard", "extensible", "rc4", "rc4-cryptoapi", "xor", "rights-managed"}

// String returns a short lower-case name such as "agile".
func (s Scheme) String() string {
	if int(s) < len(schemeNames) {
		return schemeNames[s]
	}
	return "scheme(" + strconv.Itoa(int(s)) + ")"
}

// Info says how a file is encrypted. Fields that a scheme does not declare are
// zero.
type Info struct {
	Scheme Scheme
	// Major and Minor are the version the encryption information states, such
	// as 4.4 for agile encryption; zero for XOR obfuscation.
	Major, Minor uint16
	// Cipher is "AES", "3DES", "DES", "RC4" or "XOR".
	Cipher string
	// KeyBits is the key length the file declares.
	KeyBits int
	// Hash is the hash of the key derivation, or zero.
	Hash crypto.Hash
	// Chaining is "CBC", "CFB" or "ECB" for block ciphers.
	Chaining string
	// SpinCount is the number of password hash iterations.
	SpinCount int
	// Integrity reports that the file carries a check that detects changed
	// ciphertext. Only agile encryption has one.
	Integrity bool
	// PropertiesEncrypted reports a binary file whose document properties are
	// encrypted too.
	PropertiesEncrypted bool
	// Provider is the address of the module an extensible file needs.
	Provider string
}

type config struct {
	lim        diag.Limits
	random     io.Reader
	scheme     Scheme
	keyBits    int
	hash       crypto.Hash
	spin       int
	damage     *diag.Log
	allow      bool
	properties bool
	odfCipher  ODFCipher
}

// Option changes how a function of this package works. Each option says which
// functions heed it; the others ignore it.
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

func newConfig(opts []Option) config {
	c := config{random: rand.Reader}
	for _, o := range opts {
		o.apply(&c)
	}
	c.lim = c.lim.WithDefaults()
	return c
}

// WithLimits sets the limits on untrusted input. The ones that apply here are
// MaxTotalSize (the decrypted package), MaxPartSize, MaxParts, MaxSpinCount
// MaxKDFPasses, MaxKDFMemory and MaxKDFWork, besides those of XML.
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// WithRandom takes salts and keys from r instead of [crypto/rand.Reader], so
// that a test can write the same bytes twice. It is for tests only: output
// made from predictable or repeated randomness protects nothing.
func WithRandom(r io.Reader) Option { return option(func(c *config) { c.random = r }) }

// WithScheme chooses what is written: [Agile] (the default) or [Standard] for
// packages, [CryptoAPI] (the default) or [RC4] for binary files.
func WithScheme(s Scheme) Option { return option(func(c *config) { c.scheme = s }) }

// WithKeyBits sets the key length that is written: 128, 192 or 256 for agile
// (default 256) and standard (default 128) encryption, and 40 to 128 in steps
// of 8 for CryptoAPI (default 128).
func WithKeyBits(n int) Option { return option(func(c *config) { c.keyBits = n }) }

// WithHash sets the hash of agile encryption and of a new [PasswordHash]:
// SHA-1, SHA-256, SHA-384 or SHA-512 (the default).
func WithHash(h crypto.Hash) Option { return option(func(c *config) { c.hash = h }) }

// WithSpinCount sets the password hash iterations of agile encryption and of a
// new [PasswordHash]. The default is 100,000, as Office writes.
func WithSpinCount(n int) Option { return option(func(c *config) { c.spin = n }) }

// WithDamaged lets [Open] return a package whose integrity check fails,
// recording the failure in log as "encryption.integrity-mismatch". It is for
// recovering damaged files: the content may have been changed by anyone.
func WithDamaged(log *diag.Log) Option {
	return option(func(c *config) { c.allow, c.damage = true, log })
}

// withEncryptedProperties makes a new CryptoAPI header say that the document
// properties are encrypted. The caller then has to move them into the stream
// that rc4Cipher.EncryptSummary makes.
func withEncryptedProperties() Option { return option(func(c *config) { c.properties = true }) }

func errf(category error, code, message string) error {
	return diag.NewError(category, "encryption."+code, diag.Location{}, message)
}

// damagedErr is for encryption data that contradicts itself or its container:
// the file is broken, whatever the password.
func damagedErr(message string) error { return errf(diag.ErrFormat, "damaged", message) }

func unsupported(message string) error { return errf(diag.ErrUnsupported, "unsupported", message) }

func invalid(message string) error { return errf(diag.ErrInvalid, "invalid-argument", message) }

func wrongPassword(given string) error {
	if given == "" {
		return errf(diag.ErrPassword, "password-required", "a password is required")
	}
	return errf(diag.ErrPassword, "wrong-password", "the password is incorrect")
}

func (c *config) checkSpin(n int64) error {
	if n > int64(c.lim.MaxSpinCount) {
		return &diag.LimitError{Limit: "MaxSpinCount", Max: int64(c.lim.MaxSpinCount)}
	}
	return nil
}

func (c *config) randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := io.ReadFull(c.random, b)
	return b, err
}

func done(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
		return nil
	}
}
