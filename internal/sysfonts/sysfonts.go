// Package sysfonts is the fonts installed on the machine, which painting and
// layout use when none are given.
package sysfonts

import (
	"sync"

	"recursiveai.org/go/onedocument/layout"
)

// Get returns the fonts of the system, read on the first call. The set is
// shared: nothing may be added to it.
var Get = sync.OnceValues(func() (*layout.Fonts, error) {
	fonts := layout.NewFonts()
	return fonts, fonts.AddSystem()
})
