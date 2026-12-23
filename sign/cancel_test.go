package sign_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/sign"
)

// Cancelled at any look at the context, the operations give its error and no
// result.
func TestCancel(t *testing.T) {
	ca := newAuthority()
	key, cert := ca.issue(2, now.AddDate(1, 0, 0))
	dir := t.TempDir()
	in, out := filepath.Join(dir, "in.docm"), filepath.Join(dir, "out.docm")
	macros := docm("Sub A()\r\nEnd Sub\r\n")
	if err := os.WriteFile(in, docx(), 0o600); err != nil {
		t.Fatal(err)
	}
	signed := must(sign.SignMacros(macros, key, cert))
	for name, run := range map[string]func(context.Context) error{
		"sign file": func(ctx context.Context) error { return sign.SignFileContext(ctx, in, out, key, cert) },
		"sign macros": func(ctx context.Context) error {
			made, err := sign.SignMacrosContext(ctx, macros, key, cert)
			if err != nil && made != nil {
				t.Error("a cancelled signing handed out a document")
			}
			return err
		},
		"verify macros": func(ctx context.Context) error {
			_, err := sign.VerifyMacrosContext(ctx, signed, ca.trusting()...)
			return err
		},
	} {
		count := stop.NewCounter(-1)
		if err := run(count); err != nil {
			t.Fatal(name, err)
		}
		os.Remove(out)
		// One look on entry and one when done would not stop anything.
		if count.Looks() < 3 {
			t.Error(name, "looks", count.Looks())
		}
		for after := range count.Looks() {
			if err := run(stop.NewCounter(after)); !errors.Is(err, context.Canceled) {
				t.Error(name, after, err)
			}
			if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
				t.Fatal(name, after, "a file was left")
			}
		}
	}
}
