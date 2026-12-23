package mailmerge

import (
	"strconv"
	"strings"
	"unicode"

	"recursiveai.org/go/onedocument/internal/binddata"
	"recursiveai.org/go/onedocument/internal/wordfield"
)

// The address format of ECMA-376 Part 1, 17.16.5.1: groups "<<...>>", each with
// the name of a part between underscores and the text that comes and goes with
// it, and plain text between the groups.
const (
	// nameFormat is the name in an address that has no \f, and streetFormat
	// what follows it.
	nameFormat    = "<<_TITLE0_ >><<_FIRST0_>><< _LAST0_>><< _SUFFIX0_>>"
	companyFormat = "<<_COMPANY_>>"
	// greetingFormat is the greeting of a GREETINGLINE that has no \f.
	greetingFormat = "<<_BEFORE_ Dear >><<_TITLE0_ >><<_LAST0_>><<_AFTER_ ,>>"

	maxGroups = 200
)

// piece is plain text, or a group when name is set.
type piece struct{ before, name, after string }

func parseFormat(s string) []piece {
	var out []piece
	for s != "" && len(out) < maxGroups {
		open := strings.Index(s, "<<")
		if open < 0 {
			break
		}
		end := strings.Index(s[open+2:], ">>")
		if end < 0 {
			break
		}
		if open > 0 {
			out = append(out, piece{before: s[:open]})
		}
		inner := s[open+2 : open+2+end]
		s = s[open+4+end:]
		before, rest, ok := strings.Cut(inner, "_")
		name, after, closed := strings.Cut(rest, "_")
		if !ok || !closed || name == "" {
			out = append(out, piece{before: inner})
			continue
		}
		out = append(out, piece{before, name, after})
	}
	if s != "" {
		out = append(out, piece{before: s})
	}
	return out
}

// reserved are the placeholders of the standard and of Word ([MS-OI29500]
// 2.1.460 and 2.1.476) with the parts they stand for.
var reserved = map[string]string{
	"TITLE0": "Courtesy Title", "NICK0": "Nickname", "FIRST0": "First Name", "MIDDLE0": "Middle Name",
	"LAST0": "Last Name", "SUFFIX0": "Suffix",
	"TITLE1": "Spouse/Partner Courtesy Title", "NICK1": "Spouse/Partner Nickname", "FIRST1": "Spouse/Partner First Name",
	"MIDDLE1": "Spouse/Partner Middle Name", "LAST1": "Spouse/Partner Last Name", "SUFFIX1": "Spouse/Partner Suffix",
	"COMPANY": "Company", "STREET1": "Address 1", "STREET2": "Address 2", "CITY": "City", "STATE": "State",
	"POSTAL": "Postal Code", "COUNTRY": "Country or Region",
}

// usual are the member names a part is found under when nothing maps it, on top
// of its own name. The case of a name, spaces and underscores do not matter.
var usual = map[string][]string{
	"Courtesy Title":    {"CourtesyTitle", "Title", "Salutation", "Prefix", "Name Prefix"},
	"First Name":        {"FirstName", "Given Name", "GivenName", "First", "Forename"},
	"Middle Name":       {"MiddleName", "Middle"},
	"Last Name":         {"LastName", "Surname", "Family Name", "FamilyName", "Last"},
	"Suffix":            {"Name Suffix"},
	"Nickname":          {"Nick Name"},
	"Company":           {"Company Name", "CompanyName", "Organization", "Organisation"},
	"Address 1":         {"Address1", "Address Line 1", "AddressLine1", "Street", "Street 1", "Street Address", "StreetAddress", "Address"},
	"Address 2":         {"Address2", "Address Line 2", "AddressLine2", "Street 2"},
	"City":              {"Town", "Locality"},
	"State":             {"Province", "State or Province"},
	"Postal Code":       {"PostalCode", "Zip Code", "ZipCode", "Zip", "Postcode", "Post Code"},
	"Country or Region": {"CountryOrRegion", "Country", "Country Region", "CountryRegion"},
}

// parts reads the parts of a name and an address from one record.
type parts struct {
	m            *merger
	record       binddata.Value
	asked, found bool // a reserved part was asked for, and one was in the record
	err          error
}

// get returns the text of the part a placeholder names, "" when there is none.
func (p *parts) get(placeholder string) string {
	name, standard := reserved[placeholder]
	if !standard {
		name = placeholder
	}
	p.asked = p.asked || standard
	member, has := p.m.cfg.fieldMap[partKey(name)]
	if has {
		value, _ := p.member(member)
		return value
	}
	if column, ok := p.m.mapped[partKey(name)]; ok {
		if value, ok := p.member(column); ok {
			return value
		}
	}
	if value, ok := p.member(name); ok {
		return value
	}
	alternatives := usual[name]
	if rest, ok := strings.CutPrefix(name, "Spouse/Partner "); ok {
		alternatives = []string{"Spouse " + rest, "Partner " + rest}
	}
	for _, a := range alternatives {
		if value, ok := p.member(a); ok {
			return value
		}
	}
	return ""
}

