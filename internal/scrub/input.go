package scrub

import (
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
)

// Convert reads a file of another format into a package, and says what the
// package does not hold of it.
type Convert func([]byte, format.Format, diag.Limits) ([]byte, *diag.LossReport, error)

// Input returns data as an Office Open XML package of one of the three kinds,
// converting it with convert when it is something else, and reports the format
// of data. converted is also set for Flat OPC, which is written back as a zip.
func Input(data []byte, lim diag.Limits, convert Convert) (pkg []byte, from format.Format, converted bool, losses *diag.LossReport, err error) {
	info, err := format.DetectBytes(data)
	if err != nil {
		return nil, 0, false, nil, err
	}
	if info.Encrypted {
		return nil, 0, false, nil, diag.NewError(diag.ErrPassword, "encryption.password-required", diag.Location{},
			"the file is encrypted; decrypt it first")
	}
	var unreadable error
	if info.Flat || len(data) >= 2 && data[0] == 'P' && data[1] == 'K' {
		// An OpenDocument file is a zip too, but not a package of this kind.
		d, err := Open(data, lim)
		if err == nil && d.Kind != Other {
			return data, info.Format, info.Flat, nil, nil
		}
		unreadable = err
	}
	if convert == nil {
		if unreadable != nil {
			return nil, 0, false, nil, unreadable
		}
		return nil, 0, false, nil, diag.NewError(diag.ErrUnsupported, "unsupported.format", diag.Location{},
			"files of format "+info.Format.String()+" need a converter")
	}
	pkg, losses, err = convert(data, info.Format, lim)
	return pkg, info.Format, true, losses, err
}
