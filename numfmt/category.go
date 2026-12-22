package numfmt

import (
	"strconv"
	"strings"
)

// Category is the kind of value a format presents, in the terms of Excel's
// format dialog.
type Category uint8

// The categories.
const (
	CategoryGeneral Category = iota
	CategoryNumber
	CategoryCurrency
	CategoryAccounting
	CategoryDate
	CategoryTime
	CategoryDateTime
	CategoryPercentage
	CategoryFraction
	CategoryScientific
	CategoryText
	CategoryCustom
)

var categoryNames = [...]string{"General", "Number", "Currency", "Accounting", "Date", "Time",
	"DateTime", "Percentage", "Fraction", "Scientific", "Text", "Custom"}

// String returns the name of the category.
func (c Category) String() string {
	if int(c) < len(categoryNames) {
		return categoryNames[c]
	}
	return "Category(" + strconv.Itoa(int(c)) + ")"
}

// dateFields says which date and time codes a section has.
type dateFields struct {
	year, month, monthName, day, hour, second, time bool
}

func (s *section) fields() (d dateFields) {
	for _, t := range s.toks {
		switch t.kind {
		case tokYear, tokEraYear, tokBuddhist, tokEra:
			d.year = true
		case tokMonth:
			if t.n >= 3 {
				d.monthName = true
			}
			d.month = true
		case tokDay:
			d.day = true
		case tokHour:
			d.hour, d.time = true, true
		case tokSecond, tokFracSec:
			d.second, d.time = true, true
		case tokMinute, tokElapsed, tokAMPM:
			d.time = true
		}
	}
	return d
}

func (s *section) hasCurrency() bool {
	for _, t := range s.toks {
		if t.kind == tokLit && strings.ContainsAny(t.s, "$€£¥₩₹₽₺฿") {
			return true
		}
	}
	return false
}

func (s *section) has(kind tokenKind) bool {
	for _, t := range s.toks {
		if t.kind == kind {
			return true
		}
	}
	return false
}

func (s *section) percent() bool {
	for _, t := range s.toks {
		if t.kind == tokLit && t.s == "%" {
			return true
		}
	}
	return false
}

// parentheses reports a parenthesis written by the section, not one that is
// only measured by _(.
func (s *section) parentheses() bool {
	for _, t := range s.toks {
		if t.kind == tokLit && strings.Contains(t.s, "(") {
			return true
		}
	}
	return false
}

// Category classifies f by the first section that applies to numbers. A
// reader uses it to tell dates from other numbers.
func (f *Format) Category() Category {
	if len(f.numeric) == 0 {
		return CategoryText
	}
	s := f.numeric[0]
	switch {
	case s.kind == kindDate:
		if s.system == 2 {
			return CategoryTime
		}
		if s.system == 1 {
			return CategoryDate
		}
		d := s.fields()
		date := d.year || d.month || d.day
		switch {
		case date && d.time:
			return CategoryDateTime
		case d.time:
			return CategoryTime
		}
		return CategoryDate
	case s.kind == kindGeneral:
		if len(s.toks) == 1 {
			return CategoryGeneral
		}
		return CategoryCustom
	case s.fraction:
		return CategoryFraction
	case s.sci:
		return CategoryScientific
	case s.percent():
		return CategoryPercentage
	case s.hasDigits && s.has(tokFill):
		return CategoryAccounting
	case s.hasDigits && s.hasCurrency():
		return CategoryCurrency
	case s.hasDigits:
		return CategoryNumber
	}
	return CategoryCustom
}

// CellCode returns what CELL("format") reports for f: a letter and, for
// numbers, the decimal places, followed by "-" when negative numbers are
// coloured and "()" when positive numbers are in parentheses. Formats Excel has no
// code for give "G".
func (f *Format) CellCode() string {
	if len(f.numeric) == 0 {
		return "G"
	}
	s := f.numeric[0]
	code := "G"
	switch c := f.Category(); c {
	case CategoryDate, CategoryDateTime:
		d := s.fields()
		switch {
		case s.system == 1 || d.year && d.month && d.day && !d.monthName:
			code = "D4"
		case d.year && d.monthName && d.day:
			code = "D1"
		case d.monthName && d.day:
			code = "D2"
		case d.monthName && d.year:
			code = "D3"
		case d.month && d.day:
			code = "D5"
		}
	case CategoryTime:
		d := s.fields()
		switch {
		case s.ampm && d.second:
			code = "D6"
		case s.ampm:
			code = "D7"
		case d.hour && d.second:
			code = "D8"
		case d.hour:
			code = "D9"
		}
	case CategoryNumber:
		letter := "F"
		if s.group {
			letter = ","
		}
		code = letter + strconv.Itoa(s.decs)
	case CategoryCurrency, CategoryAccounting:
		code = "C" + strconv.Itoa(s.decs)
	case CategoryPercentage:
		code = "P" + strconv.Itoa(s.decs)
	case CategoryScientific:
		code = "S" + strconv.Itoa(s.decs)
	}
	if len(f.numeric) > 1 && f.numeric[1].hasColor {
		code += "-"
	}
	if s.parentheses() {
		code += "()"
	}
	return code
}
