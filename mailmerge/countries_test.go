package mailmerge

import (
	"strings"
	"testing"
)

// A name or code leads to one country, and an order names only parts that exist.
func TestCountryTable(t *testing.T) {
	for i := range countries {
		c := &countries[i]
		for _, n := range strings.Split(c.codes+"|"+c.names, "|") {
			if countryNamed(n) != c {
				t.Errorf("%q of %s does not lead to its country", n, c.codes)
			}
		}
		for _, x := range append(parseFormat(c.lines), parseFormat(c.eastAsian)...) {
			switch x.name {
			case "", "NAME", "COMPANY", "STREET1", "STREET2", "CITY", "STATE", "POSTAL":
			default:
				t.Errorf("%s: unknown part %q", c.codes, x.name)
			}
		}
	}
}
