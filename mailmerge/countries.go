package mailmerge

// The order of an address in each country, written for this package from the
// sheets that the Universal Postal Union publishes for its members
// (https://www.upu.int, "Addressing in ...") and, for what they leave out, from
// the postal operators: Japan Post (the mark before a postal code), Korea Post
// (the Korean address printing recommendation), Chunghwa Post (the order in
// Taiwan) and Hongkong Post (Post Office Guide 6.1, the order in Chinese).

// country is where the parts of an address go in one country.
type country struct {
	codes string // ISO 3166-1: two letters, three letters and digits, separated by "|"
	names string // the English name, the country's own names and other usual ones
	// lines is the order in Latin and other alphabets, and eastAsian the order
	// of an address written in Chinese, Japanese or Korean, where that differs.
	// Both are formats like those of \f, in which NAME stands for the name.
	lines, eastAsian string
	prefix           string // written before a postal code that is all digits at its start
}

// The orders that several countries share.
const (
	recipient = "<<_NAME_>>\n<<_COMPANY_>>\n"
	street    = recipient + "<<_STREET1_>>\n<<_STREET2_>>\n"

	codeCity     = street + "<<_POSTAL_>><< _CITY_>>"
	cityCode     = street + "<<_CITY_>><< _POSTAL_>>"
	cityOverCode = street + "<<_CITY_>>\n<<_POSTAL_>>"
)

