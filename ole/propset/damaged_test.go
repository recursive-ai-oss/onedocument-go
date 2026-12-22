package propset

import "testing"

func TestDamaged(t *testing.T) {
	b, err := (&Stream{Sets: []*Set{NewSet(SummaryInformation)}}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if Damaged(b) || !Damaged(b[:len(b)-4]) || !Damaged([]byte("no")) {
		t.Error(Damaged(b), Damaged(b[:len(b)-4]), Damaged([]byte("no")))
	}
}
