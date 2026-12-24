// Command onedocument works on Word, Excel and PowerPoint documents from a
// terminal or a script: it tells what a file is, extracts its text, converts
// and renders it, fills templates, recalculates workbooks, finds and removes
// hidden content, redacts, checks accessibility, and signs and verifies.
//
// Run "onedocument help" for the commands, and see docs/command.md for the
// exit statuses and the rules on files.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/inspect"
	"recursiveai.org/go/onedocument/redact"
)

// The exit statuses.
const (
	exitOK         = 0
	exitFailure    = 1 // an input cannot be read or processed, or an output written
	exitUsage      = 2 // the command line is wrong
	exitProblem    = 3 // the command ran and found something wrong
	exitUnverified = 4 // a redaction or sanitising could not be verified
)

// version is set by the linker for builds that are not made from a tagged
// module: -ldflags "-X main.version=1.2.3".
var version string

func main() {
	// A crash in a goroutine of the library prints no traces.
	debug.SetTraceback("none")
	os.Exit(run(interruptible(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// interruptible returns a context that the first interrupt cancels, so that
// the command ends in its own time. A second one ends the process at once,
// without the files it had not finished.
func interruptible() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-signals
		cancel()
		second := <-signals
		removePending()
		// Ended by the signal itself where a process can send it, so that the
		// shell sees an interrupted command.
		signal.Reset(second)
		if self, err := os.FindProcess(os.Getpid()); err == nil && self.Signal(second) == nil {
			time.Sleep(time.Second)
		}
		os.Exit(exitFailure)
	}()
	return ctx
}

// usageError is a wrong command line.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usagef(f string, a ...any) error { return &usageError{fmt.Sprintf(f, a...)} }

// exitError ends the command with a status; an empty message says nothing more.
type exitError struct {
	status int
	msg    string
}

func (e *exitError) Error() string { return e.msg }

// fileError is an error about one named file.
type fileError struct {
	name string
	err  error
}

func (e *fileError) Error() string { return e.name + ": " + message(e.err) }
func (e *fileError) Unwrap() error { return e.err }

func inFile(name string, err error) error {
	var f *fileError
	if err == nil || errors.As(err, &f) {
		return err
	}
	if name == "-" {
		name = "standard input"
	}
	return &fileError{name, err}
}

// message is an error without what only repeats the context it is printed in.
func message(err error) string {
	if named, ok := err.(*fileError); ok {
		return named.Error()
	}
	if path, ok := err.(*fs.PathError); ok {
		return path.Err.Error()
	}
	s := err.Error()
	switch {
	case errors.Is(err, context.Canceled):
		s = "interrupted"
	case errors.Is(err, inspect.ErrNotVerified), errors.Is(err, redact.ErrNotVerified):
		s = "not verified, so nothing was written: " + s
	}
	return strings.ReplaceAll(s, "onedocument: ", "")
}

// printable replaces the control characters that a name or a value from a file
// could use to drive a terminal.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' || r >= 0x7f && r <= 0x9f || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 {
			return '?'
		}
		return r
	}, s)
}

// command is one of the commands.
type command struct {
	name, usage, summary, detail, example string
	// setup defines the flags and returns what runs the command.
	setup func(c *invocation, fs *flag.FlagSet) func(operands []string) error
}

// invocation is one run of the command.
type invocation struct {
	ctx            context.Context
	stdin          io.Reader
	stdout, stderr io.Writer
	set            map[string]bool // the flags given

	json      bool
	force     bool
	password  passwordFlags
	secret    string // the password, once read
	stdinUsed string // what reads standard input
	inputs    []os.FileInfo
}

func (c *invocation) warnf(f string, a ...any) {
	fmt.Fprintf(c.stderr, "onedocument: warning: %s\n", printable(fmt.Sprintf(f, a...)))
}

func (c *invocation) report(err error) {
	fmt.Fprintf(c.stderr, "onedocument: %s\n", printable(message(err)))
}

func (c *invocation) warnLosses(name string, losses *diag.LossReport) {
	if losses.Lossless() {
		return
	}
	for _, l := range losses.Losses() {
		times := ""
		if l.Count > 1 {
			times = fmt.Sprintf(" (%d times)", l.Count)
		}
		c.warnf("%s: %s%s", name, l.Message, times)
	}
}

func (c *invocation) printf(f string, a ...any) error {
	_, err := fmt.Fprintf(c.stdout, f, a...)
	return err
}

func (c *invocation) printJSON(v any) error {
	e := json.NewEncoder(c.stdout)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	return e.Encode(v)
}

// once refuses a flag given twice, of which one value would be ignored.
type once struct {
	flag.Value
	seen *bool
}

func (o once) Set(s string) error {
	if *o.seen {
		return errors.New("the option is given twice")
	}
	*o.seen = true
	return o.Value.Set(s)
}

