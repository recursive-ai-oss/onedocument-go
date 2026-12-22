package calc

import "math"

// CONVERT. The factors are the standard definitions of the units (NIST Special
// Publication 811, appendix B). Where a constant has since been measured again,
// Excel keeps the older value: CODATA 2006 for the atomic mass unit and the
// electron volt, and the astronomical unit of 149,597,870,691 m in the parsec.

type unitKind uint8

const (
	unitMass unitKind = iota + 1
	unitLength
	unitDuration
	unitPressure
	unitForce
	unitEnergy
	unitPower
	unitMagnetism
	unitTemperature
	unitVolume
	unitArea
	unitInformation
	unitSpeed
)

type unit struct {
	kind unitKind
	// factor is the size in the base unit of the kind.
	factor float64
	// prefix is the power to which a metric prefix is raised: 0 when the
	// unit takes none, 2 for a square and 3 for a cubed metre.
	prefix int
}

const (
	inch          = 0.0254
	foot          = 0.3048
	yard          = 0.9144
	mile          = 1609.344
	nauticalMile  = 1852.0
	lightYear     = 9460730472580800.0
	point         = inch / 72
	standardPound = 453.59237
)

func squared(x float64) float64 { return float64(x * x) }
func cubed(x float64) float64   { return float64(float64(x*x) * x) }

