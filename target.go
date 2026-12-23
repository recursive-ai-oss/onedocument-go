package onedocument

import "recursiveai.org/go/onedocument/format"

// FormatFor returns the format [File.SaveFile] would write the file in under
// the name path: that of [WithOutputFormat], or else the one the extension of
// path shows, or, without an extension, the format the file was read in. An
// extension that no format has gives an error matching [diag.ErrUnsupported].
// It does not tell whether the format can be written; see [CanSave].
func (f *File) FormatFor(path string, opts ...Option) (format.Format, error) {
	return f.target(path, newConfig(opts))
}