var countries = []country{
	{codes: "US|USA|840", names: "United States|United States of America|America",
		lines: street + "<<_CITY_>><< _STATE_>><< _POSTAL_>>"},
	{codes: "CA|CAN|124", names: "Canada",
		lines: street + "<<_CITY_>><< _STATE_>><< _POSTAL_>>"},
	{codes: "MX|MEX|484", names: "Mexico|México",
		lines: codeCity + "<<, _STATE_>>"},
	{codes: "BR|BRA|076", names: "Brazil|Brasil",
		lines: street + "<<_CITY_>><< – _STATE_>>\n<<_POSTAL_>>"},
	{codes: "AR|ARG|032", names: "Argentina", lines: codeCity},
	{codes: "CL|CHL|152", names: "Chile", lines: codeCity + "\n<<_STATE_>>"},
	{codes: "CO|COL|170", names: "Colombia", lines: cityCode + "\n<<_STATE_>>"},
	{codes: "GB|GBR|826", names: "United Kingdom|UK|Great Britain|United Kingdom of Great Britain and Northern Ireland",
		lines: cityOverCode},
	{codes: "IE|IRL|372", names: "Ireland|Éire",
		lines: street + "<<_CITY_>>\n<<_STATE_>>\n<<_POSTAL_>>"},

	{codes: "AT|AUT|040", names: "Austria|Österreich", lines: codeCity},
	{codes: "BE|BEL|056", names: "Belgium|België|Belgique|Belgien", lines: codeCity},
	{codes: "BG|BGR|100", names: "Bulgaria|България", lines: street + "<<_STATE_>>\n<<_POSTAL_>><< _CITY_>>"},
	{codes: "HR|HRV|191", names: "Croatia|Hrvatska", lines: codeCity, prefix: "HR-"},
	{codes: "CY|CYP|196", names: "Cyprus|Κύπρος|Kıbrıs", lines: codeCity, prefix: "CY-"},
	{codes: "CZ|CZE|203", names: "Czechia|Czech Republic|Česko|Česká republika", lines: codeCity},
	{codes: "DK|DNK|208", names: "Denmark|Danmark", lines: codeCity},
	{codes: "EE|EST|233", names: "Estonia|Eesti", lines: codeCity},
	{codes: "FI|FIN|246", names: "Finland|Suomi", lines: codeCity},
	{codes: "FR|FRA|250", names: "France", lines: codeCity},
	{codes: "DE|DEU|276", names: "Germany|Deutschland", lines: codeCity},
	{codes: "GR|GRC|300", names: "Greece|Ελλάδα|Ελλάς|Hellas", lines: codeCity},
	{codes: "HU|HUN|348", names: "Hungary|Magyarország",
		lines: recipient + "<<_CITY_>>\n<<_STREET1_>>\n<<_STREET2_>>\n<<_POSTAL_>>"},
	{codes: "IT|ITA|380", names: "Italy|Italia", lines: codeCity + "<< _STATE_>>"},
	{codes: "LV|LVA|428", names: "Latvia|Latvija", lines: street + "<<_CITY_>><<, _POSTAL_>>", prefix: "LV-"},
	{codes: "LT|LTU|440", names: "Lithuania|Lietuva", lines: codeCity, prefix: "LT-"},
	{codes: "LU|LUX|442", names: "Luxembourg|Lëtzebuerg|Luxemburg", lines: codeCity, prefix: "L-"},
	{codes: "MT|MLT|470", names: "Malta", lines: cityOverCode},
	{codes: "NL|NLD|528", names: "Netherlands|The Netherlands|Nederland", lines: codeCity},
	{codes: "PL|POL|616", names: "Poland|Polska", lines: codeCity},
	{codes: "PT|PRT|620", names: "Portugal", lines: codeCity},
	{codes: "RO|ROU|642", names: "Romania|România", lines: codeCity},
	{codes: "SK|SVK|703", names: "Slovakia|Slovensko", lines: codeCity},
	{codes: "SI|SVN|705", names: "Slovenia|Slovenija", lines: codeCity},
	{codes: "ES|ESP|724", names: "Spain|España", lines: codeCity + "\n<<_STATE_>>"},
	{codes: "SE|SWE|752", names: "Sweden|Sverige", lines: codeCity},

	{codes: "NO|NOR|578", names: "Norway|Norge|Noreg", lines: codeCity},
	{codes: "CH|CHE|756", names: "Switzerland|Schweiz|Suisse|Svizzera|Svizra", lines: codeCity},
	{codes: "IS|ISL|352", names: "Iceland|Ísland", lines: codeCity},
	{codes: "TR|TUR|792", names: "Turkey|Türkiye", lines: codeCity + "<</_STATE_>>"},
	{codes: "UA|UKR|804", names: "Ukraine|Україна",
		lines: street + "<<_CITY_>>\n<<_STATE_>>\n<<_POSTAL_>>"},
	{codes: "IL|ISR|376", names: "Israel|ישראל", lines: codeCity},
	{codes: "ZA|ZAF|710", names: "South Africa", lines: cityOverCode},

	{codes: "AU|AUS|036", names: "Australia",
		lines: street + "<<_CITY_>><< _STATE_>><< _POSTAL_>>"},
	{codes: "NZ|NZL|554", names: "New Zealand|Aotearoa", lines: cityCode},
	{codes: "IN|IND|356", names: "India|भारत|Bharat",
		lines: street + "<<_CITY_>>\n<<_STATE_>>\n<<_POSTAL_>>"},
	{codes: "SG|SGP|702", names: "Singapore|Singapura|新加坡|சிங்கப்பூர்", lines: cityCode},
	{codes: "MY|MYS|458", names: "Malaysia", lines: codeCity + "\n<<_STATE_>>"},
	{codes: "TH|THA|764", names: "Thailand|ประเทศไทย|ไทย",
		lines: street + "<<_CITY_>><<, _STATE_>>\n<<_POSTAL_>>"},
	{codes: "ID|IDN|360", names: "Indonesia", lines: cityCode},
	{codes: "PH|PHL|608", names: "Philippines|The Philippines|Pilipinas", lines: codeCity + "<<, _STATE_>>"},
	{codes: "VN|VNM|704", names: "Vietnam|Viet Nam|Việt Nam",
		lines: street + "<<_CITY_>><<, _STATE_>><< _POSTAL_>>"},
	{codes: "JP|JPN|392", names: "Japan|日本|日本国",
		lines:     street + "<<_CITY_>><<, _STATE_>>\n<<_POSTAL_>>",
		eastAsian: "<<〒_POSTAL_>>\n<<_STATE_>><<_CITY_>>\n<<_STREET1_>>\n<<_STREET2_>>\n" + recipient},
	{codes: "KR|KOR|410", names: "South Korea|Korea|Republic of Korea|대한민국|한국",
		lines: street + "<<_CITY_>><<, _STATE_>><< _POSTAL_>>",
		eastAsian: "<<_STATE_>><< _CITY_>><< _STREET1_>>\n<<_STREET2_>>\n<<_COMPANY_>>\n<<_NAME_>>\n" +
			"<<_POSTAL_>>"},
	{codes: "CN|CHN|156", names: "China|People's Republic of China|中国|中國",
		lines:     street + "<<_CITY_>>\n<<_POSTAL_>><< _STATE_>>",
		eastAsian: "<<_POSTAL_>>\n<<_STATE_>><<_CITY_>>\n<<_STREET1_>>\n<<_STREET2_>>\n" + recipient},
	{codes: "TW|TWN|158", names: "Taiwan|臺灣|台灣|台湾|中華民國",
		lines:     street + "<<_CITY_>><<, _STATE_>><< _POSTAL_>>",
		eastAsian: "<<_POSTAL_>>\n<<_STATE_>><<_CITY_>>\n<<_STREET1_>>\n<<_STREET2_>>\n" + recipient},
	{codes: "HK|HKG|344", names: "Hong Kong|Hongkong|香港",
		lines:     street + "<<_CITY_>>\n<<_STATE_>>",
		eastAsian: "<<_STATE_>>\n<<_CITY_>><<_STREET1_>>\n<<_STREET2_>>\n" + recipient},
}