var units = map[string]unit{
	// Mass in grams.
	"g": {unitMass, 1, 1}, "sg": {unitMass, 14593.902937206364, 0}, "lbm": {unitMass, standardPound, 0}, "u": {unitMass, 1.660538782e-24, 1},
	"ozm": {unitMass, standardPound / 16, 0}, "grain": {unitMass, 0.06479891, 0}, "cwt": {unitMass, 100 * standardPound, 0}, "shweight": {unitMass, 100 * standardPound, 0},
	"uk_cwt": {unitMass, 112 * standardPound, 0}, "lcwt": {unitMass, 112 * standardPound, 0}, "hweight": {unitMass, 112 * standardPound, 0},
	"stone": {unitMass, 14 * standardPound, 0}, "ton": {unitMass, 2000 * standardPound, 0},
	"uk_ton": {unitMass, 2240 * standardPound, 0}, "LTON": {unitMass, 2240 * standardPound, 0}, "brton": {unitMass, 2240 * standardPound, 0},

	// Length in metres.
	"m": {unitLength, 1, 1}, "mi": {unitLength, mile, 0}, "Nmi": {unitLength, nauticalMile, 0}, "in": {unitLength, inch, 0}, "ft": {unitLength, foot, 0},
	"yd": {unitLength, yard, 0}, "ang": {unitLength, 1e-10, 1}, "ell": {unitLength, 45 * inch, 0}, "ly": {unitLength, lightYear, 1},
	"parsec": {unitLength, 3.0856775812815532e16, 1}, "pc": {unitLength, 3.0856775812815532e16, 1},
	"Picapt": {unitLength, point, 0}, "Pica": {unitLength, point, 0}, "pica": {unitLength, inch / 6, 0}, "survey_mi": {unitLength, 6336000.0 / 3937, 0},

	// Time in seconds.
	"yr": {unitDuration, 365.25 * 86400, 0}, "day": {unitDuration, 86400, 0}, "d": {unitDuration, 86400, 0}, "hr": {unitDuration, 3600, 0},
	"mn": {unitDuration, 60, 0}, "min": {unitDuration, 60, 0}, "sec": {unitDuration, 1, 1}, "s": {unitDuration, 1, 1},

	// Pressure in pascals.
	"Pa": {unitPressure, 1, 1}, "p": {unitPressure, 1, 1}, "atm": {unitPressure, 101325, 1}, "at": {unitPressure, 101325, 1},
	"mmHg": {unitPressure, 133.322, 1}, "psi": {unitPressure, 6894.757293168361, 0}, "Torr": {unitPressure, 101325.0 / 760, 0},

	// Force in newtons.
	"N": {unitForce, 1, 1}, "dyn": {unitForce, 1e-5, 1}, "dy": {unitForce, 1e-5, 1}, "lbf": {unitForce, 4.4482216152605, 0}, "pond": {unitForce, 0.00980665, 1},

	// Energy in joules.
	"J": {unitEnergy, 1, 1}, "e": {unitEnergy, 1e-7, 1}, "c": {unitEnergy, 4.184, 1}, "cal": {unitEnergy, 4.1868, 1},
	"eV": {unitEnergy, 1.602176487e-19, 1}, "ev": {unitEnergy, 1.602176487e-19, 1},
	"HPh": {unitEnergy, 2684519.537696173, 0}, "hh": {unitEnergy, 2684519.537696173, 0}, "Wh": {unitEnergy, 3600, 1}, "wh": {unitEnergy, 3600, 1},
	"flb": {unitEnergy, 1.3558179483314003, 0}, "BTU": {unitEnergy, 1055.05585262, 0}, "btu": {unitEnergy, 1055.05585262, 0},

	// Power in watts.
	"HP": {unitPower, 745.6998715822701, 0}, "h": {unitPower, 745.6998715822701, 0}, "PS": {unitPower, 735.49875, 0},
	"W": {unitPower, 1, 1}, "w": {unitPower, 1, 1},

	// Magnetism in teslas.
	"T": {unitMagnetism, 1, 1}, "ga": {unitMagnetism, 1e-4, 1},

	// Temperature; see celsius.
	"C": {unitTemperature, 0, 0}, "cel": {unitTemperature, 0, 0}, "F": {unitTemperature, 0, 0}, "fah": {unitTemperature, 0, 0},
	"K": {unitTemperature, 0, 1}, "kel": {unitTemperature, 0, 1}, "Rank": {unitTemperature, 0, 0}, "Reau": {unitTemperature, 0, 0},

	// Volume in litres.
	"tsp": {unitVolume, 0.00492892159375, 0}, "tspm": {unitVolume, 0.005, 0}, "tbs": {unitVolume, 0.01478676478125, 0},
	"oz": {unitVolume, 0.0295735295625, 0}, "cup": {unitVolume, 0.2365882365, 0}, "pt": {unitVolume, 0.473176473, 0}, "us_pt": {unitVolume, 0.473176473, 0},
	"uk_pt": {unitVolume, 0.56826125, 0}, "qt": {unitVolume, 0.946352946, 0}, "uk_qt": {unitVolume, 1.1365225, 0},
	"gal": {unitVolume, 3.785411784, 0}, "uk_gal": {unitVolume, 4.54609, 0},
	"l": {unitVolume, 1, 1}, "L": {unitVolume, 1, 1}, "lt": {unitVolume, 1, 1},
	"barrel": {unitVolume, 158.987294928, 0}, "bushel": {unitVolume, 35.23907016688, 0},
	"GRT": {unitVolume, 2831.6846592, 0}, "regton": {unitVolume, 2831.6846592, 0}, "MTON": {unitVolume, 1132.67386368, 0},

	// Area in square metres.
	"uk_acre": {unitArea, 4046.8564224, 0}, "us_acre": {unitArea, 4046.872609874252, 0}, "ar": {unitArea, 100, 1},
	"ha": {unitArea, 10000, 0}, "Morgen": {unitArea, 2500, 0},

	// Information in bits.
	"bit": {unitInformation, 1, 1}, "byte": {unitInformation, 8, 1},

	// Speed in metres per second.
	"admkn": {unitSpeed, 6080 * foot / 3600, 0}, "kn": {unitSpeed, nauticalMile / 3600, 0},
	"m/h": {unitSpeed, 1.0 / 3600, 1}, "m/hr": {unitSpeed, 1.0 / 3600, 1}, "m/s": {unitSpeed, 1, 1}, "m/sec": {unitSpeed, 1, 1},
	"mph": {unitSpeed, 0.44704, 0},
}

// The squares and cubes of the lengths, written "ft2" or "ft^2".
func init() {
	for name, size := range map[string]float64{
		"ang": 1e-10, "ft": foot, "in": inch, "ly": lightYear, "m": 1, "mi": mile, "Nmi": nauticalMile,
		"Picapt": point, "Pica": point, "yd": yard,
	} {
		metric2, metric3 := 0, 0
		if name == "m" || name == "ang" || name == "ly" {
			metric2, metric3 = 2, 3
		}
		for _, mark := range []string{"", "^"} {
			units[name+mark+"2"] = unit{unitArea, squared(size), metric2}
			units[name+mark+"3"] = unit{unitVolume, float64(cubed(size) * 1000), metric3}
		}
	}
}