func (p *parts) member(name string) (string, bool) {
	if name == "" {
		return "", false
	}
	v, ok, err := p.m.lookup(p.record, name)
	if err != nil {
		p.err = err
	}
	if !ok || v.Kind == binddata.Object || v.Kind == binddata.List || v.Kind == binddata.Bytes {
		return "", false
	}
	p.found = true
	return strings.TrimSpace(lines(wordfield.Format(fieldValue(v), wordfield.Switches{}))), true
}

// block is text being put together line by line.
type block struct {
	lines []string
	line  string
	// address drops the commas and semicolons that an empty part leaves at the
	// end of a line.
	address bool
	// separators are dropped from the start of a line, besides spaces, commas
	// and semicolons.
	separators string
}

func (b *block) add(s string) {
	for i, piece := range strings.Split(s, "\n") {
		if i > 0 {
			b.end()
		}
		switch {
		case piece == "":
			continue
		case b.line == "":
			piece = strings.TrimLeft(piece, " \t,;"+b.separators)
		case strings.HasSuffix(b.line, " ") && strings.ContainsRune(",;:.!", rune(piece[0])):
			b.line = strings.TrimRight(b.line, " ")
		case strings.HasSuffix(b.line, " "):
			piece = strings.TrimLeft(piece, " ")
		}
		b.line += piece
	}
}

func (b *block) end() {
	cut := " \t"
	if b.address {
		cut = " \t,;"
	}
	if line := strings.TrimRight(b.line, cut); line != "" {
		b.lines = append(b.lines, line)
	}
	b.line = ""
}

// fill adds the pieces to a block, with value giving the text of a group.
func (b *block) fill(format []piece, value func(name string) string) {
	size := 0
	for _, x := range format {
		s := x.before
		if x.name != "" {
			v := value(x.name)
			if v == "" {
				continue
			}
			s += v + x.after
		}
		// A value named many times over stops growing once it is too long to
		// be a field's result.
		if size += len(s); size > 2*maxVariable {
			return
		}
		b.add(s)
	}
}

func isAddressPart(name string) bool {
	switch name {
	case "STREET1", "STREET2", "CITY", "STATE", "POSTAL":
		return true
	}
	return false
}

// addressBlock works out an ADDRESSBLOCK field.
func (p *parts) addressBlock(c code) string {
	var format []piece
	if f := c.last('f'); f != "" {
		format = parseFormat(f)
	}
	recipient := p.get("COUNTRY")
	shown := ""
	if includeCountry(c, recipient) {
		shown = recipient
	}
	_, byCountry := c.switches['d']
	if p.m.dynamic != nil {
		byCountry = *p.m.dynamic
	}
	var layout *country
	if byCountry {
		layout = countryNamed(recipient)
	}
	if layout == nil && format == nil {
		if layout = countryOfLanguage(c.last('l')); layout == nil {
			layout = countryNamed("US")
		}
	}
	out := &block{address: true}
	placed := false // the country has had its place
	if layout == nil {
		out.fill(format, func(name string) string {
			if name == "COUNTRY" {
				return shown
			}
			return p.get(name)
		})
		for _, x := range format {
			placed = placed || x.name == "COUNTRY"
		}
		// \c 1 and 2 ask for the country even of a format without it.
		if len(c.switches['c']) == 0 {
			placed = true
		}
	} else {
		p.arrange(out, layout, format)
	}
	out.end()
	if !placed && shown != "" && len(out.lines) > 0 {
		out.lines = append(out.lines, shown)
	}
	return strings.Join(out.lines, "\n")
}

// arrange writes an address in the order of a country. The name, and whatever
// else the format puts before the street, stays as the format has it.
func (p *parts) arrange(out *block, to *country, format []piece) {
	name, organization := parseFormat(nameFormat), parseFormat(companyFormat)
	var rest []piece
	if format != nil {
		name, organization = format, nil
		for i, x := range format {
			if isAddressPart(x.name) || x.name == "COUNTRY" {
				name, rest = format[:i], format[i:]
				break
			}
		}
	}
	fill := func(format []piece) string {
		b := &block{address: true}
		b.fill(format, p.get)
		b.end()
		return strings.Join(b.lines, "\n")
	}
	values := map[string]string{"NAME": fill(name), "COMPANY": fill(organization)}
	for _, part := range []string{"STREET1", "STREET2", "CITY", "STATE", "POSTAL"} {
		values[part] = p.get(part)
	}
	order := to.lines
	if to.eastAsian != "" &&
		eastAsian(values["NAME"]+values["COMPANY"]+values["STREET1"]+values["STREET2"]+values["CITY"]+values["STATE"]) {
		order = to.eastAsian
	}
	// A postal code that has its country's letters takes no second ones.
	if v := values["POSTAL"]; v != "" && v[0] >= '0' && v[0] <= '9' {
		values["POSTAL"] = to.prefix + v
	}
	// A dash or slash between two parts goes, like a comma, when a line would
	// start with it.
	out.separators = "–/"
	out.fill(parseFormat(order), func(name string) string { return values[name] })
	out.end()
	// What the format has among the address parts that is none of them.
	for _, x := range rest {
		if x.name != "" && x.name != "COUNTRY" && !isAddressPart(x.name) {
			if v := p.get(x.name); v != "" {
				out.add(v)
				out.end()
			}
		}
	}
}

