package drawing

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// The attributes of DrawingML that are percentages, by element. Strict
// documents write them as a decimal number followed by "%" (ECMA-376 Part 1,
// 22.9.2.9), Transitional ones as an integer in 1,000ths of a percent.
var percentAttributes = func() map[string][]string {
	m := map[string][]string{
		"scrgbClr": {"r", "g", "b"}, "hslClr": {"sat", "lum"}, "gs": {"pos"},
		"srcRect": {"l", "t", "r", "b"}, "fillRect": {"l", "t", "r", "b"},
		"fillToRect": {"l", "t", "r", "b"}, "tileRect": {"l", "t", "r", "b"},
		"tile": {"sx", "sy"}, "outerShdw": {"sx", "sy"},
		"reflection": {"stA", "stPos", "endA", "endPos", "sx", "sy"},
		"miter":      {"lim"}, "ds": {"d", "sp"}, "spcPct": {"val"}, "buSzPct": {"val"},
		"normAutofit": {"fontScale", "lnSpcReduction"},
		"rPr":         {"baseline"}, "defRPr": {"baseline"}, "endParaRPr": {"baseline"},
		"alphaBiLevel": {"thresh"}, "biLevel": {"thresh"}, "alphaModFix": {"amt"},
		"alphaRepl": {"a"}, "hsl": {"sat", "lum"}, "lum": {"bright", "contrast", "val"},
		"camera": {"zoom"},
	}
	// The colour transforms; hue and hueOff are angles.
	for _, name := range strings.Fields("tint shade alpha alphaOff alphaMod hueMod sat satOff satMod lumOff " +
		"lumMod red redOff redMod green greenOff greenMod blue blueOff blueMod") {
		m[name] = []string{"val"}
	}
	// a:tint is also an effect on a picture.
	m["tint"] = []string{"val", "amt"}
	return m
}()

// strictValue writes an integer in 1,000ths of a percent the Strict way, and
// returns anything else as it is.
func strictValue(element, attribute, value string) string {
	if !slices.Contains(percentAttributes[element], attribute) {
		return value
	}
	v, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return value
	}
	return strconv.FormatFloat(float64(v)/1000, 'f', -1, 64) + "%"
}

// StrictPercentages rewrites the percentages in DrawingML markup, such as the
// fragments the XML methods of this package return or a theme part, in the form
// Strict documents use. The elements of DrawingML must have the prefix "a".
// Percentages already in that form, and everything else, stay as they are.
func StrictPercentages(fragment string) string {
	var out strings.Builder
	done, i := 0, 0
	for {
		start := strings.Index(fragment[i:], "<a:")
		if start < 0 {
			break
		}
		i += start + len("<a:")
		end := i
		for end < len(fragment) && !strings.ContainsRune(" \t\r\n/>", rune(fragment[end])) {
			end++
		}
		element := fragment[i:end]
		i = end
		// The attributes, up to the end of the start tag.
		for i < len(fragment) && fragment[i] != '>' {
			eq := strings.IndexAny(fragment[i:], "=>")
			if eq < 0 || fragment[i+eq] == '>' {
				break
			}
			name := strings.Trim(fragment[i:i+eq], " \t\r\n/")
			i += eq + 1
			for i < len(fragment) && fragment[i] != '"' && fragment[i] != '\'' {
				i++
			}
			if i >= len(fragment) {
				break
			}
			n := strings.IndexByte(fragment[i+1:], fragment[i])
			if n < 0 {
				i = len(fragment)
				break
			}
			value := fragment[i+1 : i+1+n]
			if strict := strictValue(element, name, value); strict != value {
				out.WriteString(fragment[done : i+1])
				out.WriteString(strict)
				done = i + 1 + n
			}
			i += n + 2
		}
	}
	if done == 0 {
		return fragment
	}
	out.WriteString(fragment[done:])
	return out.String()
}

// inStrict reports whether an element belongs to a Strict document.
func inStrict(n markup.Node) bool {
	const strict = "http://purl.oclc.org/"
	if strings.HasPrefix(n.NamespaceURI(), strict) {
		return true
	}
	uri, _ := n.LookupNamespace("a")
	return strings.HasPrefix(uri, strict)
}
