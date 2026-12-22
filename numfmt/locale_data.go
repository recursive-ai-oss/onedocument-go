// The month, weekday and AM/PM words are the ones desktop Excel 16.0.20527
// displays under each locale tag.

package numfmt

var locales = []*Locale{&enUS, &enGB, &deDE, &frFR, &esES, &itIT, &ptBR, &nlNL, &ruRU, &jaJP, &zhCN, &zhTW, &koKR, &thTH, &huHU, &daDK, &nbNO, &svSE, &fiFI, &ltLT, &plPL, &csCZ, &trTR, &dvMV, &enIN}

var enUS = Locale{
	Name: "en-US", LCID: 0x409,
	Decimal: ".", Group: ",",
	Currency:    "$",
	Months:      [12]string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"},
	MonthsShort: [12]string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"},
	Days:        [7]string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"},
	DaysShort:   [7]string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"},
	AM:          "AM", PM: "PM",
	ShortDate: "m/d/yyyy", LongDate: "dddd, mmmm d, yyyy", LongTime: "h:mm:ss AM/PM",
}

var enGB = Locale{
	Name: "en-GB", LCID: 0x809,
	Decimal: ".", Group: ",",
	Currency:    "£",
	Months:      [12]string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"},
	MonthsShort: [12]string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"},
	Days:        [7]string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"},
	DaysShort:   [7]string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"},
	AM:          "AM", PM: "PM",
	ShortDate: "dd/mm/yyyy", LongDate: "dd mmmm yyyy", LongTime: "hh:mm:ss",
}

var deDE = Locale{
	Name: "de-DE", LCID: 0x407,
	Decimal: ",", Group: ".",
	Currency: "€", CurrencyAfter: true,
	Months:      [12]string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"},
	MonthsShort: [12]string{"Jan", "Feb", "Mrz", "Apr", "Mai", "Jun", "Jul", "Aug", "Sep", "Okt", "Nov", "Dez"},
	Days:        [7]string{"Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag"},
	DaysShort:   [7]string{"So", "Mo", "Di", "Mi", "Do", "Fr", "Sa"},
	AM:          "AM", PM: "PM",
	ShortDate: "dd.mm.yyyy", LongDate: "dddd, d. mmmm yyyy", LongTime: "hh:mm:ss",
}

var frFR = Locale{
	Name: "fr-FR", LCID: 0x40c,
	Decimal: ",", Group: "\u202f",
	Currency: "€", CurrencyAfter: true,
	Months:      [12]string{"janvier", "février", "mars", "avril", "mai", "juin", "juillet", "août", "septembre", "octobre", "novembre", "décembre"},
	MonthsShort: [12]string{"janv.", "févr.", "mars", "avr.", "mai", "juin", "juil.", "août", "sept.", "oct.", "nov.", "déc."},
	Days:        [7]string{"dimanche", "lundi", "mardi", "mercredi", "jeudi", "vendredi", "samedi"},
	DaysShort:   [7]string{"dim.", "lun.", "mar.", "mer.", "jeu.", "ven.", "sam."},
	AM:          "AM", PM: "PM",
	ShortDate: "dd/mm/yyyy", LongDate: "dddd d mmmm yyyy", LongTime: "hh:mm:ss",
}

var esES = Locale{
	Name: "es-ES", LCID: 0xc0a,
	Decimal: ",", Group: ".",
	Currency: "€", CurrencyAfter: true,
	Months:      [12]string{"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"},
	MonthsShort: [12]string{"ene.", "feb.", "mar.", "abr.", "may.", "jun.", "jul.", "ago.", "sep.", "oct.", "nov.", "dic."},
	Days:        [7]string{"domingo", "lunes", "martes", "miércoles", "jueves", "viernes", "sábado"},
	DaysShort:   [7]string{"do.", "lu.", "ma.", "mi.", "ju.", "vi.", "sá."},
	AM:          "AM", PM: "PM",
	ShortDate: "dd/mm/yyyy", LongDate: "dddd, d \"de\" mmmm \"de\" yyyy", LongTime: "h:mm:ss",
}

var itIT = Locale{
	Name: "it-IT", LCID: 0x410,
	Decimal: ",", Group: ".",
	Currency: "€", CurrencyAfter: true,
	Months:      [12]string{"gennaio", "febbraio", "marzo", "aprile", "maggio", "giugno", "luglio", "agosto", "settembre", "ottobre", "novembre", "dicembre"},
	MonthsShort: [12]string{"gen", "feb", "mar", "apr", "mag", "giu", "lug", "ago", "set", "ott", "nov", "dic"},
	Days:        [7]string{"domenica", "lunedì", "martedì", "mercoledì", "giovedì", "venerdì", "sabato"},
	DaysShort:   [7]string{"dom", "lun", "mar", "mer", "gio", "ven", "sab"},
	AM:          "AM", PM: "PM",
	ShortDate: "dd/mm/yyyy", LongDate: "dddd d mmmm yyyy", LongTime: "hh:mm:ss",
}

