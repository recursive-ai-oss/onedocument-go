package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/atomicfile"
	"recursiveai.org/go/onedocument/officecrypt"
)

// useStdin claims standard input, which only one thing can read.
func (c *invocation) useStdin(for_ string) error {
	if c.stdinUsed != "" {
		return usagef("standard input cannot be both %s and %s", c.stdinUsed, for_)
	}
	c.stdinUsed = for_
	return nil
}

// protect remembers a file that was read, so that no output replaces it.
func (c *invocation) protect(path string) {
	if st, err := os.Stat(path); err == nil {
		c.inputs = append(c.inputs, st)
	}
}

// readAll reads all of r, up to the largest input the library takes, and gives
// up when the command is interrupted.
func (c *invocation) readAll(r io.Reader) ([]byte, error) {
	limit := diag.Limits{}.WithDefaults().MaxTotalSize
	type result struct {
		data []byte
		err  error
	}
	done := make(chan result, 1)
	go func() {
		data, err := io.ReadAll(io.LimitReader(r, limit+1))
		done <- result{data, err}
	}()
	select {
	case <-c.ctx.Done():
		return nil, c.ctx.Err()
	case got := <-done:
		if got.err == nil && int64(len(got.data)) > limit {
			got.err = &diag.LimitError{Limit: "MaxTotalSize", Max: limit}
		}
		return got.data, got.err
	}
}

// read returns the content of a file, or of standard input for "-".
func (c *invocation) read(name string) ([]byte, error) {
	if name == "-" {
		if err := c.useStdin("an input"); err != nil {
			return nil, err
		}
		data, err := c.readAll(c.stdin)
		return data, inFile(name, err)
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, inFile(name, err)
	}
	defer f.Close()
	c.protect(name)
	data, err := c.readAll(f)
	return data, inFile(name, err)
}

// open reads a document. The File must be closed before its path is written.
func (c *invocation) open(name string) (*onedocument.File, error) {
	password, err := c.readPassword()
	if err != nil {
		return nil, err
	}
	opts := []onedocument.Option{onedocument.WithPassword(password)}
	if st, err := os.Stat(name); name != "-" && err == nil && st.Mode().IsRegular() {
		// By its path, so that delimited text is known by its name.
		c.protect(name)
		f, err := onedocument.OpenContext(c.ctx, name, opts...)
		return f, inFile(name, err)
	}
	data, err := c.read(name)
	if err != nil {
		return nil, err
	}
	f, err := onedocument.OpenReaderContext(c.ctx, bytes.NewReader(data), int64(len(data)), opts...)
	return f, inFile(name, err)
}

// decrypt returns data as it is, or what an encrypted Office Open XML file
// holds, and says which it was.
func (c *invocation) decrypt(name string, data []byte) ([]byte, bool, error) {
	info, err := format.DetectBytes(data)
	if err != nil || !info.Encrypted {
		// What is wrong with the file is for whoever reads it to say.
		return data, false, nil
	}
	password, err := c.readPassword()
	if err != nil {
		return nil, false, err
	}
	if password == "" {
		return nil, false, inFile(name, diag.NewError(diag.ErrPassword, "encryption.password-required", diag.Location{},
			"the file is encrypted and no password was given"))
	}
	pkg, err := officecrypt.OpenContext(c.ctx, bytes.NewReader(data), int64(len(data)), password)
	if err != nil {
		return nil, false, inFile(name, err)
	}
	plain, err := pkg.Bytes()
	return plain, true, inFile(name, err)
}

type passwordFlags struct {
	value, env, file string
	stdin            bool
}

func (p passwordFlags) given() bool { return p != passwordFlags{} }

func (c *invocation) passwordOptions(set *flag.FlagSet) {
	set.StringVar(&c.password.value, "password", "", "the `password` of an encrypted input; other users of the machine can see arguments")
	set.StringVar(&c.password.env, "password-env", "", "read the password from the environment variable `name`")
	set.StringVar(&c.password.file, "password-file", "", "read the password from the first line of `file`")
	set.BoolVar(&c.password.stdin, "password-stdin", false, "read the password from the first line of standard input")
}

