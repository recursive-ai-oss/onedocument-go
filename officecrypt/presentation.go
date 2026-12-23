package officecrypt

import (
	"maps"
	"slices"

	"recursiveai.org/go/onedocument/internal/cfbio"
)

// The records of a presentation that lead to its encrypted objects ([MS-PPT]
// 2.3).
const (
	recUserEdit         = 0x0FF5
	recPersistDirectory = 0x1772
	recCryptSession     = 0x2F14
)

// persisted is where the objects of a presentation are, over all its edits.
type persisted struct {
	// objects maps the offset of every persist object, superseded ones
	// included, to its identifier.
	objects map[uint32]uint32
	// session is the header of the encryption, which is not encrypted itself,
	// and sessionAt where its record starts.
	session   []byte
	sessionAt uint32
}

// record returns the data of the record at off, which has to be of the given
// type.
func pptRecord(b []byte, off uint32, kind uint16) ([]byte, error) {
	if int64(off)+8 > int64(len(b)) || le.Uint16(b[off+2:]) != kind {
		return nil, damagedErr("a record of the presentation is missing")
	}
	n := int64(le.Uint32(b[off+4:]))
	if n > int64(len(b))-int64(off)-8 {
		return nil, damagedErr("a record of the presentation is truncated")
	}
	return b[off+8 : int64(off)+8+n], nil
}

// persistObjects follows the chain of edits from the newest one, which the
// Current User stream points to ([MS-PPT] 2.1.2). maxObjects bounds the
// runs and entries of all the persist directories together.
func persistObjects(user, doc []byte, maxObjects int) (*persisted, error) {
	// CurrentUserAtom: the record header, size, headerToken and the offset.
	if len(user) < 20 || le.Uint32(user[12:]) != encryptedPresent {
		return nil, ErrNotEncrypted
	}
	p := &persisted{objects: map[uint32]uint32{}}
	var sessionID uint32
	current := map[uint32]uint32{} // identifier to its newest offset
	entries := 0
	for at, first := le.Uint32(user[16:]), true; ; first = false {
		edit, err := pptRecord(doc, at, recUserEdit)
		if err != nil {
			return nil, err
		}
		if len(edit) < 28 {
			return nil, damagedErr("a user edit is truncated")
		}
		if first {
			if len(edit) < 32 {
				return nil, damagedErr("the user edit names no encryption")
			}
			sessionID = le.Uint32(edit[28:])
		}
		dir, err := pptRecord(doc, le.Uint32(edit[12:]), recPersistDirectory)
		if err != nil {
			return nil, err
		}
		for len(dir) >= 4 {
			id, n := le.Uint32(dir)&0xFFFFF, int(le.Uint32(dir)>>20)
			dir = dir[4:]
			if n > len(dir)/4 {
				return nil, damagedErr("a persist directory is truncated")
			}
			// A run of no entries counts too: edits can share one directory.
			if entries += n + 1; entries > maxObjects {
				return nil, damagedErr("the persist directories have too many entries")
			}
			for i := range n {
				off, id := le.Uint32(dir[4*i:]), id+uint32(i)
				if _, ok := current[id]; !ok {
					current[id] = off
				}
				if _, ok := p.objects[off]; !ok {
					p.objects[off] = id
				}
			}
			dir = dir[4*n:]
		}
		previous := le.Uint32(edit[8:])
		if previous == 0 {
			break
		}
		// Edits are appended, so the chain goes backwards and ends.
		if previous >= at {
			return nil, damagedErr("the chain of user edits loops")
		}
		at = previous
	}
	at, ok := current[sessionID]
	if !ok {
		return nil, damagedErr("the encryption session is missing")
	}
	session, err := pptRecord(doc, at, recCryptSession)
	if err != nil {
		return nil, err
	}
	p.session, p.sessionAt = session, at
	delete(p.objects, at)
	return p, nil
}

func (b *Binary) presentation(f *cfbio.Reader, password string) error {
	if !has(f, streamUser) {
		return ErrNotEncrypted
	}
	user, err := f.ReadFile(streamUser)
	if err != nil {
		return err
	}
	if len(user) < 16 || le.Uint32(user[12:]) != encryptedPresent {
		return ErrNotEncrypted
	}
	doc, err := read(f, streamSlides)
	if err != nil {
		return err
	}
	// An entry takes four bytes of a stream, so a sound one has no more.
	p, err := persistObjects(user, doc, len(doc)/4)
	if err != nil {
		return err
	}
	if password == "" {
		password = DefaultPresentationPassword
	}
	c, err := openHeader(p.session, password)
	if err != nil {
		return err
	}
	if err := p.decrypt(c, doc); err != nil {
		return err
	}
	b.Info, b.Streams[streamSlides] = c.Info(), doc
	if has(f, streamPictures) {
		pictures, err := f.ReadFile(streamPictures)
		if err != nil {
			return err
		}
		if err := decryptPictures(c, pictures); err != nil {
			return err
		}
		b.Streams[streamPictures] = pictures
	}
	return b.summary(f, c, summarySlides)
}

// decrypt decrypts each persist object in place: its record header and data
// together, under its own identifier ([MS-PPT] 2.3.7).
func (p *persisted) decrypt(c *rc4Cipher, doc []byte) error {
	end := int64(0) // of the object before, so that no byte is decrypted twice
	for _, off := range slices.Sorted(maps.Keys(p.objects)) {
		if int64(off) < end || int64(off)+8 > int64(len(doc)) {
			return damagedErr("persist objects overlap or leave the stream")
		}
		var head [8]byte
		copy(head[:], doc[off:])
		c.CryptPersist(p.objects[off], head[:])
		n := int64(le.Uint32(head[4:]))
		if n > int64(len(doc))-int64(off)-8 {
			return damagedErr("a persist object is truncated")
		}
		end = int64(off) + 8 + n
		c.CryptPersist(p.objects[off], doc[off:end])
	}
	return nil
}

// decryptPictures decrypts the pictures of a presentation. Every field of a
// picture record is encrypted by itself ([MS-PPT] 2.3.7, [MS-ODRAW] 2.2.23 to
// 2.2.31).
func decryptPictures(c *rc4Cipher, b []byte) error {
	for len(b) >= 8 {
		field := func(n int) []byte {
			n = min(n, len(b))
			f := b[:n]
			c.CryptPicture(f)
			b = b[n:]
			return f
		}
		head := field(8)
		instance, kind := le.Uint16(head)>>4, le.Uint16(head[2:])
		n := int64(le.Uint32(head[4:]))
		if n > int64(len(b)) {
			return damagedErr("a picture is truncated")
		}
		rest := int(n)
		take := func(size int) {
			size = min(size, rest)
			field(size)
			rest -= size
		}
		switch kind {
		case 0xF01A, 0xF01B, 0xF01C, 0xF01D, 0xF01E, 0xF01F, 0xF029, 0xF02A:
			take(16) // rgbUid1
			if instance&1 == 1 {
				take(16) // rgbUid2
			}
			if kind <= 0xF01C {
				take(34) // metafileHeader
			} else {
				take(1) // tag
			}
		}
		take(rest)
	}
	return nil
}
