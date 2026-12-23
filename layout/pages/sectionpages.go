package pages

// SectionPages returns the number of pages of a section, counted from 0; it is
// what a SECTIONPAGES field in that section shows.
func (r *Result) SectionPages(section int) int {
	n := 0
	for _, p := range r.Pages {
		if p.Section == section {
			n++
		}
	}
	return n
}
