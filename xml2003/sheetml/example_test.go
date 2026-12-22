package sheetml_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/xml2003/sheetml"
)

func ExampleReadBytes() {
	file := []byte(`<?xml version="1.0"?><?mso-application progid="Excel.Sheet"?>
<Workbook xmlns="urn:schemas-microsoft-com:office:spreadsheet"
          xmlns:ss="urn:schemas-microsoft-com:office:spreadsheet">
  <Worksheet ss:Name="Sales"><Table>
    <Row><Cell><Data ss:Type="Number">40</Data></Cell>
         <Cell ss:Formula="=RC[-1]+2"><Data ss:Type="Number">42</Data></Cell></Row>
  </Table></Worksheet>
</Workbook>`)
	wb, loss, err := sheetml.ReadBytes(file)
	if err != nil {
		fmt.Println(err)
		return
	}
	c := wb.Sheet("Sales").Cell("B1")
	formula, _ := c.Formula()
	value, _ := c.Number()
	fmt.Println(formula.Text, value)
	fmt.Println("lossless:", loss.Lossless())
	// Output:
	// A1+2 42
	// lossless: true
}
