// Package officeart reads the drawing layer that the binary Word, Excel and
// PowerPoint formats share ([MS-ODRAW]): its records, the shapes of a drawing
// with their properties, and the pictures of the picture store.
//
// Reading the records of a drawing stream:
//
//	records, defects, err := officeart.Parse(nil)
//	if err != nil {
//		return err
//	}
//	fmt.Println(len(records), len(defects))
//
// It reads at the level of the records: what a host format keeps in a shape's
// client records is returned as bytes. The readers of those formats, such as
// [recursiveai.org/go/onedocument/pptbin], turn drawings into their documents;
// use this package to look at the drawing layer itself.
//
// Input is untrusted: [Limits] bound what is read, and damage is read around
// and returned as defects.
package officeart

import (
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/officeart"
)

// Limits bound what is read. A field of 0 or less takes its default.
type Limits struct {
	// Depth bounds containers within containers. Default 128.
	Depth int
	// Records bounds the records of one call. Default 1,048,576.
	Records int
	// RecordSize bounds the data of one record, and what a compressed picture
	// expands to. Default 256 MiB.
	RecordSize int64
}

// Option configures the functions of this package.
type Option interface{ apply(*Limits) }

type option func(*Limits)

func (o option) apply(l *Limits) { o(l) }

// WithLimits replaces the default limits.
func WithLimits(l Limits) Option { return option(func(to *Limits) { *to = l }) }

// Record is one record: a header of eight bytes and its data (2.2.1).
type Record struct {
	Type, Instance int
	// Version is 0xF for a container.
	Version int
	// Offset is where the header begins in the bytes parsed.
	Offset int
	// Data is the record's data as it stands, a slice of the bytes parsed.
	Data []byte
	// Children are the records of a container.
	Children []Record
}

// Container reports whether the data holds records.
func (r Record) Container() bool { return r.Version == 0xF }

// reader parses records within the limits and collects what is wrong.
type reader struct {
	lim     Limits
	count   int
	defects []diag.Defect
}

func newReader(opts []Option) *reader {
	var l Limits
	for _, o := range opts {
		o.apply(&l)
	}
	if l.Depth <= 0 {
		l.Depth = 128
	}
	if l.Records <= 0 {
		l.Records = 1 << 20
	}
	if l.RecordSize <= 0 {
		l.RecordSize = 256 << 20
	}
	return &reader{lim: l}
}

const maxDefects = 1000

func (rd *reader) defect(code string, sev diag.Severity, offset int, msg string) {
	if len(rd.defects) < maxDefects {
		rd.defects = append(rd.defects, diag.Defect{Code: code, Severity: sev, Message: msg,
			Location: diag.Location{Offset: int64(offset), HasOffset: true}})
	}
}

// parse reads the records of data and everything they hold. It keeps its own
// list of what is left to read, so that nesting uses no stack.
func (rd *reader) parse(data []byte) ([]Record, error) {
	var out []Record
	type level struct {
		into     *[]Record
		b        []byte
		at, deep int
	}
	work := []level{{&out, data, 0, 0}}
	for len(work) > 0 {
		l := work[len(work)-1]
		work = work[:len(work)-1]
		var list []Record
		for len(l.b) > 0 {
			if len(l.b) < 8 {
				rd.defect("art.record-truncated", diag.Repaired, l.at, "bytes too few for a record header are ignored")
				break
			}
			r, n, whole := officeart.Next(l.b)
			if !whole {
				rd.defect("art.record-overrun", diag.Repaired, l.at, "a record claims more bytes than there are")
			}
			if rd.count++; rd.count > rd.lim.Records {
				return nil, &diag.LimitError{Limit: "Records", Max: int64(rd.lim.Records)}
			}
			if int64(len(r.Data)) > rd.lim.RecordSize {
				return nil, &diag.LimitError{Limit: "RecordSize", Max: rd.lim.RecordSize}
			}
			list = append(list, Record{Type: r.Type, Instance: r.Instance, Version: r.Version, Offset: l.at, Data: r.Data})
			l.b, l.at = l.b[n:], l.at+n
		}
		*l.into = list
		// The list is complete, so pointers into it stay good.
		for i := len(list) - 1; i >= 0; i-- {
			if r := &list[i]; r.Container() && len(r.Data) > 0 {
				if l.deep+1 > rd.lim.Depth {
					return nil, &diag.LimitError{Limit: "Depth", Max: int64(rd.lim.Depth)}
				}
				work = append(work, level{&r.Children, r.Data, r.Offset + 8, l.deep + 1})
			}
		}
	}
	return out, nil
}

// Parse reads the records that stand one after another in data, with those
// they hold. PowerPoint's own records have the same header and are read too. A
// limit passed is an error matching [diag.ErrLimit].
func Parse(data []byte, opts ...Option) ([]Record, []diag.Defect, error) {
	rd := newReader(opts)
	out, err := rd.parse(data)
	if err != nil {
		return nil, rd.defects, err
	}
	return out, rd.defects, nil
}

// container parses data and returns the first record, which must be a
// container of the type.
func (rd *reader) container(data []byte, typ int, name string) (Record, error) {
	list, err := rd.parse(data)
	if err != nil {
		return Record{}, err
	}
	if len(list) == 0 || list[0].Type != typ {
		return Record{}, diag.NewError(diag.ErrFormat, "art.not-a-container", diag.Location{}, "the data is not a "+name)
	}
	return list[0], nil
}
