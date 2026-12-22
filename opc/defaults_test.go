package opc

import "testing"

func TestRemoveDefaultContentType(t *testing.T) {
	p := New()
	p.types.add(typeEntry{key: "bin", name: "bin", value: "application/octet-stream"})
	if !p.RemoveDefaultContentType("BIN") || p.RemoveDefaultContentType("bin") {
		t.Fatal("an unused default is removed once")
	}
	p.types.add(typeEntry{key: "bin", name: "bin", value: "application/octet-stream"})
	if _, err := p.Add("/a.bin", "application/octet-stream", nil); err != nil {
		t.Fatal(err)
	}
	p.types.remove("/a.bin") // the part now relies on the default
	if p.RemoveDefaultContentType("bin") {
		t.Error("a default in use stays")
	}
}
