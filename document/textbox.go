package document

import (
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

const (
	nsWPS = "http://schemas.microsoft.com/office/word/2010/wordprocessingShape"
	nsVML = "urn:schemas-microsoft-com:vml"
)

// TextBox is a text box anchored in a story.
type TextBox struct {
	// Content is the text of the box, edited like any story. Word's copy of a
	// box for older readers is brought up to date when the document is written.
	Content *Story
	// Host is the story that holds the shape.
	Host *Story
	// VML reports a box drawn as a VML shape, not a DrawingML one.
	VML bool
	// Frames is the number of shapes the text flows through, 1 for a box that
	// is not linked to others; it counts no further than 256.
	Frames int
}

// TextBoxes returns the text boxes of every story, story by story; a box
// inside a box follows it. The paragraphs of one box are reached through its
// Content, never through its host.
func (d *Document) TextBoxes() ([]TextBox, error) {
	stories, err := d.Stories()
	if err != nil {
		return nil, err
	}
	var (
		out   []TextBox
		host  *Story
		links = map[*markup.Document]*boxLinks{}
	)
	for _, s := range stories {
		if s.kind != TextBoxStory {
			host = s
			continue
		}
		doc := s.node.Document()
		if links[doc] == nil {
			links[doc] = readBoxLinks(doc)
		}
		box := TextBox{Content: s, Host: host, Frames: 1}
		holder := s.node.Parent()
		switch name := holder.Name(); {
		case name.Space == nsVML:
			box.VML = true
			seen := map[string]bool{}
			for next := nextBox(holder); next != "" && !seen[next] && box.Frames < maxFrames; next = links[doc].next[next] {
				seen[next] = true
				box.Frames++
			}
		case name.Space == nsWPS:
			if id, ok := holder.Attr("", "id"); ok {
				box.Frames = min(maxFrames, 1+links[doc].followers[id])
			}
		}
		out = append(out, box)
	}
	return out, nil
}

// maxFrames bounds the chain that is followed from a box, so that a file with
// one long chain cannot make listing its boxes take quadratic time.
const maxFrames = 256

// boxLinks is how the boxes of one part are chained.
type boxLinks struct {
	followers map[string]int    // of a DrawingML chain, by its id
	next      map[string]string // of a VML shape, by its id
}

func readBoxLinks(doc *markup.Document) *boxLinks {
	l := &boxLinks{followers: map[string]int{}, next: map[string]string{}}
	for n := range doc.Root().Descendants() {
		switch {
		case n.Is(nsWPS, "linkedTxbx"):
			if id, ok := n.Attr("", "id"); ok {
				l.followers[id]++
			}
		case n.Is(nsVML, "textbox"):
			if id, ok := n.Parent().Attr("", "id"); ok {
				l.next[id] = nextBox(n)
			}
		}
	}
	return l
}

// nextBox returns the id of the shape a v:textbox flows into, from the
// mso-next-textbox property of its style.
func nextBox(textbox markup.Node) string {
	style, _ := textbox.Attr("", "style")
	for property := range strings.SplitSeq(style, ";") {
		name, value, _ := strings.Cut(property, ":")
		if strings.TrimSpace(name) == "mso-next-textbox" {
			return strings.TrimPrefix(strings.TrimSpace(value), "#")
		}
	}
	return ""
}
