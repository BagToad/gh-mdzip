// Package native invokes the installed GitHub CLI without a shell.
package native

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
)

type Streams struct {
	In  io.Reader
	Out io.Writer
	Err io.Writer
}

type Client interface {
	Run([]string, Streams) error
	Output(...string) ([]byte, error)
	Path() string
}

type CLI struct {
	Executable string
}

func Find() (*CLI, error) {
	path := os.Getenv("GH_PATH")
	if path == "" {
		var err error
		path, err = exec.LookPath("gh")
		if err != nil {
			return nil, fmt.Errorf("find native gh: %w", err)
		}
	}
	if !filepath.IsAbs(path) {
		return nil, errors.New("native gh must have an absolute executable path")
	}
	return &CLI{Executable: path}, nil
}

func (c *CLI) Path() string { return c.Executable }

// ExitError indicates that gh already wrote its own diagnostics.
type ExitError struct {
	Code int
}

func (e *ExitError) Error() string { return fmt.Sprintf("native gh exited with status %d", e.Code) }

func (c *CLI) Run(args []string, streams Streams) error {
	cmd := exec.Command(c.Executable, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = streams.In, streams.Out, streams.Err
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, forwardedSignals()...)
	defer signal.Stop(signals)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start native gh: %w", err)
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case sig := <-signals:
				if err := cmd.Process.Signal(sig); err != nil && !errors.Is(err, os.ErrProcessDone) {
					fmt.Fprintf(streams.Err, "gh mdzip: forward signal: %v\n", err)
				}
			case <-done:
				return
			}
		}
	}()
	if err := cmd.Wait(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return &ExitError{Code: exitCode(exit)}
		}
		return fmt.Errorf("wait for native gh: %w", err)
	}
	return nil
}

func (c *CLI) Output(args ...string) ([]byte, error) {
	cmd := exec.Command(c.Executable, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("gh %s: %w: %s", args[0], err, out)
	}
	return out, nil
}
