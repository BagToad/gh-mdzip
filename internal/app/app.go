// Package app implements the extension's small command surface and native dispatch.
package app

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"

	"github.com/BagToad/gh-mdzip/internal/bundle"
	"github.com/BagToad/gh-mdzip/internal/native"
	"github.com/BagToad/gh-mdzip/internal/setup"
)

const help = `gh mdzip: one document, ready to attach.

Usage:
  gh mdzip issue {create|edit|comment} [native flags] --attach report.mdz
  gh mdzip pr    {create|edit|comment} [native flags] --attach report.mdz
  gh mdzip setup {bash|zsh|fish|powershell}
  gh mdzip --version

The MDZip entry-point Markdown becomes the body. Referenced images and videos
are uploaded by the GitHub CLI. Other native arguments and attachments keep working.
Without an MDZip, commands pass through unchanged.

Use one MDZip per command, without another body, template, editor, or recovery
source. Use Markdown links/images for local media; HTML local media is rejected.
Only the entry point is published, not linked pages or unused archive files.
Requires GitHub CLI 2.103.0 or newer. Learn more: https://mdzip.org/
`

func Run(version string, args []string, in io.Reader, out, stderr io.Writer) int {
	if len(args) == 0 || (len(args) == 1 && (args[0] == "--help" || args[0] == "-h")) {
		fmt.Fprint(out, help)
		return 0
	}
	if len(args) == 1 && args[0] == "--version" {
		fmt.Fprintf(out, "gh-mdzip %s\n", version)
		return 0
	}
	client, err := native.Find()
	if err != nil {
		fmt.Fprintf(stderr, "gh mdzip: %v\n", err)
		return 1
	}
	return (&application{client: client, io: native.Streams{In: in, Out: out, Err: stderr}}).execute(args)
}

type application struct {
	client native.Client
	io     native.Streams
}

func (a *application) execute(args []string) int {
	if err := a.run(args); err != nil {
		var exit *native.ExitError
		if errors.As(err, &exit) {
			return exit.Code
		}
		fmt.Fprintf(a.io.Err, "gh mdzip: %v\n", err)
		return 1
	}
	return 0
}

func (a *application) run(args []string) (result error) {
	if args[0] == "setup" {
		if len(args) != 2 {
			return fmt.Errorf("usage: gh mdzip setup {bash|zsh|fish|powershell}")
		}
		script, err := setup.Script(args[1], a.client.Path())
		if err != nil {
			return err
		}
		_, err = io.WriteString(a.io.Out, script)
		return err
	}
	original := args
	if !potentialAttachment(args) {
		return a.client.Run(original, a.io)
	}
	var v *invocation
	var target attachment
	var path string
	for depth := 0; ; depth++ {
		var err error
		v, err = parse(args)
		if err != nil || v.enabled("help") {
			return a.client.Run(original, a.io)
		}
		target, path, err = v.mdzip()
		if err != nil {
			return err
		}
		if path == "" {
			return a.client.Run(original, a.io)
		}
		if v.supported() {
			break
		}
		if depth >= 8 {
			return fmt.Errorf("command alias expansion is recursive or too deep")
		}
		expanded, found, err := expandAlias(a.client, args, v)
		if err != nil {
			return err
		}
		if !found {
			return a.client.Run(original, a.io)
		}
		args = expanded
	}
	if err := v.preflight(); err != nil {
		return err
	}
	if err := a.checkVersion(); err != nil {
		return err
	}
	prepared, err := bundle.Prepare(path)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	defer func() {
		if err := prepared.Close(); err != nil {
			if result == nil {
				result = fmt.Errorf("remove temporary MDZip files: %w", err)
			} else {
				fmt.Fprintf(a.io.Err, "gh mdzip: remove temporary MDZip files: %v\n", err)
			}
		}
	}()
	if len(prepared.Attachments)+len(v.attachments)-1 > 50 {
		return fmt.Errorf("expanded attachments exceed the native limit of 50 files")
	}
	return a.client.Run(v.replace(args, target, prepared.BodyFile, prepared.Attachments), a.io)
}

var ghVersion = regexp.MustCompile(`gh version (\d+)\.(\d+)\.`)

func (a *application) checkVersion() error {
	raw, err := a.client.Output("--version")
	if err != nil {
		return err
	}
	match := ghVersion.FindSubmatch(raw)
	if match == nil {
		return fmt.Errorf("cannot determine native gh version; gh 2.103.0 or newer is required")
	}
	major, _ := strconv.Atoi(string(match[1]))
	minor, _ := strconv.Atoi(string(match[2]))
	if major < 2 || (major == 2 && minor < 103) {
		return fmt.Errorf("MDZip attachments require gh 2.103.0 or newer; upgrade native gh")
	}
	return nil
}
