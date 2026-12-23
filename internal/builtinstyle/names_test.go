package builtinstyle

import "testing"

func TestName(t *testing.T) {
	for _, c := range []struct {
		id, level int
		want      string
	}{
		{26, 0, "Good"}, {29, 0, "Accent1"}, {30, 0, "20% - Accent1"}, {52, 0, "60% - Accent6"},
		{53, 0, "Explanatory Text"}, {2, 6, "ColLevel_7"}, {1, 255, ""}, {12, 0, ""}, {-1, 0, ""},
	} {
		if got, ok := Name(c.id, c.level); got != c.want || ok != (c.want != "") {
			t.Errorf("Name(%d, %d) = %q, %v, want %q", c.id, c.level, got, ok, c.want)
		}
	}
}
