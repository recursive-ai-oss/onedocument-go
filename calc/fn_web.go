package calc

import (
	"strings"

	"recursiveai.org/go/onedocument/internal/xpath"
)

// Functions that Excel answers with help from outside the workbook: a web
// request, a data feed, an online service or a connected database. Nothing is
// ever fetched here. A resolver that is a ServiceResolver may answer them;
// otherwise each gives what Excel gives when it cannot reach the source. A
// host that holds earlier results may keep those instead, as package
// spreadsheet does.

// ServiceResolver answers the functions that depend on something outside the
// workbook: WEBSERVICE, RTD, TRANSLATE, DETECTLANGUAGE,
// STOCKHISTORY, IMAGE, PY, COPILOT, FIELDVALUE and the CUBE functions.
type ServiceResolver interface {
	// Service returns the result of the named function (upper case, without
	// prefix) called in the cell at, and false to leave the offline result.
	// The arguments are scalars and arrays, with references already read; an
	// argument left empty is missing. The slice must not be kept.
	Service(at Cell, name string, args []Value) (Value, bool)
}

func init() {
	service := func(name string, minArgs, maxArgs int, offline ErrorCode, check func([]Value) ErrorCode) Function {
		return Function{Name: name, MinArgs: minArgs, MaxArgs: maxArgs, Params: []ArgKind{ArgArray},
			Eval: func(c *Call, args []Value) Value {
				if check != nil {
					if code := check(args); code != 0 {
						return ErrorValue(code)
					}
				}
				if name == "TRANSLATE" && args[0].kind != KindArray {
					if s, _ := c.Text(args[0]); s == "" {
						return TextValue("")
					}
				}
				if r, ok := c.Resolver().(ServiceResolver); ok {
					if v, ok := r.Service(c.At(), name, args); ok {
						return c.supplied(v)
					}
				}
				return ErrorValue(offline)
			}}
	}
	// scalar makes a service function run once per element of array
	// arguments.
	scalar := func(f Function) Function {
		f.Params = nil
		return f
	}
	register(
		scalar(service("WEBSERVICE", 1, 1, ErrorValueError, checkURL)),
		Function{Name: "FILTERXML", MinArgs: 2, MaxArgs: 2, Eval: filterXML},
		service("RTD", 3, 255, ErrorNA, nil),
		scalar(service("TRANSLATE", 1, 3, ErrorConnect, checkLanguages)),
		scalar(Function{Name: "DETECTLANGUAGE", MinArgs: 1, MaxArgs: 1, Eval: detectLanguage}),
		service("STOCKHISTORY", 2, 11, ErrorConnect, nil),
		scalar(service("IMAGE", 1, 5, ErrorConnect, nil)),
		service("PY", 1, 255, ErrorConnect, nil),
		service("COPILOT", 1, 255, ErrorConnect, nil),
		service("FIELDVALUE", 2, 2, ErrorField, nil),
		service("CUBEKPIMEMBER", 3, 4, ErrorNA, nil),
		service("CUBEMEMBER", 2, 3, ErrorNA, nil),
		service("CUBEMEMBERPROPERTY", 3, 3, ErrorNA, nil),
		service("CUBERANKEDMEMBER", 3, 4, ErrorNA, nil),
		service("CUBESET", 2, 5, ErrorNA, nil),
		service("CUBESETCOUNT", 1, 1, ErrorNA, nil),
		service("CUBEVALUE", 1, 255, ErrorNA, nil),
		Function{Name: "ENCODEURL", MinArgs: 1, MaxArgs: 1, Eval: textMap(encodeURL)},
	)
}

// filterXML is FILTERXML: the nodes of an XML text that an XPath 1.0
// expression selects, one per row, each read as a number where it is one.
// Nothing selected, XML that does not parse, an expression that is not one and
// an expression whose value is not a set of nodes are all #VALUE!.
func filterXML(c *Call, args []Value) Value {
	var text [2]string
	for i, a := range args {
		s, code := c.Text(a)
		if code != 0 {
			return ErrorValue(code)
		}
		// Longer than any cell holds.
		if len(s) > MaxTextLength && textLen(s) > MaxTextLength {
			return ErrorValue(ErrorValueError)
		}
		text[i] = s
	}
	c.Step(len(text[0]))
	doc, err := xpath.Parse([]byte(text[0]))
	if err != nil {
		return ErrorValue(ErrorValueError)
	}
	found, err := doc.Select(text[1], c.Step)
	if err != nil || len(found) == 0 {
		return ErrorValue(ErrorValueError)
	}
	value := func(s string) Value {
		if f, ok := ParseNumber(s, c.NumberContext()); ok {
			return NumberValue(f)
		}
		return c.text(s)
	}
	if len(found) == 1 {
		return value(found[0])
	}
	out := c.NewArray(len(found), 1)
	if out == nil {
		return ErrorValue(ErrorCalc)
	}
	for i, s := range found {
		out.data[i] = value(s)
	}
	return ArrayValue(out)
}

// maxURL is the longest address WEBSERVICE takes.
const maxURL = 2048

func checkURL(args []Value) ErrorCode {
	s, code := ToText(args[0])
	if code == 0 && (s == "" || len(s) > maxURL) {
		code = ErrorValueError
	}
	return code
}

// threeLetterLanguages lists the three-letter codes the translation service
// takes; its other codes have two letters.
var threeLetterLanguages = nameSet("fil haw hsb mww otq tlh yua yue prs kmr mni mai doi gom bho dsb run nso lug ikt")

func isLanguage(s string) bool {
	s, _, _ = strings.Cut(strings.ToLower(s), "-")
	if threeLetterLanguages[s] {
		return true
	}
	return len(s) == 2 && s[0] >= 'a' && s[0] <= 'z' && s[1] >= 'a' && s[1] <= 'z'
}

func checkLanguages(args []Value) ErrorCode {
	// There is nothing to translate in an empty text, whatever the codes.
	if s, code := ToText(args[0]); code != 0 || s == "" {
		return code
	}
	for _, a := range args[1:] {
		s, code := ToText(a)
		if code != 0 {
			return code
		}
		if !a.missing && !isLanguage(s) {
			return ErrorValueError
		}
	}
	return 0
}

func detectLanguage(c *Call, args []Value) Value {
	s, code := c.Text(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	if s == "" {
		return TextValue("")
	}
	if r, ok := c.Resolver().(ServiceResolver); ok {
		if v, ok := r.Service(c.At(), "DETECTLANGUAGE", args); ok {
			return c.supplied(v)
		}
	}
	return ErrorValue(ErrorConnect)
}

// encodeURL percent-encodes everything but the unreserved characters of
// RFC 3986, section 2.3.
func encodeURL(s string) string {
	const hex = "0123456789ABCDEF"
	if len(s) > MaxTextLength {
		return s // too long either way
	}
	var b strings.Builder
	for i := range len(s) {
		switch x := s[i]; {
		case x >= 'a' && x <= 'z', x >= 'A' && x <= 'Z', isDigit(x), x == '-', x == '_', x == '.', x == '~':
			b.WriteByte(x)
		default:
			b.WriteByte('%')
			b.WriteByte(hex[x>>4])
			b.WriteByte(hex[x&15])
		}
	}
	return b.String()
}
