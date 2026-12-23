package diag

// Limits bounds what reading an untrusted file may consume. Every limit is
// checked before the memory it governs is allocated, and exceeding one is a
// [*LimitError]; nothing is silently truncated.
//
// A field that is zero or negative takes its default, so the zero value is the
// default set of limits. To raise a limit set the field to a larger number.
// DTDs and entity declarations in XML are always refused: there is no limit to
// raise.
type Limits struct {
	// MaxTotalSize bounds the uncompressed size of all parts together.
	// Default 2 GiB.
	MaxTotalSize int64
	// MaxExpansionRatio bounds uncompressed size divided by compressed size,
	// for inputs that expand to more than 32 MiB. Default 200.
	MaxExpansionRatio int64
	// MaxParts bounds the number of zip entries, Flat OPC parts or compound
	// file directory entries. Default 50,000.
	MaxParts int
	// MaxStorageDepth bounds how deep the storages of a compound file may be
	// nested. Default 64.
	MaxStorageDepth int
	// MaxPartSize bounds one part held in memory, and one token of a part
	// that is streamed. Default 1 GiB.
	MaxPartSize int64
	// MaxXMLDepth bounds the number of open elements. Default 256.
	MaxXMLDepth int
	// MaxXMLAttributes bounds the attributes of one element, namespace
	// declarations included. Default 256.
	MaxXMLAttributes int
	// MaxXMLNameLength bounds the length in bytes of an element or attribute
	// name, prefix included. Default 1,024; at most 65,535.
	MaxXMLNameLength int
	// MaxXMLNodes bounds the nodes of one XML part held as a tree; streaming
	// reading is not bound by it. Default 16,777,216.
	MaxXMLNodes int
	// MaxGeometryItems bounds the guides, paths, path commands and
	// connection sites of one custom geometry together. Default 100,000.
	MaxGeometryItems int
	// MaxCells bounds the cells of one worksheet, and the entries of a
	// workbook's shared string table. Default 100,000,000.
	MaxCells int
	// MaxFormulaLength bounds the text of one formula read from a workbook,
	// in bytes. Default 65,536, well above the 8,192 characters Excel lets a
	// user type, which a file may spell out longer.
	MaxFormulaLength int
	// MaxFormulaDepth bounds how deep the parentheses, function calls and
	// prefix operators of one formula of a workbook may nest when it is
	// parsed. A deeper formula is one that cannot be read: it is not
	// calculated, its stored value stands, and the defects say so where they
	// report such formulas. Default 192.
	MaxFormulaDepth int
	// MaxRecursionDepth bounds the other nestings a file drives: lambda calls
	// and defined names while calculating, the tree of a binary formula,
	// groups of binary drawing shapes, groups of RTF, and block containers of
	// Markdown. Zero, the default, leaves each its own bound: 1,024, 4,096,
	// 32, 1,000 and 100. A value above 10,000 counts as 10,000, and Markdown
	// never nests deeper than 100.
	MaxRecursionDepth int
	// MaxRecordCount bounds the records of one record stream of a binary
	// file: the workbook stream of XLS, one part of XLSB or the document
	// stream of PPT; a streaming read of XLS counts each sheet by itself.
	// Default 100,000,000.
	MaxRecordCount int
	// MaxRecordSize bounds the data of one such record, in bytes; a record
	// that only holds records is bounded by what is in it. Default 256 MiB.
	MaxRecordSize int
	// MaxSpinCount bounds the iterations of a password hash, which an
	// encrypted or protected file declares itself. Default 10,000,000, the
	// largest value the formats allow; Office writes 100,000.
	MaxSpinCount int
	// MaxKDFPasses bounds the passes over memory that a memory-hard key
	// derivation may be asked to make. Default 16; LibreOffice writes 3.
	MaxKDFPasses int
	// MaxKDFWork bounds passes times memory in KiB of such a derivation, which
	// is what its running time grows with. Default 8,388,608 (1<<23);
	// LibreOffice asks for 196,608.
	MaxKDFWork int64
	// MaxKDFMemory bounds the memory in bytes that a memory-hard key derivation
	// may be asked to use. Default 1 GiB.
	MaxKDFMemory int64
	// MaxDefects bounds the repaired and dropped defects that are kept; the
	// rest are only counted. Default 10,000.
	MaxDefects int
	// MaxRecords bounds the modules, and the references, that a macro project
	// lists. Default 10,000.
	MaxRecords int
}

// Recursion is the bound on a nesting whose own default is def.
func (l Limits) Recursion(def int) int {
	if l.MaxRecursionDepth <= 0 {
		return def
	}
	return min(l.MaxRecursionDepth, 10_000)
}

// WithDefaults returns the limits with every unset field replaced by its
// default.
func (l Limits) WithDefaults() Limits {
	def64 := func(p *int64, d int64) {
		if *p <= 0 {
			*p = d
		}
	}
	def := func(p *int, d int) {
		if *p <= 0 {
			*p = d
		}
	}
	def64(&l.MaxTotalSize, 2<<30)
	def64(&l.MaxExpansionRatio, 200)
	def(&l.MaxParts, 50_000)
	def(&l.MaxStorageDepth, 64)
	def64(&l.MaxPartSize, 1<<30)
	def(&l.MaxXMLDepth, 256)
	def(&l.MaxXMLAttributes, 256)
	def(&l.MaxXMLNameLength, 1024)
	l.MaxXMLNameLength = min(l.MaxXMLNameLength, 0xFFFF)
	def(&l.MaxXMLNodes, 16<<20)
	def(&l.MaxGeometryItems, 100_000)
	def(&l.MaxCells, 100_000_000)
	def(&l.MaxFormulaLength, 64<<10)
	def(&l.MaxFormulaDepth, 192)
	def(&l.MaxRecordCount, 100_000_000)
	def(&l.MaxRecordSize, 256<<20)
	def(&l.MaxDefects, 10_000)
	def(&l.MaxRecords, 10_000)
	def(&l.MaxSpinCount, 10_000_000)
	def64(&l.MaxKDFMemory, 1<<30)
	def(&l.MaxKDFPasses, 16)
	def64(&l.MaxKDFWork, 1<<23)
	return l
}