var metricPrefixes = map[string]float64{
	"Y": 1e24, "Z": 1e21, "E": 1e18, "P": 1e15, "T": 1e12, "G": 1e9, "M": 1e6, "k": 1e3, "h": 1e2, "da": 1e1, "e": 1e1,
	"d": 1e-1, "c": 1e-2, "m": 1e-3, "u": 1e-6, "n": 1e-9, "p": 1e-12, "f": 1e-15, "a": 1e-18, "z": 1e-21, "y": 1e-24,
}

var binaryPrefixes = map[string]float64{
	"Yi": 0x1p80, "Zi": 0x1p70, "Ei": 0x1p60, "Pi": 0x1p50, "Ti": 0x1p40, "Gi": 0x1p30, "Mi": 0x1p20, "ki": 0x1p10,
}

// findUnit reads a unit with its prefix and returns the multiplier that the
// prefix stands for.
func findUnit(name string) (u unit, symbol string, multiplier float64, ok bool) {
	if u, ok = units[name]; ok {
		return u, name, 1, true
	}
	for n := 1; n <= 2 && n < len(name); n++ {
		u, ok = units[name[n:]]
		if !ok || u.prefix == 0 {
			continue
		}
		if m, found := binaryPrefixes[name[:n]]; found && u.kind == unitInformation {
			return u, name[n:], m, true
		}
		if m, found := metricPrefixes[name[:n]]; found {
			p := m
			for range u.prefix - 1 {
				p = float64(p * m)
			}
			return u, name[n:], p, true
		}
	}
	return unit{}, "", 0, false
}

// celsius converts a temperature to degrees Celsius, or from them when back is
// set.
func celsius(symbol string, x float64, back bool) float64 {
	// Each scale is celsius = (x - zero) * size.
	zero, size := 0.0, 1.0
	switch symbol {
	case "K", "kel":
		zero = 273.15
	case "F", "fah":
		zero, size = 32, 5.0/9
	case "Rank":
		zero, size = 491.67, 5.0/9
	case "Reau":
		size = 1.25
	}
	if back {
		return x/size + zero
	}
	return float64((x - zero) * size)
}

func convert(c *Call, args []Value) Value {
	x, code := c.strict(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	var names [2]string
	for i, a := range args[1:] {
		// Anything else is read as text and names no unit.
		name, code := ToText(a)
		if code != 0 {
			return ErrorValue(code)
		}
		names[i] = name
	}
	from, fromSymbol, fromMultiplier, ok1 := findUnit(names[0])
	to, toSymbol, toMultiplier, ok2 := findUnit(names[1])
	if !ok1 || !ok2 || from.kind != to.kind {
		return ErrorValue(ErrorNA)
	}
	if from.kind == unitTemperature {
		if fromSymbol == toSymbol && fromMultiplier == toMultiplier {
			return NumberValue(x)
		}
		// Kelvin and Rankine share their zero, so only the size differs.
		if fromSymbol == "Rank" && (toSymbol == "K" || toSymbol == "kel") {
			return NumberValue(float64(x*fromMultiplier) * 5 / 9 / toMultiplier)
		}
		if toSymbol == "Rank" && (fromSymbol == "K" || fromSymbol == "kel") {
			return NumberValue(float64(x*fromMultiplier) * 9 / 5 / toMultiplier)
		}
		base := celsius(fromSymbol, float64(x*fromMultiplier), false)
		return NumberValue(celsius(toSymbol, base, true) / toMultiplier)
	}
	r := float64(x*float64(from.factor*fromMultiplier)) / float64(to.factor*toMultiplier)
	if math.IsInf(r, 0) {
		return numError
	}
	return NumberValue(r)
}

func init() {
	register(Function{Name: "CONVERT", MinArgs: 3, MaxArgs: 3, HandlesErrors: true, Eval: convert})
}
