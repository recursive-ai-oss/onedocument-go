package scrub

import (
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
)

// Input returns data as an Office Open XML package of one of the three kinds,
// converting it with convert when it is something else, and reports the format
// of data. converted is also set for Flat OPC, which is written back as a zip.
func Input(data []byte, lim diag.Limits, convert func([]byte, format.Format, diag.Limits) ([]byte, error)) (pkg []byte, from format.Format, converted bool, err error) {
	info, err := format.DetectBytes(data)
	if err != nil {
		return nil, 0, false, err
	}
	if info.Encrypted {
		return nil, 0, false, diag.NewError(diag.ErrPassword, "encryption.password-required", diag.Location{},
			"the file is encrypted; decrypt it first")
	}
	if info.Flat || len(data) >= 2 && data[0] == 'P' && data[1] == 'K' {
		d, err := Open(data, lim)
		if err != nil {
			return nil, 0, false, err
		}
		if d.Kind != Other {
			return data, info.Format, info.Flat, nil
		}
	}
	if convert == nil {
		return nil, 0, false, diag.NewError(diag.ErrUnsupported, "unsupported.format", diag.Location{},
			"files of format "+info.Format.String()+" need a converter")
	}
	pkg, err = convert(data, info.Format, lim)
	return pkg, info.Format, true, err
}
