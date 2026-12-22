package document

import (
	"crypto"
	"encoding/base64"
	"io"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/officecrypt"
)

// Protection is the restriction on editing that a document asks applications to
// keep (w:documentProtection, ECMA-376 Part 1, 17.15.1.29). It is not
// encryption: anyone can remove it; see package officecrypt for that.
type Protection struct {
	// Edit is what stays allowed: "none" (no restriction), "readOnly",
	// "comments", "trackedChanges" or "forms".
	Edit string
	// Enforced reports that the restriction is switched on.
	Enforced bool
	// Formatting restricts formatting to the styles that are not locked.
	Formatting bool
	// HasPassword reports that switching the restriction off asks for a
	// password; see [Document.CheckProtectionPassword].
	HasPassword bool
}

// WriteProtection is the request to open a document read only
// (w:writeProtection, ECMA-376 Part 1, 17.15.1.93).
type WriteProtection struct {
	// Recommended asks the user whether to open the document read only.
	Recommended bool
	// HasPassword reports that writing asks for a password.
	HasPassword bool
}

// ProtectOptions are the choices that go with a protection.
type ProtectOptions struct {
	// Password, when not empty, is asked for to switch the protection off.
	// Only its first 15 characters count in a Transitional document, as in
	// Word.
	Password string
	// Formatting also restricts formatting to unlocked styles.
	Formatting bool
	// Random supplies the salt of the password; nil is crypto/rand.Reader.
	Random io.Reader
	// Hash and SpinCount choose how the password is hashed; zero values are
	// SHA-512 and 100,000 iterations.
	Hash      crypto.Hash
	SpinCount int
}

func (d *Document) settingsRoot() markup.Node { return d.secondary("settings", "settings") }

func hasHash(n markup.Node) bool {
	_, a := attr(n, "hashValue")
	_, b := attr(n, "hash")
	return a || b
}

func flagAttr(n markup.Node, name string) bool {
	v, ok := attr(n, name)
	return ok && onOff(v)
}

// Protection returns the editing restriction of the document, if it states one.
func (d *Document) Protection() (Protection, bool) {
	n := child(d.settingsRoot(), "documentProtection")
	if n.IsZero() {
		return Protection{}, false
	}
	edit := attrS(n, "edit")
	if edit == "" {
		edit = "none"
	}
	return Protection{Edit: edit, Enforced: flagAttr(n, "enforcement"), Formatting: flagAttr(n, "formatting"), HasPassword: hasHash(n)}, true
}

// Protect restricts editing to what edit names ("readOnly", "comments",
// "trackedChanges", "forms", or "none" with Formatting) and switches the
// restriction on, replacing any there was.
func (d *Document) Protect(edit string, opts ProtectOptions) error {
	switch edit {
	case "readOnly", "comments", "trackedChanges", "forms", "none":
	default:
		return invalid("docx.protection", "no such restriction: "+edit)
	}
	a := []string{"edit", edit, "enforcement", "1"}
	if opts.Formatting {
		a = append(a, "formatting", "1")
	}
	return d.setProtected("documentProtection", a, opts.Password, opts.Random, officecrypt.WithHash(opts.Hash), officecrypt.WithSpinCount(opts.SpinCount))
}

// Unprotect removes the editing restriction.
func (d *Document) Unprotect() error { return d.removeSetting("documentProtection") }

// WriteProtection returns the write protection of the document, if it has one.
func (d *Document) WriteProtection() (WriteProtection, bool) {
	n := child(d.settingsRoot(), "writeProtection")
	if n.IsZero() {
		return WriteProtection{}, false
	}
	return WriteProtection{Recommended: flagAttr(n, "recommended"), HasPassword: hasHash(n)}, true
}

// SetWriteProtection asks applications to open the document read only: by
// recommendation, unless a password is given to write it.
func (d *Document) SetWriteProtection(recommended bool, password string, random io.Reader, opts ...officecrypt.Option) error {
	var a []string
	if recommended {
		a = []string{"recommended", "1"}
	}
	if !recommended && password == "" {
		return d.removeSetting("writeProtection")
	}
	return d.setProtected("writeProtection", a, password, random, opts...)
}

func (d *Document) removeSetting(local string) error {
	if d.related("settings") == nil {
		return nil
	}
	root, err := d.ensurePart("settings", "")
	if err != nil {
		return err
	}
	return removeAll(root, local)
}