func firstLine(data []byte) string {
	line, _, _ := strings.Cut(string(data), "\n")
	return strings.TrimSuffix(line, "\r")
}

// readPassword returns the password, "" when none was given.
func (c *invocation) readPassword() (string, error) {
	n := 0
	for _, name := range []string{"password", "password-env", "password-file", "password-stdin"} {
		if c.set[name] {
			n++
		}
	}
	switch {
	case n > 1:
		return "", usagef("give the password one way only")
	case n == 0 || c.secret != "":
		return c.secret, nil
	}
	p := c.password
	switch {
	case c.set["password"]:
		c.secret = p.value
	case c.set["password-env"]:
		v, ok := os.LookupEnv(p.env)
		if !ok {
			return "", usagef("the environment variable %s is not set", p.env)
		}
		c.secret = v
	case c.set["password-file"]:
		data, err := c.read(p.file)
		if err != nil {
			return "", err
		}
		c.secret = firstLine(data)
	case p.stdin:
		if err := c.useStdin("the password"); err != nil {
			return "", err
		}
		data, err := c.readAll(io.LimitReader(c.stdin, 1<<16))
		if err != nil {
			return "", err
		}
		c.secret = firstLine(data)
	}
	if c.secret == "" {
		return "", usagef("the password is empty")
	}
	return c.secret, nil
}

// outputs are the files a command writes. Each is written beside its place
// under another name, and all are renamed into place at the end, so that a
// command that fails leaves nothing behind.
type outputs struct {
	c      *invocation
	staged []staged
}

type staged struct {
	path    string
	temp    *atomicfile.Temp
	replace bool // an existing file may be replaced
}

// pending are the files of the outputs that are not yet in place, which a
// second interrupt removes.
var pending struct {
	sync.Mutex
	files map[*atomicfile.Temp]bool
}

func newPending(dir string) *atomicfile.Temp {
	t := atomicfile.NewTemp(dir, ".onedocument-*.tmp")
	pending.Lock()
	defer pending.Unlock()
	if pending.files == nil {
		pending.files = map[*atomicfile.Temp]bool{}
	}
	pending.files[t] = true
	return t
}

// removePending removes every such file and does not let go of the lock, so
// that no further one is named: the process is about to end.
func removePending() {
	pending.Lock()
	for t := range pending.files {
		t.Remove()
	}
}

func (c *invocation) outputs() *outputs { return &outputs{c: c} }

// discard removes what was not put in place.
func (o *outputs) discard() {
	for _, s := range o.staged {
		s.temp.Remove()
		pending.Lock()
		delete(pending.files, s.temp)
		pending.Unlock()
	}
	o.staged = nil
}

func exists(name string) error {
	return &exitError{exitFailure, name + ": the file exists; -force replaces it"}
}