func eastAsian(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool {
		return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
	}) >= 0
}

// includeCountry applies \c and \e (ECMA-376 Part 1, 17.16.5.1) to the country
// of a record.
func includeCountry(c code, recipient string) bool {
	switch mode := c.last('c'); {
	case mode == "0":
		return false
	case mode == "2" || mode == "" && len(c.switches['e']) > 0:
		for _, excluded := range c.switches['e'] {
			if sameCountry(excluded, recipient) {
				return false
			}
		}
	}
	return true
}

// countryKey keeps the letters and digits of a name, so that "U.S.A." is
// "USA".
func countryKey(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

func sameCountry(a, b string) bool {
	if x := countryNamed(a); x != nil {
		return x == countryNamed(b)
	}
	return countryKey(a) != "" && countryKey(a) == countryKey(b)
}

// countryNamed finds a country by one of its codes or names.
func countryNamed(name string) *country {
	key := countryKey(name)
	if key == "" {
		return nil
	}
	for i := range countries {
		c := &countries[i]
		for _, n := range strings.Split(c.codes+"|"+c.names, "|") {
			if countryKey(n) == key {
				return c
			}
		}
	}
	return nil
}

// languages are the Windows language identifiers of the languages Word writes
// in \l, with the country each is of.
var languages = map[int]string{1025: "SA", 1028: "TW", 1029: "CZ", 1030: "DK", 1031: "DE", 1032: "GR", 1033: "US",
	1035: "FI", 1036: "FR", 1037: "IL", 1038: "HU", 1040: "IT", 1041: "JP", 1042: "KR", 1043: "NL", 1044: "NO", 1045: "PL",
	1046: "BR", 1048: "RO", 1049: "RU", 1050: "HR", 1051: "SK", 1053: "SE", 1054: "TH", 1055: "TR", 1057: "ID", 1058: "UA",
	1060: "SI", 1061: "EE", 1062: "LV", 1063: "LT", 1066: "VN", 2052: "CN", 2055: "CH", 2057: "GB", 2058: "MX", 2060: "BE",
	2067: "BE", 2070: "PT", 3076: "HK", 3079: "AT", 3081: "AU", 3082: "ES", 3084: "CA", 4105: "CA", 5129: "NZ", 6153: "IE"}

// countryOfLanguage reads \l: a Windows language identifier or a language tag
// with a region, such as "de-DE".
func countryOfLanguage(language string) *country {
	if n, err := strconv.Atoi(language); err == nil {
		return countryNamed(languages[n])
	}
	if i := strings.LastIndexByte(language, '-'); i >= 0 && len(language)-i == 3 {
		return countryNamed(language[i+1:])
	}
	return nil
}

// greetingLine works out a GREETINGLINE field. Word writes its format in \f
// and its alternative text in \e ([MS-OI29500] 2.1.476); the standard writes
// both in \c.
func (p *parts) greetingLine(c code) string {
	format, alternative := c.last('f'), c.last('e')
	for _, s := range c.switches['c'] {
		if strings.Contains(s, "<<") {
			if format == "" {
				format = s
			}
		} else if alternative == "" {
			alternative = s
		}
	}
	if format == "" {
		format = greetingFormat
	}
	pieces := parseFormat(format)
	values := map[string]string{}
	// The name is blank when a part it cannot do without is empty. A suffix, a
	// middle name and a partner's name can be done without.
	named, blank, any := false, false, false
	for _, x := range pieces {
		if x.name == "" || x.name == "BEFORE" || x.name == "AFTER" {
			continue
		}
		v, ok := values[x.name]
		if !ok {
			v = p.get(x.name)
			values[x.name] = v
		}
		any = any || v != ""
		switch x.name {
		case "TITLE0", "NICK0", "FIRST0", "LAST0":
			named, blank = true, blank || v == ""
		}
	}
	if blank || !named && !any && len(values) > 0 {
		return alternative
	}
	for i, x := range pieces {
		if x.name == "BEFORE" || x.name == "AFTER" {
			// The text follows the placeholder after one space.
			pieces[i] = piece{before: x.before + strings.TrimPrefix(x.after, " ")}
		}
	}
	out := &block{}
	out.fill(pieces, func(name string) string { return values[name] })
	out.end()
	return strings.Join(out.lines, "\n")
}
