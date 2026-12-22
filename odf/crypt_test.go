package odf

import (
	"errors"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/officecrypt"
)

// The entries of one package share a bound on key derivation.
func TestKeyDerivationShare(t *testing.T) {
	for name, spec := range map[string]*officecrypt.ODFEntry{
		"MaxSpinCount": {Iterations: 100},
		"MaxKDFWork":   {Argon2id: &officecrypt.Argon2Params{Time: 1, Memory: 100, Threads: 1}},
	} {
		p := newPackage([]Option{WithLimits(diag.Limits{MaxSpinCount: 100, MaxKDFWork: 100})})
		for range kdfShare {
			if err := p.charge(spec); err != nil {
				t.Fatal(err)
			}
		}
		var limit *diag.LimitError
		if err := p.charge(spec); !errors.As(err, &limit) || limit.Limit != name {
			t.Errorf("%s: %v", name, err)
		}
	}
}
