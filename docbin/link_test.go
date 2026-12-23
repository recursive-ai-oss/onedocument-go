package docbin

import "testing"

// A link is carried over only to a file on a drive: opening a network or other
// address would reach out to whatever it names.
func TestDriveURL(t *testing.T) {
	for path, want := range map[string]string{
		`C:\work\my book #1.xlsx`: "file:///C:\\work\\my%20book%20%231.xlsx",
		`\\server\share\a.xlsx`:   "",
		"http://example.com/a":    "",
		"javascript:alert(1)":     "",
		"a.xlsx":                  "",
	} {
		if got := driveURL(path); got != want {
			t.Errorf("driveURL(%q) = %q, want %q", path, got, want)
		}
	}
}
