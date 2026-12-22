package docbin

import "strings"

// ExtractText returns the text of every part of the file, without converting
// it: the main text first, then footnotes, endnotes, comments, headers and
// footers, and text boxes. A paragraph ends with a newline, a cell of a table
// with a tab and a row with a newline. Fields show their results and never
// their instructions; text deleted under tracked changes is left out.
func (f *File) ExtractText() (string, error) {
	var b strings.Builder
	type row struct {
		end    int
		rowEnd bool
	}
	var paras []row
	var work int64
	for i := range f.paras {
		p := &f.paras[i]
		list := f.paraSprms(p)
		if err := f.spend(&work, list); err != nil {
			return "", err
		}
		_, _, rowEnd := tableMarks(list, p.mark)
		paras = append(paras, row{p.end, rowEnd})
	}
	// What is deleted and what is special, by run.
	type mark struct{ deleted, special bool }
	marks := make([]mark, len(f.chars))
	for i := range f.chars {
		list := f.runSprms(&f.chars[i])
		if err := f.spend(&work, list); err != nil {
			return "", err
		}
		for _, s := range list {
			switch s.Code {
			case 0x0800:
				marks[i].deleted = s.u8() != 0
			case 0x0855:
				marks[i].special = s.u8() != 0
			}
		}
	}
	for _, kind := range []StoryKind{StoryMain, StoryFootnotes, StoryEndnotes, StoryComments, StoryHeaders, StoryTextBoxes, StoryHeaderTextBoxes} {
		story := f.storyOf(kind)
		if story.Length == 0 {
			continue
		}
		var out []rune
		var instruction []bool // of the fields that are open
		hidden := 0            // how many of them are in their instruction
		run, para := 0, 0
		start := len(out)
		var high uint16
		for cp := story.Start; cp < story.End(); cp++ {
			for run < len(f.chars)-1 && f.chars[run].end <= cp {
				run++
			}
			for para < len(paras)-1 && paras[para].end <= cp {
				para++
			}
			u := f.text[cp]
			m := marks[run]
			if m.special {
				switch u {
				case 0x13:
					instruction = append(instruction, true)
					hidden++
				case 0x14:
					if n := len(instruction); n > 0 && instruction[n-1] {
						instruction[n-1] = false
						hidden--
					}
				case 0x15:
					if n := len(instruction); n > 0 {
						if instruction[n-1] {
							hidden--
						}
						instruction = instruction[:n-1]
					}
				}
				if u != 0x09 && u != 0x0D && u != 0x0C {
					continue
				}
			}
			if hidden > 0 || m.deleted {
				continue
			}
			switch {
			case u == 0x07:
				switch {
				case paras[para].rowEnd:
					if n := len(out); n > start && out[n-1] == '\t' {
						out[n-1] = '\n'
					} else {
						out = append(out, '\n')
					}
				default:
					out = append(out, '\t')
				}
			case u == 0x0D, u == 0x0B, u == 0x0C, u == 0x0E:
				out = append(out, '\n')
			case u == 0x1E:
				out = append(out, '-')
			case u == 0x09:
				out = append(out, '\t')
			case u < 0x20:
			case u >= 0xD800 && u < 0xDC00:
				high = u
			case u >= 0xDC00 && u < 0xE000:
				if high != 0 {
					out = append(out, 0x10000+rune(high-0xD800)<<10+rune(u-0xDC00))
					high = 0
				}
			default:
				out = append(out, rune(u))
			}
		}
		if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
			b.WriteByte('\n')
		}
		b.WriteString(string(out))
	}
	return b.String(), nil
}
