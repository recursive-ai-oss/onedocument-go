package document

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/ole"
)

const (
	nsVMLOffice = "urn:schemas-microsoft-com:office:office"
	pictureType = "_x0000_t75"
)

// AddObject appends a run holding an embedded object, shown as its preview
// picture until it is opened. With one of width and height zero the object is
// square; with both zero it is an inch wide and high. It fails with
// [diag.ErrInvalid] if the embedding has no data or its preview is not a PNG,
// JPEG, GIF or BMP picture. [ole.Objects] lists the objects of
// [Document.Package].
func (p Paragraph) AddObject(e ole.Embedding, width, height EMU) (Run, error) {
	preview := e.Picture()
	ext, contentType, _, _, ok := imageInfo(preview)
	if !ok || len(e.Data) == 0 || width < 0 || height < 0 {
		return Run{}, invalid("docx.object", "an object needs data, a picture as preview and a size")
	}
	if width == 0 {
		width = height
	}
	if width == 0 {
		width = 914400
	}
	if height == 0 {
		height = width
	}
	root, err := p.d.mainRoot()
	if err != nil {
		return Run{}, err
	}
	// Shape ids are unique in the body and in the part the object goes to.
	shape, shapeType := 1024, false
	here := p.node.Document().Root()
	for _, r := range []markup.Node{root, here} {
		for n := range r.Descendants() {
			id, _ := n.Attr("", "id")
			if digits, ok := strings.CutPrefix(id, "_x0000_i"); ok {
				if v, err := strconv.Atoi(digits); err == nil {
					shape = max(shape, v)
				}
			}
			shapeType = shapeType || n.Is(nsVML, "shapetype") && id == pictureType && r == here
		}
	}
	shape++
	dir := p.d.main.Name()[:strings.LastIndexByte(p.d.main.Name(), '/')+1]
	rels, err := p.part.Relationships()
	if err != nil {
		return Run{}, err
	}
	name := ""
	for i := 1; ; i++ {
		name = dir + "media/image" + itoa(i) + "." + ext
		if p.d.pkg.Part(name) == nil {
			break
		}
	}
	media, err := p.d.pkg.Add(name, contentType, preview)
	if err != nil {
		return Run{}, err
	}
	object, err := e.AddPart(p.d.pkg, dir+"embeddings")
	if err != nil {
		return Run{}, err
	}
	image := rels.Add(relBase+"image", media)
	data := rels.Add(e.RelationshipType(p.d.pkg.Strict()), object)

	points := func(v EMU) string { return strconv.FormatFloat(float64(v)/12700, 'f', -1, 64) + "pt" }
	namespaces := ` xmlns:v="` + nsVML + `" xmlns:o="` + nsVMLOffice + `"`
	xml := ""
	if !shapeType {
		xml = `<v:shapetype` + namespaces + ` id="` + pictureType + `" coordsize="21600,21600" o:spt="75" o:preferrelative="t"` +
			` path="m@4@5l@4@11@9@11@9@5xe" filled="f" stroked="f"><v:stroke joinstyle="miter"/>` +
			`<v:path o:extrusionok="f" gradientshapeok="t" o:connecttype="rect"/></v:shapetype>`
	}
	aspect := "Content"
	if e.ProgID == "Package" {
		aspect = "Icon"
	}
	id := "_x0000_i" + itoa(shape)
	xml += `<v:shape` + namespaces + ` id="` + id + `" type="#` + pictureType + `" style="width:` + points(width) +
		`;height:` + points(height) + `" o:ole=""><v:imagedata xmlns:r="` + nsR + `" r:id="` + markup.Escape(image.ID) +
		`" o:title=""/></v:shape><o:OLEObject` + namespaces + ` xmlns:r="` + nsR + `" Type="Embed" ProgID="` +
		markup.Escape(e.ProgID) + `" ShapeID="` + id + `" DrawAspect="` + aspect + `" ObjectID="_` +
		itoa(1000000000+shape) + `" r:id="` + markup.Escape(data.ID) + `"/>`
	t := writer(p.node)
	n, err := p.node.AppendXML(t.el("r", t.el("object", xml)))
	if err != nil {
		return Run{}, err
	}
	return Run{p, n}, nil
}
