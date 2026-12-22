package rtfread

import (
	"bytes"
	"encoding/binary"

	"recursiveai.org/go/onedocument/rtf"
)

const emuPerTwip = 635

// picture reads a \pict group. It returns nil, with a defect or a loss, when
// the picture cannot be carried.
func (r *reader) picture(g *rtf.Group) *Picture {
	var (
		format         string
		w              = map[string]int{"picscalex": 100, "picscaley": 100}
		hexLen, binLen int64
		description    string
		from           = afterName(g) - 1
		parts          [][]byte
		bad            bool
	)
	for _, n := range g.Nodes[max(from, 0):] {
		if c := n.Group; c != nil {
			if name, _ := c.Destination(); name == "picprop" {
				if props := r.shapeProps(c); props["wzDescription"] != nil {
					description = r.destinationText(props["wzDescription"])
				}
			}
			continue
		}
		switch t := n.Token; t.Kind {
		case rtf.ControlWord:
			switch t.Name {
			case "pngblip":
				format = "png"
			case "jpegblip":
				format = "jpeg"
			case "emfblip":
				format = "emf"
			case "wmetafile":
				format = "wmf"
			case "dibitmap":
				format = "bmp"
			case "macpict", "pmmetafile", "wbitmap":
				format = t.Name
			default:
				if t.HasParam {
					w[t.Name] = clamp(int(t.Param), -1<<20, 1<<20)
				}
			}
		case rtf.Text:
			for _, c := range t.Data {
				switch {
				case c == ' ' || c == '\r' || c == '\n' || c == '\t':
				case c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'f':
					hexLen++
				default:
					bad = true
				}
			}
			parts = append(parts, t.Data)
		case rtf.Binary:
			binLen += int64(len(t.Data))
		}
	}
	// The size is known before anything is allocated.
	size := binLen
	if size == 0 {
		size = hexLen / 2
	}
	if size > r.o.MaxPicture || size > r.o.MaxPictures-r.pictureBytes {
		if !r.pictureLimited {
			r.pictureLimited = true
			r.defect("rtf.picture-limit", g.Offset, "pictures over the size limit are left out")
		}
		r.lose("rtf.picture", g.Offset, "a picture over the size limit is left out")
		return nil
	}
	fail := func() *Picture {
		r.defect("rtf.bad-picture", g.Offset, "the data of a picture cannot be read")
		r.lose("rtf.picture", g.Offset, "a damaged picture is left out")
		return nil
	}
	var data []byte
	if binLen > 0 {
		for _, n := range g.Nodes {
			if n.Group == nil && n.Token.Kind == rtf.Binary {
				data = append(data, n.Token.Data...)
			}
		}
	} else {
		if bad || hexLen%2 != 0 {
			return fail()
		}
		data = make([]byte, 0, size)
		high := -1
		for _, p := range parts {
			for _, c := range p {
				v, ok := unhex(c)
				if !ok {
					continue
				}
				if high < 0 {
					high = int(v)
				} else {
					data = append(data, byte(high<<4|int(v)))
					high = -1
				}
			}
		}
	}
	if len(data) == 0 {
		return fail()
	}
	switch format {
	case "png":
		if !bytes.HasPrefix(data, []byte("\x89PNG")) {
			return fail()
		}
	case "jpeg":
		if !bytes.HasPrefix(data, []byte{0xFF, 0xD8}) {
			return fail()
		}
	case "wmf":
		if !bytes.HasPrefix(data, placeableMagic) {
			data = append(placeable(w["picw"], w["pich"], w["picwgoal"], w["pichgoal"]), data...)
		}
	case "bmp":
		if data = bitmapFile(data); data == nil {
			return fail()
		}
	case "emf":
	default:
		r.lose("rtf.picture", g.Offset, "a picture in a format documents cannot hold is left out")
		return nil
	}
	r.pictureBytes += int64(len(data))
	// The size wanted is the goal; without one, the picture's own.
	natural := func(goal, own string) int {
		if v := w[goal]; v > 0 {
			return v
		}
		if v := w[own]; v > 0 {
			if format == "wmf" || format == "emf" {
				return max(v*1440/2540, 1) // from hundredths of a millimetre
			}
			return v * 15 // pixels at 96 to the inch
		}
		return 1440
	}
	width, height := natural("picwgoal", "picw"), natural("pichgoal", "pich")
	p := &Picture{Data: data, Format: format, Description: description}
	// Scaling applies to the picture after cropping.
	ext := func(size, a, b, scale int) int64 {
		return int64(clamp((size-a-b)*clamp(scale, 1, 10_000)/100, 1, 31680)) * emuPerTwip
	}
	p.Width = ext(width, w["piccropl"], w["piccropr"], w["picscalex"])
	p.Height = ext(height, w["piccropt"], w["piccropb"], w["picscaley"])
	crop := func(v, size int) int { return clamp(int(int64(v)*100_000/int64(size)), -100_000, 100_000) }
	p.Crop = [4]int{crop(w["piccropl"], width), crop(w["piccropt"], height), crop(w["piccropr"], width), crop(w["piccropb"], height)}
	return p
}

