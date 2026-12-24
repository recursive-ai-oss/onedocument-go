package biff

import (
	"math"
	"testing"
)

// ParseSheets has workbooks read their sheets from the parts.
func ParseSheets(on bool) { parseSheets = on }

// Records is a workbook with shared and array formulas, rows with settings of
// their own, with and without cells, and a number XML cannot hold.
func Records(t testing.TB) []byte {
	formula := func(row, col int, value float64, rgce []byte) Record {
		return Record{recFormula, data(row, col, 0, value, 0, uint32(0), len(rgce), rgce)}
	}
	exp := func(row, col int) []byte { return data(byte(1), row, col) }
	line := func(row, height, flags int) Record {
		return Record{recRow, data(row, 0, 3, height, 0, 0, flags, 15)}
	}
	shared := data(byte(0x4C), 0, 0xC0FF, byte(0x1E), 2, byte(0x05))
	array := data(byte(0x25), 0, 1, 0, 0)
	return workbook8(t, nil,
		line(0, 600, 0x0140), line(1, 255, 0x0100), line(2, 255, 0x0133), line(5, 400, 0x0180), line(7, 255, 0x0100),
		line(9, 0x8000|255, 0x0120),
		formula(0, 1, 2, exp(0, 1)),
		Record{recSharedFormula, data(0, 1, byte(1), byte(1), 0, len(shared), shared)},
		formula(0, 2, 1, exp(0, 2)),
		Record{recArray, data(0, 1, byte(2), byte(2), 0, uint32(0), len(array), array)},
		formula(1, 1, 4, exp(0, 1)),
		formula(1, 2, 2, exp(0, 2)),
		Record{recNumber, data(1, 3, 0, math.NaN())},
		Record{recMulBlank, data(2, 0, 15, 15, 1)},
	)
}