// setProtected writes a protection element with the hash of the password, in
// the attributes Word writes for the conformance class of the document.
func (d *Document) setProtected(local string, a []string, password string, random io.Reader, opts ...officecrypt.Option) error {
	if password != "" {
		if random != nil {
			opts = append(opts, officecrypt.WithRandom(random))
		}
		b64 := base64.StdEncoding.EncodeToString
		if d.pkg.Strict() {
			h, err := officecrypt.NewPasswordHash(password, opts...)
			if err != nil {
				return err
			}
			a = append(a, "algorithmName", h.Algorithm, "hashValue", b64(h.Value), "saltValue", b64(h.Salt), "spinCount", itoa(h.SpinCount))
		} else {
			h, err := officecrypt.NewWordPasswordHash(password, opts...)
			if err != nil {
				return err
			}
			sid := 0
			for i := 1; i <= 14 && sid == 0; i++ {
				if officecrypt.HashAlgorithmName(i) == h.Algorithm {
					sid = i
				}
			}
			a = append(a, "cryptProviderType", "rsaAES", "cryptAlgorithmClass", "hash", "cryptAlgorithmType", "typeAny",
				"cryptAlgorithmSid", itoa(sid), "cryptSpinCount", itoa(h.SpinCount), "hash", b64(h.Value), "salt", b64(h.Salt))
		}
	}
	root, err := d.ensurePart("settings", "")
	if err != nil {
		return err
	}
	return replaceChild(root, settingsOrder, local, writer(root).el(local, "", a...))
}

// CheckProtectionPassword reports whether password switches the editing
// restriction off: nil if it does, an error matching [diag.ErrPassword] if not.
func (d *Document) CheckProtectionPassword(password string) error {
	return d.checkPassword("documentProtection", password)
}

// CheckWritePassword is [Document.CheckProtectionPassword] for the write
// protection.
func (d *Document) CheckWritePassword(password string) error {
	return d.checkPassword("writeProtection", password)
}

func (d *Document) checkPassword(local, password string) error {
	n := child(d.settingsRoot(), local)
	if !hasHash(n) {
		return invalid("docx.no-password", "no password is set")
	}
	decode := func(name string) []byte {
		b, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(attrS(n, name)))
		return b
	}
	number := func(name string) int {
		v, _ := intAttr(n, name)
		return v
	}
	lim := officecrypt.WithLimits(d.lim)
	if _, ok := attr(n, "hashValue"); ok {
		h := officecrypt.PasswordHash{Algorithm: attrS(n, "algorithmName"), Salt: decode("saltValue"), Value: decode("hashValue"), SpinCount: number("spinCount")}
		return h.Verify(password, lim)
	}
	h := officecrypt.PasswordHash{Algorithm: officecrypt.HashAlgorithmName(number("cryptAlgorithmSid")), Salt: decode("salt"), Value: decode("hash"), SpinCount: number("cryptSpinCount")}
	return h.VerifyWord(password, lim)
}

// Permission is a stretch of a protected document that some may still edit
// (w:permStart, ECMA-376 Part 1, 17.13.7).
type Permission struct {
	// Group is a group such as "everyone", and User a single user; one of the
	// two is set.
	Group, User string

	story      *Story
	start, end markup.Node
}

// Permissions returns the editing exceptions of the document in order.
func (d *Document) Permissions() ([]*Permission, error) {
	stories, err := d.Stories()
	if err != nil {
		return nil, err
	}
	var out []*Permission
	for _, s := range stories {
		open := map[string]*Permission{}
		for e := range storyElements(s.node) {
			if e.leave {
				continue
			}
			switch wName(e.node) {
			case "permStart":
				p := &Permission{Group: attrS(e.node, "edGrp"), User: attrS(e.node, "ed"), story: s, start: e.node}
				open[attrS(e.node, "id")] = p
				out = append(out, p)
			case "permEnd":
				if p := open[attrS(e.node, "id")]; p != nil {
					p.end = e.node
				}
			}
		}
	}
	return out, nil
}

// Text returns the text the exception covers.
func (p *Permission) Text() string {
	if p.end.IsZero() {
		return ""
	}
	return textBetween(p.story.node, p.start, p.end)
}

// Remove deletes the exception; the content stays.
func (p *Permission) Remove() error {
	if !p.end.IsZero() {
		if err := p.end.Remove(); err != nil {
			return err
		}
	}
	return p.start.Remove()
}

// AddPermission lets a group, such as "everyone", or else a user edit what lies
// between two places.
func (d *Document) AddPermission(from, to Position, group, user string) (*Permission, error) {
	var a []string
	switch {
	case group != "" && user == "":
		switch group {
		case "none", "everyone", "administrators", "contributors", "editors", "owners", "current":
		default:
			return nil, invalid("docx.permission", "no such group: "+group)
		}
		a = []string{"edGrp", group}
	case user != "" && group == "":
		a = []string{"ed", user}
	default:
		return nil, invalid("docx.permission", "an exception names a group or a user")
	}
	id, err := d.maxMarkID()
	if err != nil {
		return nil, err
	}
	start, end, err := addRange(from, to, "permStart", "permEnd", itoa(id+1), a...)
	if err != nil {
		return nil, err
	}
	return &Permission{Group: group, User: user, story: d.storyOf(from.Paragraph), start: start, end: end}, nil
}
