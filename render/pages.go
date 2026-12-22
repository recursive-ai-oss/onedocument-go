package render

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
)

// Select returns a document with the chosen pages of d, which it shares. The
// pages are written as "1-3,5", counted from 1: "3-" runs to the last page,
// "-2" from the first, and "" or "all" is every page. A range is cut at the
// last page. It fails with [diag.ErrInvalid] for a range that cannot be read,
// runs backwards or starts past the last page, and with [diag.ErrLimit] when
// more than [DefaultMaxPages] pages would be chosen.
func (d *Document) Select(pages string) (*Document, error) {
	bad := func() (*Document, error) {
		return nil, diag.NewError(diag.ErrInvalid, "render.page-range", diag.Location{}, "the pages asked for cannot be chosen")
	}
	spec := strings.TrimSpace(pages)
	if spec == "" || strings.EqualFold(spec, "all") {
		return d, nil
	}
	if len(spec) > 4096 {
		return bad()
	}
	out := *d
	out.Pages = nil
	number := func(s string, empty int) (int, bool) {
		if s = strings.TrimSpace(s); s == "" {
			return empty, true
		}
		n, err := strconv.ParseUint(s, 10, 31)
		return int(n), err == nil && n > 0
	}
	for _, part := range strings.Split(spec, ",") {
		from, to, ranged := strings.Cut(part, "-")
		if strings.TrimSpace(from) == "" && strings.TrimSpace(to) == "" {
			return bad()
		}
		first, ok := number(from, 1)
		if !ok {
			return bad()
		}
		last := first
		if ranged {
			if last, ok = number(to, len(d.Pages)); !ok {
				return bad()
			}
		}
		if first > len(d.Pages) || last < first {
			return bad()
		}
		last = min(last, len(d.Pages))
		if len(out.Pages)+last-first+1 > DefaultMaxPages {
			return nil, diag.NewError(diag.ErrLimit, "render.page-count", diag.Location{}, "too many pages are asked for")
		}
		out.Pages = append(out.Pages, d.Pages[first-1:last]...)
	}
	return &out, nil
}
