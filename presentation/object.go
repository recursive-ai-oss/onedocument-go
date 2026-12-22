package presentation

import (
	"fmt"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/ole"
)

const oleURI = "http://schemas.openxmlformats.org/presentationml/2006/ole"

// AddObject adds an embedded object in front of the other shapes, shown in the
// box as its preview picture until it is opened. It fails with
// [diag.ErrInvalid] if the embedding has no data or its preview is not a
// picture that [Slide.AddPicture] takes. [ole.Objects] lists the objects of
// [Presentation.Package].
func (s *surface) AddObject(e ole.Embedding, box Rect) (*Shape, error) {
	if err := s.checkBox(box); err != nil {
		return nil, err
	}
	if s.tree().IsZero() {
		return nil, s.p.invalid("pptx.no-shape-tree", "the part has no shape tree")
	}
	if len(e.Data) == 0 {
		return nil, s.p.invalid("pptx.object", "the embedding has no data")
	}
	image, err := s.embed(e.Picture())
	if err != nil {
		return nil, err
	}
	part, err := e.AddPart(s.p.pkg, s.p.dir()+"/embeddings")
	if err != nil {
		return nil, err
	}
	rels, err := s.part.Relationships()
	if err != nil {
		return nil, err
	}
	data := rels.Add(e.RelationshipType(s.p.pkg.Strict()), part)
	id := s.nextShapeID()
	return s.addToTree(fmt.Sprintf(`<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="%d" name="Object %d"/>`+
		`<p:cNvGraphicFramePr><a:graphicFrameLocks noChangeAspect="1"/></p:cNvGraphicFramePr><p:nvPr/></p:nvGraphicFramePr>`,
		id, id-1) + box.xfrm("p") + `<a:graphic><a:graphicData uri="` + oleURI + `"><p:oleObj r:id="` +
		markup.Escape(data.ID) + `" progId="` + markup.Escape(e.ProgID) + `"><p:embed/><p:pic><p:nvPicPr>` +
		`<p:cNvPr id="0" name=""/><p:cNvPicPr/><p:nvPr/></p:nvPicPr><p:blipFill><a:blip r:embed="` +
		markup.Escape(image) + `"/><a:stretch><a:fillRect/></a:stretch></p:blipFill><p:spPr>` + box.xfrm("a") +
		`<a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr></p:pic></p:oleObj></a:graphicData></a:graphic></p:graphicFrame>`)
}