var ptBR = Locale{
	Name: "pt-BR", LCID: 0x416,
	Decimal: ",", Group: ".",
	Currency:    "R$",
	Months:      [12]string{"janeiro", "fevereiro", "março", "abril", "maio", "junho", "julho", "agosto", "setembro", "outubro", "novembro", "dezembro"},
	MonthsShort: [12]string{"jan", "fev", "mar", "abr", "mai", "jun", "jul", "ago", "set", "out", "nov", "dez"},
	Days:        [7]string{"domingo", "segunda-feira", "terça-feira", "quarta-feira", "quinta-feira", "sexta-feira", "sábado"},
	DaysShort:   [7]string{"dom", "seg", "ter", "qua", "qui", "sex", "sáb"},
	AM:          "AM", PM: "PM",
	ShortDate: "dd/mm/yyyy", LongDate: "dddd, d \"de\" mmmm \"de\" yyyy", LongTime: "hh:mm:ss",
}

var nlNL = Locale{
	Name: "nl-NL", LCID: 0x413,
	Decimal: ",", Group: ".",
	Currency:    "€",
	Months:      [12]string{"januari", "februari", "maart", "april", "mei", "juni", "juli", "augustus", "september", "oktober", "november", "december"},
	MonthsShort: [12]string{"jan", "feb", "mrt", "apr", "mei", "jun", "jul", "aug", "sep", "okt", "nov", "dec"},
	Days:        [7]string{"zondag", "maandag", "dinsdag", "woensdag", "donderdag", "vrijdag", "zaterdag"},
	DaysShort:   [7]string{"zo", "ma", "di", "wo", "do", "vr", "za"},
	AM:          "AM", PM: "PM",
	ShortDate: "d-m-yyyy", LongDate: "dddd d mmmm yyyy", LongTime: "hh:mm:ss",
}

var ruRU = Locale{
	Name: "ru-RU", LCID: 0x419,
	Decimal: ",", Group: "\u00a0",
	Currency: "₽", CurrencyAfter: true,
	Months:      [12]string{"Январь", "Февраль", "Март", "Апрель", "Май", "Июнь", "Июль", "Август", "Сентябрь", "Октябрь", "Ноябрь", "Декабрь"},
	MonthsShort: [12]string{"янв", "фев", "мар", "апр", "май", "июн", "июл", "авг", "сен", "окт", "ноя", "дек"},
	Days:        [7]string{"воскресенье", "понедельник", "вторник", "среда", "четверг", "пятница", "суббота"},
	DaysShort:   [7]string{"Вс", "Пн", "Вт", "Ср", "Чт", "Пт", "Сб"},
	AM:          "AM", PM: "PM",
	ShortDate: "dd.mm.yyyy", LongDate: "d mmmm yyyy \"г.\"", LongTime: "h:mm:ss",
}

var jaJP = Locale{
	Name: "ja-JP", LCID: 0x411,
	Decimal: ".", Group: ",",
	Currency:    "¥",
	Months:      [12]string{"1月", "2月", "3月", "4月", "5月", "6月", "7月", "8月", "9月", "10月", "11月", "12月"},
	MonthsShort: [12]string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12"},
	Days:        [7]string{"日曜日", "月曜日", "火曜日", "水曜日", "木曜日", "金曜日", "土曜日"},
	DaysShort:   [7]string{"日", "月", "火", "水", "木", "金", "土"},
	AM:          "午前", PM: "午後",
	ShortDate: "yyyy/m/d", LongDate: "yyyy\"年\"m\"月\"d\"日\"", LongTime: "h:mm:ss",
}

var zhCN = Locale{
	Name: "zh-CN", LCID: 0x804,
	Decimal: ".", Group: ",",
	Currency:    "¥",
	Months:      [12]string{"一月", "二月", "三月", "四月", "五月", "六月", "七月", "八月", "九月", "十月", "十一月", "十二月"},
	MonthsShort: [12]string{"1月", "2月", "3月", "4月", "5月", "6月", "7月", "8月", "9月", "10月", "11月", "12月"},
	Days:        [7]string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"},
	DaysShort:   [7]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"},
	AM:          "上午", PM: "下午",
	ShortDate: "yyyy/m/d", LongDate: "yyyy\"年\"m\"月\"d\"日\"", LongTime: "h:mm:ss",
}

