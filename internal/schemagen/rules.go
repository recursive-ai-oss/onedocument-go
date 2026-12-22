package main

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// rule is the facets of one simple type in one variant of the standard, as schema.SimpleType
// holds them.
type rule struct {
	prim           string // "", Boolean, Integer, Number, HexBinary, Base64Binary
	values         []string
	min, max       string
	exMin, exMax   bool
	minLen, maxLen int
	patterns       []string
	union          []*rule
	item           *rule
}

// free reports whether the rule admits any text.
func (r *rule) free() bool {
	if r.union != nil && slices.ContainsFunc(r.union, (*rule).free) {
		return r.prim == "" && r.values == nil && r.patterns == nil && r.minLen == 0 && r.maxLen == 0
	}
	return r.prim == "" && r.values == nil && r.patterns == nil && r.minLen == 0 && r.maxLen == 0 && r.union == nil && r.item == nil
}

func builtin(local string) *rule {
	integer := func(lo, hi string) *rule { return &rule{prim: "Integer", min: lo, max: hi} }
	switch local {
	case "boolean":
		return &rule{prim: "Boolean"}
	case "byte":
		return integer("-128", "127")
	case "short":
		return integer("-32768", "32767")
	case "int":
		return integer("-2147483648", "2147483647")
	case "long", "integer":
		return integer("", "")
	case "unsignedByte":
		return integer("0", "255")
	case "unsignedShort":
		return integer("0", "65535")
	case "unsignedInt":
		return integer("0", "4294967295")
	case "unsignedLong", "nonNegativeInteger":
		return integer("0", "")
	case "positiveInteger":
		return integer("1", "")
	case "negativeInteger":
		return integer("", "-1")
	case "nonPositiveInteger":
		return integer("", "0")
	case "float", "double", "decimal":
		return &rule{prim: "Number"}
	case "hexBinary":
		return &rule{prim: "HexBinary"}
	case "base64Binary":
		return &rule{prim: "Base64Binary"}
	}
	return &rule{}
}

// ruleOf reads the facets of a type as the Strict or the Transitional schemas declare it.
func (m *model) ruleOf(t name, strict bool, depth int) *rule {
	t = m.shared(t)
	if t.Space == nsXSD {
		return builtin(t.Local)
	}
	x := &xsd{set: "transitional"}
	if strict {
		x.set = "strict"
	}
	d, ok := m.lib.find("simpleType", t, x)
	if !ok || depth > 16 {
		return &rule{}
	}
	return m.ruleAt(d, d.node, strict, depth)
}

func (m *model) ruleAt(d def, n node, strict bool, depth int) *rule {
	inline := func(c node) []*rule {
		var out []*rule
		for s := range c.Elements() {
			if is(s, "simpleType") {
				out = append(out, m.ruleAt(d, s, strict, depth+1))
			}
		}
		return out
	}
	for c := range n.Elements() {
		switch c.LocalName() {
		case "union":
			r := &rule{}
			for _, q := range strings.Fields(attr(c, "memberTypes")) {
				r.union = append(r.union, m.ruleOf(qname(c, d.schema, q), strict, depth+1))
			}
			r.union = append(r.union, inline(c)...)
			if len(r.union) == 1 {
				return r.union[0]
			}
			return r
		case "list":
			if q := attr(c, "itemType"); q != "" {
				return &rule{item: m.ruleOf(qname(c, d.schema, q), strict, depth+1)}
			}
			if in := inline(c); len(in) > 0 {
				return &rule{item: in[0]}
			}
		case "restriction":
			var r rule
			if q := attr(c, "base"); q != "" {
				r = *m.ruleOf(qname(c, d.schema, q), strict, depth+1)
			} else if in := inline(c); len(in) > 0 {
				r = *in[0]
			}
			var values, patterns []string
			for f := range c.Elements() {
				v := attr(f, "value")
				number, _ := strconv.Atoi(v)
				switch f.LocalName() {
				case "enumeration":
					values = append(values, v)
				case "pattern":
					patterns = append(patterns, v)
				case "minInclusive":
					r.min, r.exMin = v, false
				case "minExclusive":
					r.min, r.exMin = v, true
				case "maxInclusive":
					r.max, r.exMax = v, false
				case "maxExclusive":
					r.max, r.exMax = v, true
				case "length":
					r.minLen, r.maxLen = number, number
				case "minLength":
					r.minLen = number
				case "maxLength":
					r.maxLen = number
				}
			}
			if values != nil {
				r.values = values
			}
			if patterns != nil {
				// The patterns of one step are alternatives; those of the steps add up.
				p := strings.Join(patterns, "|")
				// XML Schema's character class subtraction and block names, which the
				// content types of the packaging schemas use, have no equivalent: such
				// a pattern is not checked.
				if _, err := regexp.Compile(p); err == nil && !strings.Contains(p, "-[") {
					r.patterns = append(slices.Clone(r.patterns), p)
				}
			}
			return &r
		}
	}
	return &rule{}
}

// literal writes the rule as the fields of a schema.SimpleType.
func (r *rule) literal(q, title, strict string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "&%sSimpleType{", q)
	if title != "" {
		fmt.Fprintf(&b, "Name: %q,", title)
	}
	if r.prim != "" {
		fmt.Fprintf(&b, "Primitive: %s%s,", q, r.prim)
	}
	if r.values != nil {
		fmt.Fprintf(&b, "Values: %#v,", r.values)
	}
	if r.min != "" {
		fmt.Fprintf(&b, "Min: %s, HasMin: true,", r.min)
	}
	if r.max != "" {
		fmt.Fprintf(&b, "Max: %s, HasMax: true,", r.max)
	}
	if r.exMin {
		b.WriteString("ExclusiveMin: true,")
	}
	if r.exMax {
		b.WriteString("ExclusiveMax: true,")
	}
	if r.minLen != 0 {
		fmt.Fprintf(&b, "MinLength: %d,", r.minLen)
	}
	if r.maxLen != 0 {
		fmt.Fprintf(&b, "MaxLength: %d,", r.maxLen)
	}
	if r.patterns != nil {
		fmt.Fprintf(&b, "Patterns: %#v,", r.patterns)
	}
	if r.union != nil {
		fmt.Fprintf(&b, "Union: []*%sSimpleType{", q)
		for _, u := range r.union {
			b.WriteString(u.literal(q, "", "") + ",")
		}
		b.WriteString("},")
	}
	if r.item != nil {
		fmt.Fprintf(&b, "Item: %s,", r.item.literal(q, "", ""))
	}
	if strict != "" {
		fmt.Fprintf(&b, "Strict: %s,", strict)
	}
	b.WriteString("}")
	return b.String()
}
