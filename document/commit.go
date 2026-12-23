package document

// Commit puts the edits made so far into the parts of the package, so that
// [Document.Package] shows them: [opc.Part.Data] and [opc.Package.WriteFlatTo]
// otherwise return a part as it was last read or written. Writing and saving
// commit by themselves. Parts that were not edited stay as they were.
func (d *Document) Commit() error { return d.flush() }