var zhTW = Locale{
	Name: "zh-TW", LCID: 0x404,
	Decimal: ".", Group: ",",
	Currency:    "NT$",
	Months:      [12]string{"一月", "二月", "三月", "四月", "五月", "六月", "七月", "八月", "九月", "十月", "十一月", "十二月"},
	MonthsShort: [12]string{"一月", "二月", "三月", "四月", "五月", "六月", "七月", "八月", "九月", "十月", "十一月", "十二月"},
	Days:        [7]string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"},
	DaysShort:   [7]string{"週日", "週一", "週二", "週三", "週四", "週五", "週六"},
	AM:          "上午", PM: "下午",
	ShortDate: "yyyy/m/d", LongDate: "yyyy\"年\"m\"月\"d\"日\"", LongTime: "AM/PM hh:mm:ss",
}

var koKR = Locale{
	Name: "ko-KR", LCID: 0x412,
	Decimal: ".", Group: ",",
	Currency:    "₩",
	Months:      [12]string{"1월", "2월", "3월", "4월", "5월", "6월", "7월", "8월", "9월", "10월", "11월", "12월"},
	MonthsShort: [12]string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12"},
	Days:        [7]string{"일요일", "월요일", "화요일", "수요일", "목요일", "금요일", "토요일"},
	DaysShort:   [7]string{"일", "월", "화", "수", "목", "금", "토"},
	AM:          "오전", PM: "오후",
	ShortDate: "yyyy-mm-dd", LongDate: "yyyy\"년\" m\"월\" d\"일\" dddd", LongTime: "AM/PM h:mm:ss",
}

var thTH = Locale{
	Name: "th-TH", LCID: 0x41e,
	Decimal: ".", Group: ",",
	Currency:    "฿",
	Months:      [12]string{"มกราคม", "กุมภาพันธ์", "มีนาคม", "เมษายน", "พฤษภาคม", "มิถุนายน", "กรกฎาคม", "สิงหาคม", "กันยายน", "ตุลาคม", "พฤศจิกายน", "ธันวาคม"},
	MonthsShort: [12]string{"ม.ค.", "ก.พ.", "มี.ค.", "เม.ย.", "พ.ค.", "มิ.ย.", "ก.ค.", "ส.ค.", "ก.ย.", "ต.ค.", "พ.ย.", "ธ.ค."},
	Days:        [7]string{"อาทิตย์", "จันทร์", "อังคาร", "พุธ", "พฤหัสบดี", "ศุกร์", "เสาร์"},
	DaysShort:   [7]string{"อา.", "จ.", "อ.", "พ.", "พฤ.", "ศ.", "ส."},
	AM:          "AM", PM: "PM",
	ShortDate: "d/m/yyyy", LongDate: "d mmmm yyyy", LongTime: "h:mm:ss",
}

var huHU = Locale{
	Name: "hu-HU", LCID: 0x40e,
	Decimal: ",", Group: "\u00a0",
	Currency: "Ft", CurrencyAfter: true,
	Months:      [12]string{"január", "február", "március", "április", "május", "június", "július", "augusztus", "szeptember", "október", "november", "december"},
	MonthsShort: [12]string{"jan.", "febr.", "márc.", "ápr.", "máj.", "jún.", "júl.", "aug.", "szept.", "okt.", "nov.", "dec."},
	Days:        [7]string{"vasárnap", "hétfő", "kedd", "szerda", "csütörtök", "péntek", "szombat"},
	DaysShort:   [7]string{"V", "H", "K", "Sze", "Cs", "P", "Szo"},
	AM:          "de.", PM: "du.",
	ShortDate: "yyyy. mm. dd.", LongDate: "yyyy. mmmm d., dddd", LongTime: "h:mm:ss",
}

var daDK = Locale{
	Name: "da-DK", LCID: 0x406,
	Decimal: ",", Group: ".",
	Currency: "kr.", CurrencyAfter: true,
	Months:      [12]string{"januar", "februar", "marts", "april", "maj", "juni", "juli", "august", "september", "oktober", "november", "december"},
	MonthsShort: [12]string{"jan", "feb", "mar", "apr", "maj", "jun", "jul", "aug", "sep", "okt", "nov", "dec"},
	Days:        [7]string{"søndag", "mandag", "tirsdag", "onsdag", "torsdag", "fredag", "lørdag"},
	DaysShort:   [7]string{"sø", "ma", "ti", "on", "to", "fr", "lø"},
	AM:          "AM", PM: "PM",
	ShortDate: "dd-mm-yyyy", LongDate: "d. mmmm yyyy", LongTime: "hh:mm:ss",
}