// add writes one output. path may be "-" for standard output, which takes what
// write produces at once. inPlace says that path is the input, to be replaced.
func (o *outputs) add(path string, inPlace bool, write func(io.Writer) error) (err error) {
	c := o.c
	if path == "-" {
		var b bytes.Buffer
		if err := write(&b); err != nil {
			return err
		}
		_, err := c.stdout.Write(b.Bytes())
		return err
	}
	if path == "" {
		return usagef("the name of the output is empty")
	}
	target, mode := path, fs.FileMode(0o644)
	if inPlace {
		// Through a link, so that the file itself is rewritten.
		if target, err = filepath.EvalSymlinks(path); err != nil {
			return inFile(path, err)
		}
	}
	switch st, err := os.Stat(target); {
	case err == nil:
		if !inPlace && slices.ContainsFunc(c.inputs, func(in os.FileInfo) bool { return os.SameFile(in, st) }) {
			if !c.force {
				return exists(path)
			}
			return &exitError{exitFailure, path + ": the output would replace an input"}
		}
		if !st.Mode().IsRegular() {
			return &exitError{exitFailure, path + ": the output is not a regular file"}
		}
		if !inPlace && !c.force {
			return exists(path)
		}
		mode = st.Mode().Perm()
	case !errors.Is(err, fs.ErrNotExist):
		return inFile(path, err)
	default:
		if _, err := os.Lstat(target); err == nil && !c.force {
			return exists(path)
		}
	}
	if slices.ContainsFunc(o.staged, func(s staged) bool { return s.path == target }) {
		return usagef("two outputs have the name %s", path)
	}
	temp := newPending(filepath.Dir(target))
	o.staged = append(o.staged, staged{target, temp, c.force || inPlace})
	err = write(contextWriter{c.ctx, temp})
	if failed := temp.Err(); failed != nil {
		return inFile(path, failed)
	}
	if err != nil {
		return err
	}
	file, err := temp.File()
	if err != nil {
		return inFile(path, err)
	}
	defer func() {
		if e := file.Close(); err == nil {
			err = inFile(path, e)
		}
	}()
	if err := file.Chmod(mode); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		return inFile(path, err)
	}
	return inFile(path, file.Sync())
}

// commit puts every output in its place.
func (o *outputs) commit() error {
	defer o.discard()
	if err := o.c.ctx.Err(); err != nil {
		return err
	}
	var made []string
	for _, s := range o.staged {
		err := put(s)
		if err != nil {
			for _, path := range made {
				os.Remove(path)
			}
			if errors.Is(err, fs.ErrExist) {
				return exists(s.path)
			}
			return inFile(s.path, err)
		}
		if !s.replace {
			made = append(made, s.path)
		}
	}
	return nil
}

func put(s staged) error {
	file, err := s.temp.File()
	if err != nil {
		return err
	}
	temp := file.Name()
	if s.replace {
		return os.Rename(temp, s.path)
	}
	// A link fails when the name has been taken meanwhile; a rename would not.
	err = os.Link(temp, s.path)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	// Not every file system has links.
	if _, err := os.Lstat(s.path); err == nil {
		return fs.ErrExist
	}
	return os.Rename(temp, s.path)
}

// write writes one output and puts it in place.
func (c *invocation) write(path string, inPlace bool, write func(io.Writer) error) error {
	o := c.outputs()
	defer o.discard()
	if err := o.add(path, inPlace, write); err != nil {
		return err
	}
	return o.commit()
}

func (c *invocation) writeBytes(path string, inPlace bool, data []byte) error {
	return c.write(path, inPlace, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

type contextWriter struct {
	ctx context.Context
	w   io.Writer
}

func (w contextWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.w.Write(p)
}

// destination resolves -o and -in-place for a command with one input.
func (c *invocation) destination(input, out string, inPlace bool) (string, bool, error) {
	switch {
	case inPlace && c.set["o"]:
		return "", false, usagef("-o and -in-place cannot both be given")
	case inPlace && input == "-":
		return "", false, usagef("standard input cannot be rewritten in place")
	case inPlace:
		return input, true, nil
	case !c.set["o"]:
		return "", false, usagef("name the output with -o, or give -in-place")
	}
	return out, false, nil
}

// misnamed warns of an output name that says another format than the one
// written.
func (c *invocation) misnamed(path string, wrote format.Format) {
	if path == "-" || filepath.Ext(path) == "" {
		return
	}
	if named := format.ByExtension(path); named != wrote && named != wrote.Flat() {
		c.warnf("%s: the file written is %s, whatever its name says", path, wrote)
	}
}

func one(operands []string, what string) (string, error) {
	if len(operands) != 1 {
		return "", usagef("give one %s", what)
	}
	return operands[0], nil
}

func oneOf(value string, allowed ...string) error {
	if !slices.Contains(allowed, value) {
		return usagef("%q is not one of %s", value, fmt.Sprint(strings.Join(allowed, ", ")))
	}
	return nil
}
