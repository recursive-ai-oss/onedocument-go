package rtfdoc

import "strings"

// languages are the tags of the Windows language identifiers that \lang uses
// ([MS-LCID]).
var languages = map[int]string{
	1025: "ar-SA", 1026: "bg-BG", 1027: "ca-ES", 1028: "zh-TW", 1029: "cs-CZ", 1030: "da-DK", 1031: "de-DE", 1032: "el-GR",
	1033: "en-US", 1034: "es-ES_tradnl", 1035: "fi-FI", 1036: "fr-FR", 1037: "he-IL", 1038: "hu-HU", 1039: "is-IS",
	1040: "it-IT", 1041: "ja-JP", 1042: "ko-KR", 1043: "nl-NL", 1044: "nb-NO", 1045: "pl-PL", 1046: "pt-BR", 1048: "ro-RO",
	1049: "ru-RU", 1050: "hr-HR", 1051: "sk-SK", 1052: "sq-AL", 1053: "sv-SE", 1054: "th-TH", 1055: "tr-TR", 1056: "ur-PK",
	1057: "id-ID", 1058: "uk-UA", 1059: "be-BY", 1060: "sl-SI", 1061: "et-EE", 1062: "lv-LV", 1063: "lt-LT", 1065: "fa-IR",
	1066: "vi-VN", 1067: "hy-AM", 1069: "eu-ES", 1071: "mk-MK", 1078: "af-ZA", 1079: "ka-GE", 1081: "hi-IN", 1086: "ms-MY",
	1087: "kk-KZ", 1089: "sw-KE", 1091: "uz-Latn-UZ", 1093: "bn-IN", 1094: "pa-IN", 1095: "gu-IN", 1097: "ta-IN",
	1098: "te-IN", 1099: "kn-IN", 1100: "ml-IN", 1102: "mr-IN", 1106: "cy-GB", 1110: "gl-ES", 2049: "ar-IQ", 2052: "zh-CN",
	2055: "de-CH", 2057: "en-GB", 2058: "es-MX", 2060: "fr-BE", 2064: "it-CH", 2067: "nl-BE", 2068: "nn-NO", 2070: "pt-PT",
	2074: "sr-Latn-CS", 2077: "sv-FI", 3073: "ar-EG", 3076: "zh-HK", 3079: "de-AT", 3081: "en-AU", 3082: "es-ES",
	3084: "fr-CA", 3098: "sr-Cyrl-CS", 4097: "ar-LY", 4100: "zh-SG", 4103: "de-LU", 4105: "en-CA", 4108: "fr-CH",
	5121: "ar-DZ", 5129: "en-NZ", 5132: "fr-LU", 6145: "ar-MA", 6153: "en-IE", 7169: "ar-TN", 7177: "en-ZA",
	9226: "es-CO", 10250: "es-PE", 11274: "es-AR", 13322: "es-CL", 14337: "ar-AE", 16393: "en-IN",
}

func language(id int) string {
	tag, _, _ := strings.Cut(languages[id], "_")
	return tag
}

func languageID(tag string) int {
	best := 0
	for id, t := range languages {
		t, _, _ = strings.Cut(t, "_")
		if strings.EqualFold(t, tag) && (best == 0 || id < best) && id != 1034 {
			best = id
		}
	}
	return best
}