var nbNO = Locale{
	Name: "nb-NO", LCID: 0x414,
	Decimal: ",", Group: "\u00a0",
	Currency: "kr", CurrencyAfter: true,
	Months:      [12]string{"januar", "februar", "mars", "april", "mai", "juni", "juli", "august", "september", "oktober", "november", "desember"},
	MonthsShort: [12]string{"jan", "feb", "mar", "apr", "mai", "jun", "jul", "aug", "sep", "okt", "nov", "des"},
	Days:        [7]string{"søndag", "mandag", "tirsdag", "onsdag", "torsdag", "fredag", "lørdag"},
	DaysShort:   [7]string{"søn", "man", "tir", "ons", "tor", "fre", "lør"},
	AM:          "a.m.", PM: "p.m.",
	ShortDate: "dd.mm.yyyy", LongDate: "dddd d. mmmm yyyy", LongTime: "hh:mm:ss",
}

var svSE = Locale{
	Name: "sv-SE", LCID: 0x41d,
	Decimal: ",", Group: "\u00a0",
	Currency: "kr", CurrencyAfter: true,
	Months:      [12]string{"januari", "februari", "mars", "april", "maj", "juni", "juli", "augusti", "september", "oktober", "november", "december"},
	MonthsShort: [12]string{"jan", "feb", "mar", "apr", "maj", "jun", "jul", "aug", "sep", "okt", "nov", "dec"},
	Days:        [7]string{"söndag", "måndag", "tisdag", "onsdag", "torsdag", "fredag", "lördag"},
	DaysShort:   [7]string{"sön", "mån", "tis", "ons", "tor", "fre", "lör"},
	AM:          "AM", PM: "PM",
	ShortDate: "yyyy-mm-dd", LongDate: "\"den \"d mmmm yyyy", LongTime: "hh:mm:ss",
}

var fiFI = Locale{
	Name: "fi-FI", LCID: 0x40b,
	Decimal: ",", Group: "\u00a0",
	Currency: "€", CurrencyAfter: true,
	Months:      [12]string{"tammikuu", "helmikuu", "maaliskuu", "huhtikuu", "toukokuu", "kesäkuu", "heinäkuu", "elokuu", "syyskuu", "lokakuu", "marraskuu", "joulukuu"},
	MonthsShort: [12]string{"tammi", "helmi", "maalis", "huhti", "touko", "kesä", "heinä", "elo", "syys", "loka", "marras", "joulu"},
	Days:        [7]string{"sunnuntai", "maanantai", "tiistai", "keskiviikko", "torstai", "perjantai", "lauantai"},
	DaysShort:   [7]string{"su", "ma", "ti", "ke", "to", "pe", "la"},
	AM:          "ap.", PM: "ip.",
	ShortDate: "d.m.yyyy", LongDate: "dddd d. mmmm yyyy", LongTime: "h.mm.ss",
}

var ltLT = Locale{
	Name: "lt-LT", LCID: 0x427,
	Decimal: ",", Group: "\u00a0",
	Currency: "€", CurrencyAfter: true,
	Months:      [12]string{"sausis", "vasaris", "kovas", "balandis", "gegužė", "birželis", "liepa", "rugpjūtis", "rugsėjis", "spalis", "lapkritis", "gruodis"},
	MonthsShort: [12]string{"saus.", "vas.", "kov.", "bal.", "geg.", "birž.", "liep.", "rugp.", "rugs.", "spal.", "lapkr.", "gruod."},
	Days:        [7]string{"sekmadienis", "pirmadienis", "antradienis", "trečiadienis", "ketvirtadienis", "penktadienis", "šeštadienis"},
	DaysShort:   [7]string{"sk", "pr", "an", "tr", "kt", "pn", "št"},
	AM:          "priešpiet", PM: "popiet",
	ShortDate: "yyyy-mm-dd", LongDate: "yyyy \"m.\" mmmm d \"d.\", dddd", LongTime: "hh:mm:ss",
}

