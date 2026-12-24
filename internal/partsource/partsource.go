// Package partsource lets a package ask which source a part is written from,
// without adding to the public API. Package opc sets the function.
package partsource

import "io"

// Of returns the source the content of an *opc.Part is produced by when it is
// asked for, or nil for a part that holds bytes or is as it was read.
var Of func(part any) io.WriterTo
