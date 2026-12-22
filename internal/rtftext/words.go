package rtftext

// Words holds the control words that stand for a character (RTF 1.9.1,
// "Special Characters"). The page and column breaks and the line break are
// given as the characters a plain text would have.
var Words = map[string]string{"tab": "\t", "line": "\n", "lquote": "\u2018", "rquote": "\u2019",
	"ldblquote": "\u201c", "rdblquote": "\u201d", "bullet": "\u2022", "endash": "\u2013", "emdash": "\u2014",
	"emspace": "\u2003", "enspace": "\u2002", "qmspace": "\u2005", "zwj": "\u200d", "zwnj": "\u200c",
	"ltrmark": "\u200e", "rtlmark": "\u200f", "zwbo": "\u200b", "zwnbo": "\ufeff"}

// Symbols holds the control symbols that stand for a character.
var Symbols = map[string]string{"\\": "\\", "{": "{", "}": "}", "~": "\u00a0", "-": "\u00ad", "_": "\u2011"}
