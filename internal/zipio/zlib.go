package zipio

import (
	"bytes"
	"io"

	"recursiveai.org/go/onearchive/zlib"

	"recursiveai.org/go/onedocument/diag"
)

// InflateZlib expands a zlib stream (RFC 1950), of which there may be no more
// than max bytes: the compression other containers than ZIP use.
func InflateZlib(data []byte, max int64) ([]byte, error) {
	z := zlib.NewReader(bytes.NewReader(data))
	defer z.Close()
	var out bytes.Buffer
	n, err := io.Copy(&out, io.LimitReader(z, max+1))
	if n > max {
		return nil, &diag.LimitError{Limit: "MaxPartSize", Max: max}
	}
	if err != nil {
		return nil, diag.NewError(diag.ErrFormat, "zlib.damaged", diag.Location{}, "a compressed stream is damaged")
	}
	return out.Bytes(), nil
}

// DeflateZlib compresses data into a zlib stream (RFC 1950). The same data
// always gives the same bytes.
func DeflateZlib(data []byte) []byte {
	var out bytes.Buffer
	z, err := zlib.NewWriter(&out, 6)
	if err != nil {
		return nil // only an impossible level fails
	}
	z.Write(data) // a bytes.Buffer takes every write
	z.Close()
	return out.Bytes()
}