var placeableMagic = []byte{0xD7, 0xCD, 0xC6, 0x9A}

// placeable is the header a metafile file starts with ([MS-WMF] 2.3.2.3),
// which RTF leaves to \picw and \pich.
func placeable(w, h, wgoal, hgoal int) []byte {
	// Sizes are in units of 1440 to the inch.
	if wgoal > 0 && hgoal > 0 {
		w, h = wgoal, hgoal
	} else {
		w, h = w*1440/2540, h*1440/2540
	}
	b := make([]byte, 22)
	copy(b, placeableMagic)
	binary.LittleEndian.PutUint16(b[10:], uint16(clamp(w, 1, 32767)))
	binary.LittleEndian.PutUint16(b[12:], uint16(clamp(h, 1, 32767)))
	binary.LittleEndian.PutUint16(b[14:], 1440)
	var sum uint16
	for i := 0; i < 20; i += 2 {
		sum ^= binary.LittleEndian.Uint16(b[i:])
	}
	binary.LittleEndian.PutUint16(b[20:], sum)
	return b
}

// bitmapFile puts the file header before a device-independent bitmap
// ([MS-WMF] 2.2.2.9), or returns nil when the data is not one.
func bitmapFile(dib []byte) []byte {
	if bytes.HasPrefix(dib, []byte("BM")) {
		return dib
	}
	if len(dib) < 40 {
		return nil
	}
	head := int64(binary.LittleEndian.Uint32(dib))
	bits := int(binary.LittleEndian.Uint16(dib[14:]))
	colors := int64(binary.LittleEndian.Uint32(dib[32:]))
	if colors == 0 && bits <= 8 {
		colors = 1 << bits
	}
	offset := 14 + head + colors*4
	if head == 40 && binary.LittleEndian.Uint32(dib[16:]) == 3 {
		offset += 12 // the colour masks
	}
	if head < 40 || offset > int64(len(dib))+14 {
		return nil
	}
	b := make([]byte, 14, 14+len(dib))
	copy(b, "BM")
	binary.LittleEndian.PutUint32(b[2:], uint32(14+len(dib)))
	binary.LittleEndian.PutUint32(b[10:], uint32(offset))
	return append(b, dib...)
}

// shapeProps returns the value groups of the {\sp{\sn name}{\sv value}} pairs
// in a group, by name.
func (r *reader) shapeProps(g *rtf.Group) map[string]*rtf.Group {
	m := map[string]*rtf.Group{}
	for _, n := range g.Nodes {
		if n.Group == nil {
			continue
		}
		if name, _ := n.Group.Destination(); name != "sp" {
			continue
		}
		if sn, sv := child(n.Group, "sn"), child(n.Group, "sv"); sn != nil && sv != nil {
			m[r.destinationText(sn)] = sv
		}
	}
	return m
}

// shape reads a drawing shape: a picture it holds, at its size, and the text
// of a text box, as paragraphs after the one the shape is anchored in.
func (r *reader) shape(g *rtf.Group, st state) {
	inst := child(g, "shpinst")
	if inst == nil {
		if result := child(g, "shprslt"); result != nil {
			r.walkNodes(result.Nodes, &st, afterName(result))
		}
		return
	}
	// A group shape holds further shapes; they are taken in order.
	queue := []*rtf.Group{inst}
	for _, n := range g.Nodes {
		if n.Group != nil && n.Group != inst {
			if name, _ := n.Group.Destination(); name == "shp" || name == "shpgrp" {
				queue = append(queue, n.Group)
			}
		}
	}
	r.lose("rtf.shape", g.Offset, "a drawing shape keeps its picture or text, not its position and geometry")
	for _, q := range queue {
		if q != inst {
			r.shape(q, st)
			continue
		}
		w := params(q)
		if pib := r.shapeProps(q)["pib"]; pib != nil {
			if pict := child(pib, "pict"); pict != nil {
				if p := r.picture(pict); p != nil {
					if cx, cy := w["shpright"]-w["shpleft"], w["shpbottom"]-w["shptop"]; cx > 0 && cy > 0 {
						p.Width, p.Height = int64(clamp(cx, 1, 31680))*emuPerTwip, int64(clamp(cy, 1, 31680))*emuPerTwip
					}
					r.add(&st, Inline{Kind: PictureItem, Picture: p})
				}
			}
		}
		if txt := child(q, "shptxt"); txt != nil {
			r.lose("rtf.text-box", txt.Offset, "the text of a text box is read as ordinary paragraphs")
			blocks := r.story(txt, st, true)
			r.flow.boxed = append(r.flow.boxed, blocks...)
		}
	}
}

func unhex(c byte) (int, bool) {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0'), true
	case c|0x20 >= 'a' && c|0x20 <= 'f':
		return int(c|0x20-'a') + 10, true
	}
	return 0, false
}
