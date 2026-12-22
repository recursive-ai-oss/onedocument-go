package pptbin

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
)

// action is what an InteractiveInfo container (2.6.8) says happens.
type action struct {
	sound, link              uint32
	kind, verb, jump, target byte
	name                     string
	over                     bool
}

func readAction(b []byte) action {
	a := action{name: cstring(b, 2)}
	d := child(b, rtInteractiveAtom)
	if len(d) >= 13 {
		a.sound, a.link = le.Uint32(d), le.Uint32(d[4:])
		a.kind, a.verb, a.jump, a.target = d[8], d[9], d[10], d[12]
	}
	return a
}

// hyperlink is an ExHyperlinkContainer (2.10.16).
type hyperlink struct{ friendly, target, location string }

var jumps = []string{"", "nextslide", "previousslide", "firstslide", "lastslide", "lastslideviewed", "endshow"}

// allowedSchemes are the schemes a converted link may have. Anything else, a
// script above all, is dropped.
var allowedSchemes = map[string]bool{"http": true, "https": true, "mailto": true, "ftp": true, "ftps": true,
	"file": true, "tel": true, "news": true}

// safeLink returns the form a link target takes in a relationship, or false
// when it may not be kept.
func safeLink(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" || strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7F || r == 0xFFFD }) {
		return "", false
	}
	// Paths are written as references of RFC 3986.
	s = strings.ReplaceAll(s, " ", "%20")
	if strings.HasPrefix(s, `\\`) { // a share of another machine
		return "file:" + strings.ReplaceAll(s, `\`, "/"), true
	}
	colon := strings.IndexByte(s, ':')
	if colon < 0 || strings.ContainsAny(s[:colon], `/\?#`) {
		return strings.ReplaceAll(s, `\`, "/"), true // relative
	}
	if colon == 1 && (s[0]|0x20) >= 'a' && (s[0]|0x20) <= 'z' { // a drive letter
		return "file:///" + strings.ReplaceAll(s, `\`, "/"), true
	}
	return s, allowedSchemes[strings.ToLower(s[:colon])]
}

// linkXML writes the hyperlink element of the name for an action, adding the
// relationship it needs to the page. It is empty when there is nothing to
// write.
func (c *conversion) linkXML(p *page, name string, a action) (string, error) {
	if a.sound != 0 {
		c.omit("ppt.objects", "a sound played by a link is left out")
	}
	var relationship, verb string
	jump := func(i int) {
		if i > 0 && i < len(jumps) {
			verb = "ppaction://hlinkshowjump?jump=" + jumps[i]
		}
	}
	switch a.kind {
	case 1: // a macro
		verb = "ppaction://macro?name=" + a.name
	case 2: // a program
		c.omit("ppt.macros", "a link that runs a program is left out")
	case 3:
		jump(int(a.jump))
	case 4:
		link, found := c.links[a.link]
		switch {
		case a.target <= 3:
			jump(int(a.target) + 1)
		case a.target == 6: // a custom show
			show := link.location
			if show == "" {
				show = a.name
			}
			if id, ok := c.shows[show]; ok {
				verb = "ppaction://customshow?id=" + itoa(id)
			} else {
				c.omit("ppt.shapes", "a link to a custom show that is not there is left out")
			}
		case !found:
			c.defect("ppt.link", "a link names a hyperlink that is not there")
		default:
			// "slide identifier,number,title" leads to a slide of this file
			// (2.10.20); some writers give nothing else.
			if link.target == "" {
				first, _, _ := strings.Cut(link.location, ",")
				id, err := strconv.ParseUint(first, 10, 32)
				if part := c.slideParts[uint32(id)]; err == nil && part != nil {
					rid, err := c.relate(p.part, relSlide, part)
					if err != nil {
						return "", err
					}
					relationship, verb = rid, "ppaction://hlinksldjump"
					break
				}
			}
			url := link.target
			if url != "" && link.location != "" {
				url += "#" + link.location
			}
			safe, ok := safeLink(url)
			if !ok {
				c.omit("ppt.shapes", "a link whose target is not allowed is left out")
				return "", nil
			}
			rels, err := p.part.Relationships()
			if err != nil {
				return "", err
			}
			relationship = p.external[safe]
			if relationship == "" {
				relationship = rels.AddExternal(relHyperlink, safe).ID
				p.external[safe] = relationship
			}
		}
	case 5:
		verb = "ppaction://ole?verb=" + itoa(int(a.verb))
	case 6:
		verb = "ppaction://media"
	case 7:
		if id, ok := c.shows[a.name]; ok {
			verb = "ppaction://customshow?id=" + itoa(id)
		}
	}
	if relationship == "" && verb == "" {
		return "", nil
	}
	x := "<a:" + name + ` r:id="` + relationship + `"`
	if verb != "" {
		x += ` action="` + esc(verb) + `"`
	}
	return x + "/>", nil
}

func (c *conversion) omit(code, message string) {
	c.loss.Add(code, diag.Omitted, diag.Location{}, message)
}

func (c *conversion) approximate(code, message string) {
	c.loss.Add(code, diag.Approximated, diag.Location{}, message)
}

func (c *conversion) defect(code, message string) {
	c.log.Add(diag.Defect{Code: code, Severity: diag.Dropped, Message: message, Location: diag.At(streamDocument, 0)})
}