var plPL = Locale{
	Name: "pl-PL", LCID: 0x415,
	Decimal: ",", Group: "\u00a0",
	Currency: "zł", CurrencyAfter: true,
	Months:      [12]string{"styczeń", "luty", "marzec", "kwiecień", "maj", "czerwiec", "lipiec", "sierpień", "wrzesień", "październik", "listopad", "grudzień"},
	MonthsShort: [12]string{"sty", "lut", "mar", "kwi", "maj", "cze", "lip", "sie", "wrz", "paź", "lis", "gru"},
	Days:        [7]string{"niedziela", "poniedziałek", "wtorek", "środa", "czwartek", "piątek", "sobota"},
	DaysShort:   [7]string{"niedz.", "pon.", "wt.", "śr.", "czw.", "pt.", "sob."},
	AM:          "AM", PM: "PM",
	ShortDate: "dd.mm.yyyy", LongDate: "d mmmm yyyy", LongTime: "hh:mm:ss",
}

var csCZ = Locale{
	Name: "cs-CZ", LCID: 0x405,
	Decimal: ",", Group: "\u00a0",
	Currency: "Kč", CurrencyAfter: true,
	Months:      [12]string{"leden", "únor", "březen", "duben", "květen", "červen", "červenec", "srpen", "září", "říjen", "listopad", "prosinec"},
	MonthsShort: [12]string{"I", "II", "III", "IV", "V", "VI", "VII", "VIII", "IX", "X", "XI", "XII"},
	Days:        [7]string{"neděle", "pondělí", "úterý", "středa", "čtvrtek", "pátek", "sobota"},
	DaysShort:   [7]string{"ne", "po", "út", "st", "čt", "pá", "so"},
	AM:          "dop.", PM: "odp.",
	ShortDate: "dd.mm.yyyy", LongDate: "dddd d. mmmm yyyy", LongTime: "h:mm:ss",
}

var trTR = Locale{
	Name: "tr-TR", LCID: 0x41f,
	Decimal: ",", Group: ".",
	Currency:    "₺",
	Months:      [12]string{"Ocak", "Şubat", "Mart", "Nisan", "Mayıs", "Haziran", "Temmuz", "Ağustos", "Eylül", "Ekim", "Kasım", "Aralık"},
	MonthsShort: [12]string{"Oca", "Şub", "Mar", "Nis", "May", "Haz", "Tem", "Ağu", "Eyl", "Eki", "Kas", "Ara"},
	Days:        [7]string{"Pazar", "Pazartesi", "Salı", "Çarşamba", "Perşembe", "Cuma", "Cumartesi"},
	DaysShort:   [7]string{"Paz", "Pzt", "Sal", "Çar", "Per", "Cum", "Cmt"},
	AM:          "ÖÖ", PM: "ÖS",
	ShortDate: "d.mm.yyyy", LongDate: "d mmmm yyyy dddd", LongTime: "hh:mm:ss",
}

var dvMV = Locale{
	Name: "dv-MV", LCID: 0x465,
	Decimal: ".", Group: ",",
	Currency: "ރ.", CurrencyAfter: true,
	Months:      [12]string{"ޖަނަވަރީ", "ފެބްރުއަރީ", "މާރޗް", "އޭޕްރިލް", "މެއި", "ޖޫން", "ޖުލައި", "އޮގަސްޓް", "ސެޕްޓެމްބަރ", "އޮކްޓޯބަރ", "ނޮވެމްބަރ", "ޑިސެމްބަރ"},
	MonthsShort: [12]string{"ޖަނަވަރީ", "ފެބްރުއަރީ", "މާރޗް", "އޭޕްރިލް", "މެއި", "ޖޫން", "ޖުލައި", "އޮގަސްޓް", "ސެޕްޓެމްބަރ", "އޮކްޓޯބަރ", "ނޮވެމްބަރ", "ޑިސެމްބަރ"},
	Days:        [7]string{"އާދީއްތަ", "ހޯމަ", "އަންގާރަ", "ބުދަ", "ބުރާސްފަތި", "ހުކުރު", "ހޮނިހިރު"},
	DaysShort:   [7]string{"އާދީއްތަ", "ހޯމަ", "އަންގާރަ", "ބުދަ", "ބުރާސްފަތި", "ހުކުރު", "ހޮނިހިރު"},
	AM:          "މކ", PM: "މފ",
	ShortDate: "dd/mm/yyyy", LongDate: "dd mmmm yyyy", LongTime: "hh:mm:ss",
}

var enIN = Locale{
	Name: "en-IN", LCID: 0x4009,
	Decimal: ".", Group: ",",
	Currency:    "₹",
	Months:      [12]string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"},
	MonthsShort: [12]string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"},
	Days:        [7]string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"},
	DaysShort:   [7]string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"},
	AM:          "AM", PM: "PM",
	ShortDate: "dd-mm-yyyy", LongDate: "dd mmmm yyyy", LongTime: "hh:mm:ss",
}
