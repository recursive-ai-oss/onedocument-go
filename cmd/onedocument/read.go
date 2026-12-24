package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/inspect"
	"recursiveai.org/go/onedocument/textops"
)

type detected struct {
	File   string `json:"file"`
	Format string `json:"format"`
}

func detectCommand(c *invocation, set *flag.FlagSet) func([]string) error {
	set.BoolVar(&c.json, "json", false, "print JSON")
	return func(names []string) error {
		if len(names) == 0 {
			return usagef("name the files to detect")
		}
		found := []detected{}
		failed := false
		for _, name := range names {
			got, err := c.detect(name)
			var usage *usageError
			if errors.As(err, &usage) {
				return err
			}
			if err != nil {
				c.report(inFile(name, err))
				failed = true
				continue
			}
			found = append(found, detected{name, got})
			if !c.json {
				if err := c.printf("%s: %s\n", printable(name), got); err != nil {
					return err
				}
			}
		}
		if c.json {
			if err := c.printJSON(map[string]any{"files": found}); err != nil {
				return err
			}
		}
		if failed {
			return &exitError{status: exitFailure}
		}
		return nil
	}
}

func (c *invocation) detect(name string) (string, error) {
	var r io.ReaderAt
	var size int64
	if st, err := os.Stat(name); name != "-" && err == nil && st.Mode().IsRegular() {
		f, err := os.Open(name)
		if err != nil {
			return "", err
		}
		defer f.Close()
		r, size = f, st.Size()
	} else {
		data, err := c.read(name)
		if err != nil {
			return "", err
		}
		r, size = bytes.NewReader(data), int64(len(data))
	}
	info, err := format.Detect(r, size, diag.Limits{})
	switch {
	case err != nil:
		return "", err
	case info.Encrypted:
		return "encrypted", nil
	}
	return info.Exact().String(), nil
}

// terminal reports whether w is a device such as a terminal.
func terminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

type extracted struct {
	File   string `json:"file"`
	Format string `json:"format"`
	Text   string `json:"text"`
}

func extractCommand(c *invocation, set *flag.FlagSet) func([]string) error {
	out := set.String("o", "-", "write the text to `file`")
	set.BoolVar(&c.force, "force", false, "replace an existing output")
	set.BoolVar(&c.json, "json", false, "print JSON")
	deleted := set.Bool("deleted", false, "include deleted and moved-from text")
	noHeaders := set.Bool("no-headers-footers", false, "leave out headers and footers")
	noNotes := set.Bool("no-notes", false, "leave out footnotes, endnotes and speaker notes")
	noComments := set.Bool("no-comments", false, "leave out comments")
	labels := set.Bool("list-labels", false, "write list numbers and bullets")
	c.passwordOptions(set)
	return func(names []string) error {
		if len(names) == 0 {
			return usagef("name the files to extract the text of")
		}
		if c.json && *out != "-" {
			return usagef("-json prints to standard output and cannot be given with -o")
		}
		var opts []textops.ExtractOption
		for _, o := range []struct {
			on  bool
			opt func() textops.ExtractOption
		}{
			{*deleted, textops.IncludeDeleted},
			{*noHeaders, textops.WithoutHeadersFooters},
			{*noNotes, textops.WithoutNotes},
			{*noComments, textops.WithoutComments},
			{*labels, textops.WithListLabels},
		} {
			if o.on {
				opts = append(opts, o.opt())
			}
		}
		results := []extracted{}
		var all strings.Builder
		failed, ended := false, true
		for _, name := range names {
			got, err := c.extract(name, opts)
			var usage *usageError
			if errors.As(err, &usage) {
				return err
			}
			if err != nil {
				c.report(inFile(name, err))
				failed = true
				continue
			}
			results = append(results, got)
			// The text of one file does not run into that of the next.
			text := got.Text
			if !ended && text != "" {
				text = "\n" + text
			}
			if text != "" {
				ended = strings.HasSuffix(text, "\n")
			}
			switch {
			case c.json:
			case *out == "-":
				if terminal(c.stdout) {
					text = printableText(text)
				}
				if _, err := io.WriteString(c.stdout, text); err != nil {
					return err
				}
			default:
				all.WriteString(text)
			}
		}
		if c.json {
			if err := c.printJSON(map[string]any{"files": results}); err != nil {
				return err
			}
		}
		switch {
		case failed && *out != "-":
			return &exitError{exitFailure, *out + ": not written"}
		case failed:
			return &exitError{status: exitFailure}
		case *out != "-":
			return c.writeBytes(*out, false, []byte(all.String()))
		}
		return nil
	}
}

