package textops

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
)

// Query is what to search for. The zero value of every option is the default:
// a literal search that ignores case.
type Query struct {
	Find      string
	MatchCase bool
	// WholeWord requires that the characters on both sides of a match are not
	// letters, digits or underscores.
	WholeWord bool
	// Regexp reads Find as a regular expression in the syntax of the regexp
	// package, and expands $1, ${name}, $& and $$ in the replacement. Matching
	// takes time linear in the length of the text.
	Regexp bool
	// SpecialCodes reads ^t (tab), ^l (line break), ^s (no-break space), ^~
	// (no-break hyphen) and ^^ (caret) in Find and in the replacement, and ^&
	// in the replacement as the text found. ^p is refused: a match never
	// crosses a paragraph and a replacement never splits one.
	SpecialCodes bool
}

// maxPattern bounds the length of a search text.
const maxPattern = 1 << 16

// Matcher is a compiled [Query]. It is safe for concurrent use.
type Matcher struct {
	q    Query
	re   *regexp.Regexp
	find string
}

// Match is one match in a text, as byte offsets.
type Match struct {
	Start, End int
	groups     []int
}

func badQuery(msg string) error {
	return diag.NewError(diag.ErrInvalid, "search.pattern", diag.Location{}, msg)
}

// Compile checks the query. An invalid expression or code is an error matching
// [diag.ErrInvalid].
func (q Query) Compile() (*Matcher, error) {
	if len(q.Find) > maxPattern {
		return nil, diag.NewError(diag.ErrLimit, "search.pattern-too-long", diag.Location{}, "the search text is too long")
	}
	find := q.Find
	if q.SpecialCodes {
		var err error
		if find, err = decodeCodes(find, nil, q.Regexp); err != nil {
			return nil, err
		}
	}
	pattern := find
	if !q.Regexp {
		pattern = regexp.QuoteMeta(find)
	}
	if !q.MatchCase {
		pattern = "(?i)" + pattern
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, badQuery(err.Error())
	}
	return &Matcher{q: q, re: re, find: find}, nil
}

// decodeCodes reads the ^ codes of s. found is the text a ^& stands for, or nil
// in a search text, where ^& is not a code.
func decodeCodes(s string, found *string, asRegexp bool) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '^' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		var out string
		switch s[i+1] {
		case 't':
			out = "\t"
		case 'l':
			out = "\n"
		case 's':
			out = "\u00a0"
		case '~':
			out = "\u2011"
		case '^':
			out = "^"
		case 'p':
			return "", badQuery("^p cannot be searched for or written: a match stays in one paragraph")
		case '&':
			if found == nil {
				b.WriteByte('^')
				continue
			}
			out = *found
		default:
			// Not a code: in an expression ^ is the start of the text.
			b.WriteByte('^')
			continue
		}
		if asRegexp && found == nil {
			out = regexp.QuoteMeta(out)
		}
		b.WriteString(out)
		i++
	}
	return b.String(), nil
}

func wordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

func wholeWord(text string, start, end int) bool {
	if start > 0 {
		if r, _ := utf8.DecodeLastRuneInString(text[:start]); wordRune(r) {
			return false
		}
	}
	if end < len(text) {
		if r, _ := utf8.DecodeRuneInString(text[end:]); wordRune(r) {
			return false
		}
	}
	return true
}

// Find returns the matches in text, in order and without overlaps. Empty
// matches are skipped.
func (m *Matcher) Find(text string) []Match {
	if m.q.Find == "" {
		return nil
	}
	var out []Match
	for _, g := range m.re.FindAllStringSubmatchIndex(text, -1) {
		if g[1] > g[0] && (!m.q.WholeWord || wholeWord(text, g[0], g[1])) {
			out = append(out, Match{Start: g[0], End: g[1], groups: g})
		}
	}
	return out
}

// Replacement returns what takes the place of a match of text when the caller
// asked for with.
func (m *Matcher) Replacement(text string, match Match, with string) string {
	found := text[match.Start:match.End]
	if m.q.Regexp {
		with = expand(text, match.groups, m.re, with)
	}
	if m.q.SpecialCodes {
		if s, err := decodeCodes(with, &found, false); err == nil {
			return s
		}
	}
	return with
}

// CheckReplacement refuses a replacement that cannot be written.
func (m *Matcher) CheckReplacement(with string) error {
	if !m.q.SpecialCodes {
		return nil
	}
	var empty string
	_, err := decodeCodes(with, &empty, false)
	return err
}

// expand reads $1, ${name}, $& and $$ in template. A number ends at the first
// character that is not a digit, so that $1x is group 1 and an x.
func expand(text string, groups []int, re *regexp.Regexp, template string) string {
	group := func(n int) string {
		if n < 0 || 2*n+1 >= len(groups) || groups[2*n] < 0 {
			return ""
		}
		return text[groups[2*n]:groups[2*n+1]]
	}
	var b strings.Builder
	for i := 0; i < len(template); i++ {
		c := template[i]
		if c != '$' || i+1 == len(template) {
			b.WriteByte(c)
			continue
		}
		switch next := template[i+1]; {
		case next == '$':
			b.WriteByte('$')
			i++
		case next == '&':
			b.WriteString(group(0))
			i++
		case next >= '0' && next <= '9':
			j, n := i+1, 0
			for ; j < len(template) && template[j] >= '0' && template[j] <= '9' && n < 1<<20; j++ {
				n = n*10 + int(template[j]-'0')
			}
			b.WriteString(group(n))
			i = j - 1
		case next == '{':
			end := strings.IndexByte(template[i:], '}')
			if end < 0 {
				b.WriteByte('$')
				continue
			}
			b.WriteString(group(re.SubexpIndex(template[i+2 : i+end])))
			i += end
		default:
			b.WriteByte('$')
		}
	}
	return b.String()
}

// Hit is a match found in a file.
type Hit struct {
	Text string
	// Part names the part the match is in, and Where says where in it, such as
	// a cell reference.
	Part, Where string
}

// Replacement is one change a replace made.
type Replacement struct {
	Hit
	New     string
	Tracked bool
}

// The codes of an [Issue].
const (
	IssueMarkup        = "markup-unsupported"
	IssueFormulaBad    = "formula-invalid"
	IssueFormulaShared = "formula-shared"
	IssueRichText      = "rich-text-unsupported"
)

// Issue is a match that was found and left as it was.
type Issue struct {
	Hit
	Code string
}

// Report is what a replace did.
type Report struct {
	Items  []Replacement
	Issues []Issue
}
