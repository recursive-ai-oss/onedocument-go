package richtext

import (
	"reflect"
	"strings"
	"testing"
)

var options = Options{Link: func(u string) bool { return strings.HasPrefix(u, "https:") }}

func TestMarkdownAndHTMLAgree(t *testing.T) {
	md := Markdown("## A *b **c***\n\n- d\n    - e\n\n[f](https://e/) `g*`\nh_i_j", options)
	html := HTML("<h2>A <i>b <b>c</b></i></h2><ul><li>d<ul><li>e</li></ul></li></ul><p><a href='https://e/'>f</a> <code>g*</code> h_i_j</p>", options)
	if !reflect.DeepEqual(md, html) {
		t.Errorf("markdown %+v\nhtml     %+v", md, html)
	}
}

func FuzzRead(f *testing.F) {
	f.Add("<p onclick=1>a <b>b</b><table><tr><td>c</td></tr></table><ol><li><a href=javascript:x>d")
	f.Add("# a\n> > - **b [c](d(e)) `f\n```\ng\n![h](i) <j> \\*")
	f.Fuzz(func(t *testing.T, s string) {
		for _, r := range []Result{HTML(s, options), Markdown(s, options)} {
			for _, b := range r.Blocks {
				if b.Heading < 0 || b.Heading > 6 || b.List != nil && (b.List.Level < 0 || b.List.Level > 8 || b.List.List < 0) {
					t.Fatalf("%+v", b)
				}
			}
		}
	})
}
