package biff_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"recursiveai.org/go/onedocument/biff"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/officecrypt"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// A BIFF2 file: a beginning, one number in A1 and an end.
var file = []byte{
	0x09, 0x00, 0x04, 0x00, 0x02, 0x00, 0x10, 0x00,
	0x02, 0x00, 0x09, 0x00, 0, 0, 0, 0, 0, 0, 0, 42, 0,
	0x0A, 0x00, 0x00, 0x00,
}

func ExampleReadBytes() {
	w, lost, err := biff.ReadBytes(file)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(w.SheetAt(0).Name(), w.SheetAt(0).Cell("A1").DisplayText(), lost.Lossless())
	// Output: Sheet1 42 true
}

func ExampleNewReader() {
	r := biff.NewReader(bytes.NewReader(file), diag.Limits{})
	for {
		rec, err := r.Next()
		if err != nil {
			break
		}
		fmt.Println(rec.Type, len(rec.Data))
	}
	// Output:
	// 9 4
	// 2 9
	// 10 0
}

func ExampleWrite() {
	wb := spreadsheet.New()
	wb.SheetAt(0).Cell("A1").SetNumber(2)
	wb.SheetAt(0).Cell("B1").SetFormula("A1*21")

	var out bytes.Buffer
	lost, err := biff.Write(&out, wb)
	if err != nil {
		fmt.Println(err)
		return
	}
	back, _, err := biff.ReadBytes(out.Bytes())
	if err != nil {
		fmt.Println(err)
		return
	}
	f, _ := back.SheetAt(0).Cell("B1").Formula()
	fmt.Println(f.Text, lost.Lossless())
	// Output: A1*21 true
}

func ExampleSaveFile() {
	dir, err := os.MkdirTemp("", "xls")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(dir)
	wb := spreadsheet.New()
	wb.SheetAt(0).Cell("A1").SetString("hello")
	name := filepath.Join(dir, "book.xls")
	if _, err := biff.SaveFile(name, wb); err != nil {
		fmt.Println(err)
		return
	}
	back, _, err := biff.ReadFile(name)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(back.SheetAt(0).Cell("A1").Text())
	// Output: hello
}

func ExampleWithEncryption() {
	wb := spreadsheet.New()
	var out bytes.Buffer
	// The password encrypts the file; the option picks the method that Excel
	// 97 reads.
	_, err := biff.Write(&out, wb, biff.WithPassword("secret"),
		biff.WithEncryption(officecrypt.WithScheme(officecrypt.RC4)))
	if err != nil {
		fmt.Println(err)
		return
	}
	_, _, err = biff.ReadBytes(out.Bytes(), biff.WithPassword("wrong"))
	fmt.Println(errors.Is(err, diag.ErrPassword))
	// Output: true
}

func ExampleOpenStream() {
	s, err := biff.OpenStream(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		fmt.Println(err)
		return
	}
	rows, err := s.Rows(0)
	if err != nil {
		fmt.Println(err)
		return
	}
	for row, err := range rows.Rows() {
		if err != nil {
			fmt.Println(err)
			return
		}
		for _, c := range row.Cells {
			fmt.Println(c.Ref(), c.Number)
		}
	}
	// Output: A1 42
}

func ExampleRowsOf() {
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	s.Cell("A1").SetString("Name")
	s.Cell("A2").SetString("Ana")
	var out bytes.Buffer
	if _, err := biff.Write(&out, wb); err != nil {
		fmt.Println(err)
		return
	}
	stream, err := biff.OpenStreamBytes(out.Bytes())
	if err != nil {
		fmt.Println(err)
		return
	}
	rows, err := stream.Rows(0)
	if err != nil {
		fmt.Println(err)
		return
	}
	for person, err := range biff.RowsOf[struct{ Name string }](rows) {
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(person.Name)
	}
	// Output: Ana
}
