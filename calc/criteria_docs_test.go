package calc_test

import (
	"strconv"
	"testing"

	"recursiveai.org/go/onedocument/calc"
)

// cellName names a cell of one of the first 26 columns.
func cellName(col, row int) string { return "Sheet1!" + string(rune('A'+col)) + strconv.Itoa(row) }

// table writes rows from A1; nil leaves a cell empty.
func table(rows ...[]any) *book {
	b := &book{sheets: []string{"Sheet1"}}
	for r, row := range rows {
		for c, v := range row {
			if v != nil {
				b.put(cellName(c, r+1), v)
			}
		}
	}
	return b
}

type row = []any

// The examples of Microsoft's function pages.
func TestConditionalExamples(t *testing.T) {
	for name, example := range map[string]struct {
		b    *book
		want map[string]string
	}{
		"COUNTIF": {table(row{"Data", "Data"}, row{"apples", 32}, row{"oranges", 54}, row{"peaches", 75}, row{"apples", 86}), map[string]string{
			`COUNTIF(A2:A5,"apples")`:                     "2",
			`COUNTIF(A2:A5,A4)`:                           "1",
			`COUNTIF(A2:A5,A2)+COUNTIF(A2:A5,A3)`:         "3",
			`COUNTIF(B2:B5,">55")`:                        "2",
			`COUNTIF(B2:B5,"<>"&B4)`:                      "3",
			`COUNTIF(B2:B5,">=32")-COUNTIF(B2:B5,"<=85")`: "1",
			`COUNTIF(A2:A5,"*")`:                          "4",
			`COUNTIF(A2:A5,"?????es")`:                    "2",
		}},
		"COUNTIFS": {table(row{"Davidoski", "Yes", "No", "No"}, row{"Burke", "Yes", "Yes", "No"}, row{"Sundaram", "Yes", "Yes", "Yes"}, row{"Levitan", "No", "Yes", "Yes"}), map[string]string{
			`COUNTIFS(B1:D1,"=Yes")`:              "1",
			`COUNTIFS(B1:B4,"=Yes",C1:C4,"=Yes")`: "2",
			`COUNTIFS(B4:D4,"=Yes",B2:D2,"=Yes")`: "1",
		}},
		// The dates are the serial numbers of 1 to 6 May 2011.
		"COUNTIFS dates": {table(row{1, 40664}, row{2, 40665}, row{3, 40666}, row{4, 40667}, row{5, 40668}, row{6, 40669}), map[string]string{
			`COUNTIFS(A1:A6,"<6",A1:A6,">1")`:        "4",
			`COUNTIFS(A1:A6,"<5",B1:B6,"<5/3/2011")`: "2",
			`COUNTIFS(A1:A6,"<"&A5,B1:B6,"<"&B3)`:    "2",
		}},
		"SUMIF values": {table(row{100000, 7000, 250000}, row{200000, 14000}, row{300000, 21000}, row{400000, 28000}), map[string]string{
			`SUMIF(A1:A4,">160000",B1:B4)`: "63000",
			`SUMIF(A1:A4,">160000")`:       "900000",
			`SUMIF(A1:A4,300000,B1:B4)`:    "21000",
			`SUMIF(A1:A4,">"&C1,B1:B4)`:    "49000",
			// AVERAGEIF
			`AVERAGEIF(B1:B4,"<23000")`:        "14000",
			`AVERAGEIF(A1:A4,"<250000")`:       "150000",
			`AVERAGEIF(A1:A4,"<95000")`:        "#DIV/0!",
			`AVERAGEIF(A1:A4,">250000",B1:B4)`: "24500",
		}},
		"SUMIF names": {table(row{"Vegetables", "Tomatoes", 2300}, row{"Vegetables", "Celery", 5500}, row{"Fruits", "Oranges", 800}, row{nil, "Butter", 400}, row{"Vegetables", "Carrots", 4200}, row{"Fruits", "Apples", 1200}), map[string]string{
			`SUMIF(A1:A6,"Fruits",C1:C6)`:     "2000",
			`SUMIF(A1:A6,"Vegetables",C1:C6)`: "12000",
			`SUMIF(B1:B6,"*es",C1:C6)`:        "4300",
			`SUMIF(A1:A6,"",C1:C6)`:           "400",
		}},
		"SUMIFS": {table(row{5, "Apples", "Tom"}, row{4, "Apples", "Sarah"}, row{15, "Artichokes", "Tom"}, row{3, "Artichokes", "Sarah"}, row{22, "Bananas", "Tom"}, row{12, "Bananas", "Sarah"}, row{10, "Carrots", "Tom"}, row{33, "Carrots", "Sarah"}), map[string]string{
			`SUMIFS(A1:A8,B1:B8,"=A*",C1:C8,"Tom")`:       "20",
			`SUMIFS(A1:A8,B1:B8,"<>Bananas",C1:C8,"Tom")`: "30",
			`SUMIFS(A1:A8,B1:B8,"=A*",C1:C8,"To?")`:       "20",
		}},
		"AVERAGEIF regions": {table(row{"East", 45678}, row{"West", 23789}, row{"North", -4789}, row{"South (New Office)", 0}, row{"MidWest", 9678}), map[string]string{
			`AVERAGEIF(A1:A5,"=*West",B1:B5)`:          "16733.5",
			`AVERAGEIF(A1:A5,"<>*(New Office)",B1:B5)`: "18589",
		}},
		// The page's table shows 75 for the first formula; its text, and the
		// data, give 80.5.
		"AVERAGEIFS grades": {table(row{"Emilio", 75, 85, 87}, row{"Julie", 94, 80, 88}, row{"Hans", 86, 93, "Incomplete"}, row{"Frederique", "Incomplete", 75, 75}), map[string]string{
			`AVERAGEIFS(B1:B4,B1:B4,">70",B1:B4,"<90")`:          "80.5",
			`AVERAGEIFS(C1:C4,C1:C4,">95")`:                      "#DIV/0!",
			`AVERAGEIFS(D1:D4,D1:D4,"<>Incomplete",D1:D4,">80")`: "87.5",
		}},
		"AVERAGEIFS homes": {table(row{"Cozy Rambler", 230000, "Issaquah", 3, "No"}, row{"Snug Bungalow", 197000, "Bellevue", 2, "Yes"}, row{"Cool Cape Codder", 345678, "Bellevue", 4, "Yes"}, row{"Splendid Split Level", 321900, "Issaquah", 2, "Yes"}, row{"Exclusive Tudor", 450000, "Bellevue", 5, "Yes"}, row{"Classy Colonial", 395000, "Bellevue", 4, "No"}), map[string]string{
			`ROUND(AVERAGEIFS(B1:B6,C1:C6,"Bellevue",D1:D6,">2",E1:E6,"Yes"),0)`: "397839",
			`AVERAGEIFS(B1:B6,C1:C6,"Issaquah",D1:D6,"<=3",E1:E6,"No")`:          "230000",
		}},
		"MAXIFS": {table(row{89, 1}, row{93, 2}, row{96, 2}, row{85, 3}, row{91, 1}, row{88, 1}), map[string]string{
			`MAXIFS(A1:A6,B1:B6,1)`: "91",
			`MINIFS(A1:A6,B1:B6,1)`: "88",
		}},
		"MAXIFS shifted": {table(row{10, "b"}, row{1, "a"}, row{100, "a"}, row{1, "b"}, row{1, "a"}, row{1, "a"}), map[string]string{
			`MAXIFS(A1:A4,B2:B5,"a")`: "10",
			`MAXIFS(A1:A4,B1:C5,"a")`: "#VALUE!",
			`MINIFS(A1:A4,B1:C5,"a")`: "#VALUE!",
		}},
		"MINIFS shifted": {table(row{10, "b"}, row{11, "a"}, row{100, "a"}, row{111, "b"}, row{1, "a"}, row{1, "a"}), map[string]string{
			`MINIFS(A1:A4,B2:B5,"a")`: "10",
		}},
		"MAXIFS levels": {table(row{10, "b", "Business", 100}, row{1, "a", "Technical", 100}, row{100, "a", "Business", 200}, row{1, "b", "Technical", 300}, row{1, "a", "Technical", 100}, row{50, "b", "Business", 400}), map[string]string{
			`MAXIFS(A1:A6,B1:B6,"b",D1:D6,">100")`: "50",
			`MAXIFS(A1:A5,B1:B5,"a",D1:D5,">200")`: "0",
			`MINIFS(A1:A5,B1:B5,"a",D1:D5,">200")`: "0",
		}},
		"MINIFS levels": {table(row{10, "b", "Business", 100}, row{11, "a", "Technical", 100}, row{12, "a", "Business", 200}, row{13, "b", "Technical", 300}, row{14, "b", "Technical", 300}, row{15, "b", "Business", 400}), map[string]string{
			`MINIFS(A1:A6,B1:B6,"b",D1:D6,">100")`: "13",
		}},
		// An empty criterion cell counts as 0.
		"MAXIFS empty criterion": {table(row{10, "b", nil, 8}, row{1, "a", nil, 8}, row{100, "a", nil, 8}, row{11, "b", nil, 0}, row{1, "a", nil, 8}, row{12, "b", nil, 0}), map[string]string{
			`MAXIFS(A1:A6,B1:B6,"b",D1:D6,A7)`: "12",
		}},
		"MINIFS empty criterion": {table(row{10, "b", nil, 8}, row{1, "a", nil, 8}, row{100, "a", nil, 8}, row{11, "b", nil, 0}, row{1, "a", nil, 8}, row{1, "b", nil, 0}), map[string]string{
			`MINIFS(A1:A6,B1:B6,"b",D1:D6,A7)`: "1",
		}},
		"COUNTBLANK": {table(row{6, nil}, row{nil, 27}, row{4, 34}), map[string]string{
			`COUNTBLANK(A1:B3)`: "2",
		}},
		// Excel leaves TRUE and FALSE out of the values of SUMIFS and
		// AVERAGEIFS, though their reference pages count them as 1 and 0.
		"logical values": {table(row{true, "x"}, row{false, "x"}, row{5, "x"}), map[string]string{
			`SUMIFS(A1:A3,B1:B3,"x")`:     "5",
			`AVERAGEIFS(A1:A3,B1:B3,"x")`: "5",
			`SUMIF(B1:B3,"x",A1:A3)`:      "5",
			`MAXIFS(A1:A3,B1:B3,"x")`:     "5",
		}},
	} {
		for formula, want := range example.want {
			if got := evalText(t, example.b, calc.Cell{Sheet: "Sheet1", Row: 20, Column: 10}, formula); got != want {
				t.Errorf("%s: %s = %s, want %s", name, formula, got, want)
			}
		}
	}
}
