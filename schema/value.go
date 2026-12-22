package schema

import (
	"encoding/base64"
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// trim removes the white space XML Schema collapses around a value.
func trim(s string) string { return strings.Trim(s, " \t\r\n") }

// ParseBool reads a boolean as XML Schema writes it, or as the ST_OnOff of
// Transitional documents does ("on" and "off"), and as VML writes it ("t",
// "f", "True" and "False").
func ParseBool(s string) (value, ok bool) {
	switch trim(s) {
	case "1", "true", "on", "t", "True":
		return true, true
	case "0", "false", "off", "f", "False":
		return false, true
	}
	return false, false
}

// FormatBool writes a boolean as "1" or "0", which Strict and Transitional
// documents both accept.
func FormatBool(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

// ParseInt reads an integer.
func ParseInt(s string) (int64, bool) {
	v, err := strconv.ParseInt(trim(s), 10, 64)
	return v, err == nil
}

// ParseUint reads an unsigned integer.
func ParseUint(s string) (uint64, bool) {
	v, err := strconv.ParseUint(strings.TrimPrefix(trim(s), "+"), 10, 64)
	return v, err == nil
}

// ParseFloat reads a number as XML Schema writes it, INF, -INF and NaN
// included.
func ParseFloat(s string) (float64, bool) {
	switch s = trim(s); s {
	case "INF", "+INF":
		return math.Inf(1), true
	case "-INF":
		return math.Inf(-1), true
	case "NaN":
		return math.NaN(), true
	}
	// Hexadecimal forms, underscores and the words for infinity are Go's, not
	// the schema's.
	if strings.ContainsAny(s, "xXnN_iI") {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil
}

// FormatFloat writes a number in the shortest form that reads back the same.
func FormatFloat(v float64) string {
	switch {
	case math.IsInf(v, 1):
		return "INF"
	case math.IsInf(v, -1):
		return "-INF"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

// Bool returns a boolean attribute of n.
func Bool(n markup.Node, space, local string) (value, ok bool) {
	s, ok := n.Attr(space, local)
	if !ok {
		return false, false
	}
	return ParseBool(s)
}

// Int returns an integer attribute of n.
func Int(n markup.Node, space, local string) (int64, bool) {
	s, ok := n.Attr(space, local)
	if !ok {
		return 0, false
	}
	return ParseInt(s)
}

// Uint returns an unsigned integer attribute of n.
func Uint(n markup.Node, space, local string) (uint64, bool) {
	s, ok := n.Attr(space, local)
	if !ok {
		return 0, false
	}
	return ParseUint(s)
}

// Float returns a numeric attribute of n.
func Float(n markup.Node, space, local string) (float64, bool) {
	s, ok := n.Attr(space, local)
	if !ok {
		return 0, false
	}
	return ParseFloat(s)
}

// Enum returns an attribute of n as an enumeration. A value the schema does not
// list is returned as written.
func Enum[T ~string](n markup.Node, space, local string) (T, bool) {
	s, ok := n.Attr(space, local)
	return T(s), ok
}

// List returns the items of a list attribute of n.
func List(n markup.Node, space, local string) ([]string, bool) {
	s, ok := n.Attr(space, local)
	if !ok {
		return nil, false
	}
	return strings.Fields(s), true
}

// Bytes returns a base64 attribute of n.
func Bytes(n markup.Node, space, local string) ([]byte, bool) {
	s, ok := n.Attr(space, local)
	if !ok {
		return nil, false
	}
	b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(s), ""))
	return b, err == nil
}

// SetBool sets a boolean attribute of n.
func SetBool(n markup.Node, space, local string, v bool) error {
	return SetAttr(n, space, local, FormatBool(v))
}

// SetInt sets an integer attribute of n.
func SetInt(n markup.Node, space, local string, v int64) error {
	return SetAttr(n, space, local, strconv.FormatInt(v, 10))
}

// SetUint sets an unsigned integer attribute of n.
func SetUint(n markup.Node, space, local string, v uint64) error {
	return SetAttr(n, space, local, strconv.FormatUint(v, 10))
}

// SetFloat sets a numeric attribute of n.
func SetFloat(n markup.Node, space, local string, v float64) error {
	return SetAttr(n, space, local, FormatFloat(v))
}

// SetList sets a list attribute of n.
func SetList(n markup.Node, space, local string, v []string) error {
	return SetAttr(n, space, local, strings.Join(v, " "))
}

// SetBytes sets a base64 attribute of n.
func SetBytes(n markup.Node, space, local string, v []byte) error {
	return SetAttr(n, space, local, base64.StdEncoding.EncodeToString(v))
}

func formatInt(v int64) string { return strconv.FormatInt(v, 10) }
