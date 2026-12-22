package ole

import (
	"bytes"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/diag"
)

// ObjectStorage is the storage of a compound file that holds one OLE object
// ([MS-OLEDS] 1.3.3), such as a storage of the ObjectPool of a Word file, an
// MBD storage of an Excel file, or the root of the compound file that OOXML
// embeds. It reads the File it came from.
type ObjectStorage struct {
	// Path is the storage's path in the file, and Name its last name, empty
	// for the root.
	Path, Name string
	ClassID    CLSID

	f *File
}

// ObjectStorage returns the storage at path as an object; "/" is the root.
// A path that names no storage is an error matching [diag.ErrInvalid].
func (f *File) ObjectStorage(path string) (ObjectStorage, error) {
	n, stored := f.find(path)
	if n == nil || !n.storage {
		return ObjectStorage{}, diag.NewError(diag.ErrInvalid, "ole.storage-missing", diag.Location{Part: path},
			"there is no such storage")
	}
	o := ObjectStorage{Path: stored, ClassID: n.class, f: f}
	if n != f.root {
		o.Name = n.name
	}
	return o, nil
}

// ObjectStorages returns the storages directly in the storage at parent as
// objects, sorted by name. One with a stream over MaxPartSize, or over
// MaxTotalSize in all, is left out and returned as a defect.
func (f *File) ObjectStorages(parent string) ([]ObjectStorage, []diag.Defect) {
	n, stored := f.find(parent)
	if n == nil {
		return nil, nil
	}
	var out []ObjectStorage
	var defects []diag.Defect
	for _, c := range n.kids {
		if !c.storage {
			continue
		}
		path := strings.TrimSuffix(stored, "/") + "/" + c.name
		if err := f.sized(c, path); err != nil {
			d := err.Defect()
			d.Severity = diag.Dropped
			defects = append(defects, d)
			continue
		}
		out = append(out, ObjectStorage{Path: path, Name: c.name, ClassID: c.class, f: f})
	}
	slices.SortFunc(out, func(a, b ObjectStorage) int { return strings.Compare(a.Name, b.Name) })
	return out, defects
}

// sized checks what a storage holds against the limits for copying it.
func (f *File) sized(n *node, path string) *diag.LimitError {
	var total int64
	for stack := []*node{n}; len(stack) > 0; {
		c := stack[len(stack)-1]
		stack = append(stack[:len(stack)-1], c.kids...)
		if c.storage {
			continue
		}
		if c.size > f.lim.MaxPartSize {
			return &diag.LimitError{Limit: "MaxPartSize", Max: f.lim.MaxPartSize, Location: diag.Location{Part: path}}
		}
		if total += c.size; total > f.lim.MaxTotalSize {
			return &diag.LimitError{Limit: "MaxTotalSize", Max: f.lim.MaxTotalSize, Location: diag.Location{Part: path}}
		}
	}
	return nil
}

// stream reads a stream of the object; one over MaxPartSize reads as absent.
func (o ObjectStorage) stream(name string) ([]byte, bool) {
	if o.f == nil {
		return nil, false
	}
	b, err := o.f.ReadFile(strings.TrimSuffix(o.Path, "/") + "/" + name)
	return b, err == nil
}

// Compound copies the object into a compound file of its own, with the storage
// as its root: the form in which OOXML embeds it. The copy is held in memory
// and does not need the file it came from. A name that a compound file cannot
// hold is an error matching [diag.ErrFormat], and an object over MaxPartSize
// in one stream or MaxTotalSize in all one matching [diag.ErrLimit].
func (o ObjectStorage) Compound() (*File, error) {
	missing := diag.NewError(diag.ErrInvalid, "ole.storage-missing", diag.Location{Part: o.Path},
		"there is no such storage")
	if o.f == nil {
		return nil, missing
	}
	from, _ := o.f.find(o.Path)
	if from == nil || !from.storage {
		return nil, missing
	}
	if err := o.f.sized(from, o.Path); err != nil {
		return nil, err
	}
	out := New(WithLimits(o.f.lim))
	out.root.class, out.root.state, out.root.modified = from.class, from.state, from.modified
	type level struct{ from, to *node }
	for stack := []level{{from, out.root}}; len(stack) > 0; {
		l := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, c := range l.from.kids {
			if !validName(c.name) {
				return nil, diag.NewError(diag.ErrFormat, "ole.storage-name-invalid", diag.Location{Part: c.name},
					"a compound file cannot hold the name")
			}
			n := &node{name: c.name, storage: c.storage, class: c.class, state: c.state, created: c.created,
				modified: c.modified}
			if c.storage {
				stack = append(stack, level{c, n})
			} else {
				data := make([]byte, c.size)
				if got, err := c.content.ReadAt(data, 0); got < len(data) {
					return nil, err
				}
				n.content, n.size = bytes.NewReader(data), c.size
			}
			l.to.add(n)
			out.count++
		}
	}
	return out, nil
}

func mustCLSID(s string) CLSID {
	c, err := ParseCLSID(s)
	if err != nil {
		panic(err)
	}
	return c
}

func badCall(code, msg string) error {
	return diag.NewError(diag.ErrInvalid, code, diag.Location{}, msg)
}

func limitsOf(opts []Option) diag.Limits { return newFile(opts).lim }