func printableText(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = printable(line)
	}
	return strings.Join(lines, "\n")
}

func (c *invocation) extract(name string, opts []textops.ExtractOption) (extracted, error) {
	f, err := c.open(name)
	if err != nil {
		return extracted{}, err
	}
	defer f.Close()
	var b strings.Builder
	if err := f.WriteTextContext(c.ctx, &b, opts...); err != nil {
		return extracted{}, inFile(name, err)
	}
	return extracted{name, f.Format().String(), b.String()}, nil
}

type finding struct {
	Category inspect.Category `json:"category"`
	Part     string           `json:"part"`
	Detail   string           `json:"detail"`
	Count    int              `json:"count"`
}

func findingList(in []inspect.Finding) []finding {
	out := []finding{}
	for _, f := range in {
		out = append(out, finding{f.Category, f.Part, f.Detail, f.Count})
	}
	return out
}

type person struct {
	Role string `json:"role"`
	Name string `json:"name"`
}

// converter reads for inspect, sanitize and redact what is not a package.
func (c *invocation) converter() (inspect.Converter, error) {
	password, err := c.readPassword()
	return onedocument.Converter(onedocument.WithPassword(password)), err
}

func inspectCommand(c *invocation, set *flag.FlagSet) func([]string) error {
	set.BoolVar(&c.json, "json", false, "print JSON")
	c.passwordOptions(set)
	return func(operands []string) error {
		name, err := one(operands, "file to inspect")
		if err != nil {
			return err
		}
		data, err := c.read(name)
		if err != nil {
			return err
		}
		if data, _, err = c.decrypt(name, data); err != nil {
			return err
		}
		conv, err := c.converter()
		if err != nil {
			return err
		}
		got, err := inspect.InspectContext(c.ctx, data, inspect.WithConverter(conv))
		if err != nil {
			return inFile(name, err)
		}
		people := c.people(data)
		if err := c.ctx.Err(); err != nil {
			return inFile(name, err)
		}
		c.warnLosses(name, got.Losses)
		if c.json {
			unexamined := got.Unexamined
			if unexamined == nil {
				unexamined = []string{}
			}
			return c.printJSON(map[string]any{
				"file": name, "format": got.Format.String(), "findings": findingList(got.Findings),
				"people": people, "unexamined": unexamined,
			})
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%s: %s, %d findings\n", printable(name), got.Format, len(got.Findings))
		for _, f := range got.Findings {
			fmt.Fprintf(&b, "  %-22s %s: %s (%d)\n", f.Category, printable(f.Part), printable(f.Detail), f.Count)
		}
		if len(people) > 0 {
			b.WriteString("names:\n")
			for _, p := range people {
				fmt.Fprintf(&b, "  %-22s %s\n", p.Role, printable(short(p.Name)))
			}
		}
		for _, part := range got.Unexamined {
			fmt.Fprintf(&b, "not examined: %s\n", printable(part))
		}
		_, err = io.WriteString(c.stdout, b.String())
		return err
	}
}

// short cuts a value that is too long to be a name.
func short(s string) string {
	const most = 100
	if r := []rune(s); len(r) > most {
		return string(r[:most]) + "..."
	}
	return s
}

// people lists the names a document records; what cannot be opened as one has
// been reported by the inspection.
func (c *invocation) people(data []byte) []person {
	out := []person{}
	f, err := onedocument.OpenReaderContext(c.ctx, bytes.NewReader(data), int64(len(data)), onedocument.WithPassword(c.secret))
	if err != nil {
		return out
	}
	for _, p := range f.People() {
		out = append(out, person{p.Role, p.Name})
	}
	return out
}
