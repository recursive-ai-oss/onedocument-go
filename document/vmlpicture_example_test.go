package document_test

import (
	"fmt"
	"log"

	"recursiveai.org/go/onedocument/document"
)

func ExampleItem_VMLPictures() {
	d := document.New()
	body, err := d.Body()
	if err != nil {
		log.Fatal(err)
	}
	p, err := body.AddParagraph("")
	if err != nil {
		log.Fatal(err)
	}
	// The form older word processors wrote; a file read from disk holds it
	// already.
	if _, err := p.Node().AppendXML(`<w:r xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"` +
		` xmlns:v="urn:schemas-microsoft-com:vml"><w:pict><v:shape style="width:72pt;height:36pt" alt="logo">` +
		`<v:imagedata cropleft="16384f"/></v:shape></w:pict></w:r>`); err != nil {
		log.Fatal(err)
	}
	for _, item := range p.Items() {
		for picture := range item.VMLPictures() {
			fmt.Println(picture.Description, picture.Width, picture.Height, picture.Crop)
		}
	}
	// Output: logo 914400 457200 [25000 0 0 0]
}