func (o once) IsBoolFlag() bool {
	b, ok := o.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

// list is a flag that may be given several times.
type list []string

func (l *list) String() string     { return strings.Join(*l, ",") }
func (l *list) Set(s string) error { *l = append(*l, s); return nil }

func flagSet(cmd *command, c *invocation) (*flag.FlagSet, func([]string) error) {
	set := flag.NewFlagSet(cmd.name, flag.ContinueOnError)
	set.SetOutput(io.Discard)
	set.Usage = func() {}
	do := cmd.setup(c, set)
	set.VisitAll(func(f *flag.Flag) {
		if _, repeats := f.Value.(*list); !repeats {
			f.Value = once{f.Value, new(bool)}
		}
	})
	return set, do
}

// parse reads the flags wherever they stand among the operands, up to "--".
func parse(set *flag.FlagSet, args []string) (operands []string, err error) {
	for {
		if err := set.Parse(args); err != nil {
			return nil, err
		}
		rest := set.Args()
		if len(rest) == 0 {
			return operands, nil
		}
		if n := len(args) - len(rest); n > 0 && args[n-1] == "--" {
			return append(operands, rest...), nil
		}
		operands, args = append(operands, rest[0]), rest[1:]
	}
}

func find(name string) *command {
	if i := slices.IndexFunc(commands, func(c *command) bool { return c.name == name }); i >= 0 {
		return commands[i]
	}
	return nil
}

// run is the whole command, apart from the process it runs in.
func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) (status int) {
	c := &invocation{ctx: ctx, stdin: stdin, stdout: stdout, stderr: stderr, set: map[string]bool{}}
	defer func() {
		if r := recover(); r != nil {
			c.report(fmt.Errorf("internal error: %v", r))
			status = exitFailure
		}
	}()
	if len(args) == 0 {
		overview(stderr)
		return exitUsage
	}
	name, args := args[0], args[1:]
	switch name {
	case "help", "-h", "-help", "--help":
		if len(args) == 0 {
			overview(stdout)
			return exitOK
		}
		cmd := find(args[0])
		if cmd == nil || len(args) > 1 {
			c.report(usagef("help takes the name of one command"))
			return exitUsage
		}
		help(stdout, cmd, c)
		return exitOK
	case "version", "-version", "--version":
		if len(args) > 0 {
			c.report(usagef("version takes no arguments"))
			return exitUsage
		}
		if c.printf("onedocument %s\n", versionString()) != nil {
			return exitFailure
		}
		return exitOK
	}
	cmd := find(name)
	if cmd == nil {
		c.report(usagef("unknown command %q; run \"onedocument help\"", name))
		return exitUsage
	}
	set, do := flagSet(cmd, c)
	operands, err := parse(set, args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		help(stdout, cmd, c)
		return exitOK
	case err != nil:
		err = &usageError{err.Error()}
	default:
		set.Visit(func(f *flag.Flag) { c.set[f.Name] = true })
		err = do(operands)
	}
	if err == nil {
		return exitOK
	}
	var usage *usageError
	var exit *exitError
	switch {
	case errors.As(err, &usage):
		c.report(err)
		fmt.Fprintf(stderr, "usage: onedocument %s\nRun \"onedocument help %s\" for the options.\n", cmd.usage, cmd.name)
		return exitUsage
	case errors.As(err, &exit):
		if exit.msg != "" {
			c.report(err)
		}
		return exit.status
	case errors.Is(err, syscall.EPIPE):
		// Whoever was reading has stopped: there is nobody to tell.
		return exitFailure
	}
	if errors.Is(err, diag.ErrPassword) && !c.password.given() {
		if set.Lookup("password") != nil {
			err = fmt.Errorf("%w (see the -password options)", err)
		}
	}
	c.report(err)
	if errors.Is(err, inspect.ErrNotVerified) || errors.Is(err, redact.ErrNotVerified) {
		return exitUnverified
	}
	return exitFailure
}

func versionString() string {
	if version != "" && strings.ContainsRune(version, '.') {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		if v := strings.TrimPrefix(info.Main.Version, "v"); v != "" && v != "(devel)" {
			return v
		}
	}
	return "0.0.0-dev"
}

func overview(w io.Writer) {
	fmt.Fprint(w, "onedocument works on Word, Excel and PowerPoint documents.\n\nUsage:\n\n\tonedocument <command> [options] <files>\n\nCommands:\n\n")
	for _, c := range commands {
		fmt.Fprintf(w, "\t%-10s %s\n", c.name, c.summary)
	}
	fmt.Fprint(w, `	version    print the version
	help       describe a command: onedocument help render

A file named "-" is standard input or output. Options may stand before or
after the files; "--" ends them. No existing file is replaced without -force
or -in-place.

Exit status: 0 done, 1 failed, 2 wrong command line, 3 a problem was found,
4 a redaction or sanitising could not be verified.

Example:

	onedocument convert report.docx report.pdf
`)
}

func help(w io.Writer, cmd *command, c *invocation) {
	set, _ := flagSet(cmd, c)
	fmt.Fprintf(w, "Usage: onedocument %s\n\n%s\n\nOptions:\n\n", cmd.usage, cmd.detail)
	set.VisitAll(func(f *flag.Flag) {
		value, text := flag.UnquoteUsage(f)
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			value = ""
		} else if value == "" || value == "value" {
			value = "value"
		}
		fmt.Fprintf(w, "  %s\n    \t%s\n", strings.TrimSpace("-"+f.Name+" "+value), text)
	})
	fmt.Fprintf(w, "\nExample:\n\n\t%s\n", strings.ReplaceAll(cmd.example, "\n", "\n\t"))
}
