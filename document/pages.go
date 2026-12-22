package document

// BlankPageBefore reports whether Word leaves a page empty before the section
// when its first page would otherwise be the physical page physicalPage,
// counted from one, printing number. A section for even or odd pages does so
// when the number has the other parity. With different headers on even and odd
// pages, so does a new-page section whose number and physical page differ in
// parity, which keeps odd numbers on the front of a sheet.
func (s *Section) BlankPageBefore(physicalPage, number int) bool {
	if s.index == 0 {
		return false
	}
	odd := number&1 == 1
	switch s.Setup().Type {
	case EvenPage:
		return odd
	case OddPage:
		return !odd
	case NextPage:
		return s.d.EvenAndOddHeaders() && odd != (physicalPage&1 == 1)
	}
	return false
}
