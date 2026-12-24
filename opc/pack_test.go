package opc_test

import (
	"bytes"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/opc"
)

// The number of processors never changes what is written.
func TestWriteSameOnAnyNumberOfProcessors(t *testing.T) {
	p := opc.New()
	for i := range 200 {
		data := []byte("<a>" + strings.Repeat(fmt.Sprintf("<b n=\"%d\"/>", i), 20+i*3) + "</a>")
		if _, err := p.Add(fmt.Sprintf("/word/part%d.xml", i), "application/xml", data); err != nil {
			t.Fatal(err)
		}
	}
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	var want bytes.Buffer
	if _, err := p.WriteTo(&want); err != nil {
		t.Fatal(err)
	}
	runtime.GOMAXPROCS(4)
	var got bytes.Buffer
	if _, err := p.WriteTo(&got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), want.Bytes()) {
		t.Fatalf("%d bytes on four processors, %d on one", got.Len(), want.Len())
	}
	// A failure to write ends the goroutines with it.
	if _, err := p.WriteTo(&short{left: 1000}); err == nil {
		t.Fatal("a writer that is full gave no error")
	}
}

type short struct{ left int }

func (s *short) Write(b []byte) (int, error) {
	if s.left -= len(b); s.left < 0 {
		return 0, fmt.Errorf("full")
	}
	return len(b), nil
}
