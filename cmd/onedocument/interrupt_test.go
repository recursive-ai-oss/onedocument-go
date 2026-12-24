//go:build unix

package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// halfway runs, in a process of its own, a command stopped in the writing of
// an output. It says on standard output how far it is.
func halfway(how, path string) int {
	c := &invocation{ctx: interruptible(), stdout: os.Stdout}
	err := c.write(path, false, func(w io.Writer) error {
		if how == "preparing" {
			fmt.Println("ready")
			time.Sleep(time.Minute)
		}
		if _, err := io.WriteString(w, "half of it"); err != nil {
			return err
		}
		fmt.Println("ready")
		<-c.ctx.Done()
		if how == "deaf" {
			// Work that does not look at its context.
			fmt.Println("cancelled")
			time.Sleep(time.Minute)
		}
		return c.ctx.Err()
	})
	if err != nil {
		return exitFailure
	}
	return 0
}

func TestMain(m *testing.M) {
	if how := os.Getenv("ONEDOCUMENT_TEST_HALFWAY"); how != "" {
		os.Exit(halfway(how, os.Args[1]))
	}
	os.Exit(m.Run())
}

func TestSignalsLeaveNothing(t *testing.T) {
	for _, test := range []struct {
		name, how string
		signals   []syscall.Signal
		killed    bool // by the last signal, not ending by itself
	}{
		{"interrupt", "listening", []syscall.Signal{syscall.SIGINT}, false},
		{"terminate", "listening", []syscall.Signal{syscall.SIGTERM}, false},
		{"interrupt twice", "deaf", []syscall.Signal{syscall.SIGINT, syscall.SIGINT}, true},
		{"terminate twice", "deaf", []syscall.Signal{syscall.SIGTERM, syscall.SIGTERM}, true},
		{"kill before the first byte", "preparing", []syscall.Signal{syscall.SIGKILL}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, os.Args[0], filepath.Join(dir, "out"))
			child.Env = append(os.Environ(), "ONEDOCUMENT_TEST_HALFWAY="+test.how)
			out, err := child.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := child.Start(); err != nil {
				t.Fatal(err)
			}
			lines := bufio.NewScanner(out)
			for _, s := range test.signals {
				// One line before each signal.
				if !lines.Scan() {
					t.Fatal("the process ended early")
				}
				if err := child.Process.Signal(s); err != nil {
					t.Fatal(err)
				}
			}
			child.Wait()
			status := child.ProcessState.Sys().(syscall.WaitStatus)
			last := test.signals[len(test.signals)-1]
			// A shell may start its jobs with a signal ignored, and then the
			// command cannot be ended by it.
			if test.killed && !signal.Ignored(last) && (!status.Signaled() || status.Signal() != last) ||
				!test.killed && status.ExitStatus() != exitFailure {
				t.Error(child.ProcessState)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
				t.Errorf("left: %v, %v", entries, err)
			}
		})
	}
}
