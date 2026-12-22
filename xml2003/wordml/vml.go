package wordml

import (
	"bytes"
	"encoding/base64"
	"path"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/xml2003/internal/common"
)

// picture is the data of one w:binData.
type picture struct {
	source      markup.Node
	data        []byte
	decoded     bool
	part        string // set once the picture is used
	contentType string
}

// collectPictures notes every w:binData by name: the image data that names it
// may stand before or after it.
func (w *writer) collectPictures(root markup.Node) {
	for n := range root.Descendants() {
		if n.Kind() == markup.ElementNode && n.Is(Namespace, "binData") {
			name, _ := n.Attr(Namespace, "name")
			if _, ok := w.images[name]; !ok && name != "" {
				w.images[name] = &picture{source: n}
			}
		}
	}
}

func (w *writer) sortedPictures() []*picture {
	var out []*picture
	for _, p := range w.images {
		if p.part != "" {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b *picture) int { return strings.Compare(a.part, b.part) })
	return out
}

// imageType finds the kind of a picture from its first bytes, and from its
// name where they do not say.
func imageType(data []byte, name string) (ext, contentType string) {
	has := func(prefix string) bool { return bytes.HasPrefix(data, []byte(prefix)) }
	switch {
	case has("\x89PNG\r\n\x1a\n"):
		return "png", "image/png"
	case has("\xff\xd8\xff"):
		return "jpeg", "image/jpeg"
	case has("GIF87a"), has("GIF89a"):
		return "gif", "image/gif"
	case has("BM"):
		return "bmp", "image/bmp"
	case has("II*\x00"), has("MM\x00*"):
		return "tiff", "image/tiff"
	case has("\x01\x00\x00\x00") && len(data) > 44 && string(data[40:44]) == " EMF":
		return "emf", "image/x-emf"
	case has("\xd7\xcd\xc6\x9a"), has("\x01\x00\x09\x00"):
		return "wmf", "image/x-wmf"
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".wmz":
		return "wmz", "image/x-wmz"
	case ".emz":
		return "emz", "image/x-emz"
	case ".pcz":
		return "pcz", "image/x-pcz"
	}
	return "bin", "application/octet-stream"
}

// pictureID returns the relationship of the current part to the picture of a
// name, or "" when there is none.
func (w *writer) pictureID(n markup.Node, name string) string {
	p := w.images[name]
	if p == nil {
		w.c.Repaired(n, "missing-picture", "a picture names data the file does not hold")
		return ""
	}
	if !p.decoded {
		p.decoded = true
		text := strings.Map(func(r rune) rune {
			switch r {
			case ' ', '\t', '\r', '\n':
				return -1
			}
			return r
		}, p.source.Text())
		data, err := base64.StdEncoding.DecodeString(text)
		if err != nil || len(data) == 0 {
			w.c.Repaired(p.source, "bad-base64", "the data of a picture is not base64 and is left out")
		} else {
			p.data = data
			ext, contentType := imageType(data, name)
			w.mediaUsed++
			p.part, p.contentType = "/word/media/image"+strconv.Itoa(w.mediaUsed)+"."+ext, contentType
		}
	}
	if p.data == nil {
		return ""
	}
	return w.part.relate("image", strings.TrimPrefix(p.part, "/word/"), false)
}

// pict writes a w:pict. Its drawing is VML in both formats, so the shapes are
// copied, with their pictures made parts and the text of their text boxes
// converted.
func (w *writer) pict(b *strings.Builder, n markup.Node) {
	var inner strings.Builder
	for e := range n.Elements() {
		switch e.NamespaceURI() {
		case nsVML, nsVWord, common.NSOffice:
			w.shape(&inner, e)
		case nsAux:
		case Namespace:
			if e.LocalName() != "binData" {
				w.c.Omit(e, "objects", "controls and movies are not carried over")
			}
		default:
			w.c.Unmapped(e)
		}
	}
	if inner.Len() > 0 {
		b.WriteString("<w:pict>" + inner.String() + "</w:pict>")
	}
}

var vmlPrefixes = map[string]string{nsVML: "v:", nsVWord: "w10:", common.NSOffice: "o:"}

// shape copies one element of a drawing.
func (w *writer) shape(b *strings.Builder, n markup.Node) {
	space, local := n.NamespaceURI(), n.LocalName()
	if space == common.NSOffice && local == "OLEObject" {
		w.c.Omit(n, "objects", "embedded objects are not carried over")
		return
	}
	imageData := space == nsVML && local == "imagedata"
	var at strings.Builder
	for a := range n.Attrs() {
		prefix := ""
		switch a.Name.Space {
		case "":
		case common.NSOffice, nsVML, nsVWord:
			prefix = vmlPrefixes[a.Name.Space]
		default:
			continue
		}
		if a.Name.Local == "xmlns" || a.Prefix == "xmlns" {
			continue
		}
		switch a.Name.Local {
		case "src":
			if !imageData {
				break
			}
			if !strings.HasPrefix(a.Value, "wordml://") {
				w.c.Omit(n, "pictures", "linked pictures are not carried over")
				continue
			}
			if id := w.pictureID(n, a.Value); id != "" {
				common.Attr(&at, "r:id", id)
			}
			continue
		case "href":
			if !common.SafeLink(a.Value) {
				w.c.Omit(n, "links", "links of a kind that can run code are left out")
				continue
			}
		}
		common.Attr(&at, prefix+a.Name.Local, a.Value)
	}
	if imageData && !strings.Contains(at.String(), ` r:id="`) {
		return
	}
	tag := vmlPrefixes[space] + local
	var inner strings.Builder
	elements := false
	for e := range n.Elements() {
		elements = true
		switch {
		case vmlPrefixes[e.NamespaceURI()] != "":
			w.shape(&inner, e)
		case e.Is(Namespace, "txbxContent"):
			s := &story{w: w}
			s.blocks(e, nil)
			if !s.endsInParagraph {
				s.b.WriteString("<w:p/>")
			}
			inner.WriteString("<w:txbxContent>" + s.b.String() + "</w:txbxContent>")
		case e.NamespaceURI() == nsAux:
		default:
			w.c.Unmapped(e)
		}
	}
	if !elements {
		if t := n.Text(); strings.TrimSpace(t) != "" {
			inner.WriteString(common.Escape(t))
		}
	}
	if inner.Len() == 0 {
		b.WriteString("<" + tag + at.String() + "/>")
		return
	}
	b.WriteString("<" + tag + at.String() + ">" + inner.String() + "</" + tag + ">")
}
