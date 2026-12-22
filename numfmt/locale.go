package numfmt

import (
	"strings"
	"sync"
)

// Locale holds what formatting takes from the user's regional settings. Get
// one from [LocaleByName] or [LocaleByID] and change the fields that differ.
type Locale struct {
	Name string // language tag, such as "de-DE"
	LCID uint16 // Windows locale identifier, such as 0x407

	Decimal string // decimal separator
	Group   string // thousands separator

	Currency      string // currency symbol, used by the built-in formats
	CurrencyAfter bool   // the symbol follows the amount

	Months      [12]string // January first
	MonthsShort [12]string
	Days        [7]string // Sunday first
	DaysShort   [7]string
	AM, PM      string

	ShortDate string // format code of the short date, built-in format 14
	LongDate  string // format code of the system long date, [$-F800]
	LongTime  string // format code of the system time, [$-F400]
}

// LocaleByName returns a copy of the built-in locale with the given language
// tag, compared without case. A tag with an unknown region, or none, gives the
// language's first locale. It reports false for an unknown language.
func LocaleByName(name string) (*Locale, bool) {
	return clone(builtinByName(name))
}

// LocaleByID returns a copy of the built-in locale with the given Windows
// locale identifier, or else of one with the same primary language. It reports
// false for an unknown language.
func LocaleByID(lcid uint16) (*Locale, bool) {
	return clone(builtinByID(lcid))
}

func clone(l *Locale) (*Locale, bool) {
	if l == nil {
		return nil, false
	}
	c := *l
	return &c, true
}

func builtinByName(name string) *Locale {
	for _, l := range locales {
		if strings.EqualFold(l.Name, name) {
			return l
		}
	}
	lang, _, _ := strings.Cut(name, "-")
	for _, l := range locales {
		if own, _, _ := strings.Cut(l.Name, "-"); strings.EqualFold(own, lang) {
			return l
		}
	}
	return nil
}

func builtinByID(lcid uint16) *Locale {
	for _, l := range locales {
		if l.LCID == lcid {
			return l
		}
	}
	if traditionalChinese(lcid) {
		return builtinByID(0x404)
	}
	for _, l := range locales {
		if l.LCID&0x3ff == lcid&0x3ff {
			return l
		}
	}
	return nil
}

// systemFormats caches the parsed system date and time patterns, which number
// a few per locale in use.
var systemFormats struct {
	sync.RWMutex
	m map[string]*Format
}

func systemFormat(code string) *Format {
	systemFormats.RLock()
	f := systemFormats.m[code]
	systemFormats.RUnlock()
	if f != nil {
		return f
	}
	f, err := Parse(code)
	if err != nil {
		return nil
	}
	systemFormats.Lock()
	defer systemFormats.Unlock()
	if systemFormats.m == nil {
		systemFormats.m = make(map[string]*Format)
	}
	if len(systemFormats.m) < 128 {
		systemFormats.m[code] = f
	}
	return f
}
