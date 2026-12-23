package drawing

import "testing"

// Fills Excel painted with theme colours of its 2023 theme and the tints of its
// colour picker.
func TestSheetTintAsExcel(t *testing.T) {
	tints := [5]float64{-0.499984740745262, -0.249977111117893, 0.3999755851924192, 0.5999938962981048, 0.7999816888943144}
	for base, want := range map[uint32][5]uint32{
		0xFFFFFF: {0x808080, 0xBFBFBF, 0xFFFFFF, 0xFFFFFF, 0xFFFFFF},
		0x000000: {0x000000, 0x000000, 0x666666, 0x999999, 0xCCCCCC},
		0xE8E8E8: {0x747474, 0xADADAD, 0xF0F0F0, 0xF5F5F5, 0xFAFAFA},
		0x0E2841: {0x061320, 0x0B1D2F, 0x2D7DCE, 0x70A8E0, 0xB8D3EF},
		0x156082: {0x0B3040, 0x104861, 0x44B3E1, 0x83CCEB, 0xC0E6F5},
		0xE97132: {0x7E350E, 0xBE5014, 0xF1A983, 0xF7C7AC, 0xFBE2D5},
		0x196B24: {0x0D3512, 0x12501A, 0x47D359, 0x83E28E, 0xC1F0C8},
		0x0F9ED5: {0x074F69, 0x0C769E, 0x61CBF3, 0x94DCF8, 0xCAEDFB},
		0xA02B93: {0x51154A, 0x782170, 0xD86DCD, 0xE49EDD, 0xF2CEEF},
		0x4EA72E: {0x275317, 0x3C7D22, 0x8ED973, 0xB5E6A2, 0xDAF2D0},
	} {
		c := RGB{uint8(base >> 16), uint8(base >> 8), uint8(base)}
		for i, w := range want {
			if got := SheetTint(c, tints[i]); got != (RGB{uint8(w >> 16), uint8(w >> 8), uint8(w)}) {
				t.Errorf("%06X with %v: %s, want %06X", base, tints[i], got.Hex(), w)
			}
		}
	}
}
