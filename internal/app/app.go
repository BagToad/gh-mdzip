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

const help = `gh mdzip: one document, ready to post.

Usage:
  gh mdzip issue {create|edit|comment} [native flags] --body-file report.mdz
  gh mdzip pr    {create|edit|comment} [native flags] -F report.mdz
  gh mdzip setup {bash|zsh|fish|powershell}
  gh mdzip --version

The MDZip entry-point Markdown becomes the body. Referenced images and videos
are uploaded by the GitHub CLI. Other native arguments and attachments keep working.
Without an MDZip, commands pass through unchanged.

--attach report.mdz remains supported. Ordinary image/video attachments can be
added to either form. Use one archive and no other --body or --body-file source,
even empty values. Nonempty --template and --recover conflict with archive bodies.
Create commands can use --editor; comment commands cannot. --fill keeps working.
--web and PR --dry-run require a text-only archive and no attachments; comment
--web and --delete-last cannot take an archive body. False boolean flags are inert.
PR --web cannot use --fill or --fill-first: that native path replaces the body.
Use Markdown links/images for local media; HTML local media is rejected.
Only the entry point is published, not linked pages or unused archive files.
Requires GitHub CLI 2.103.0 or newer. Learn more: https://mdzip.org/
`

func Run(version string, args []string, in io.Reader, out, stderr io.Writer) int {
	dispatch := len(args) > 0 && args[0] == "--"
	if dispatch {
		args = args[1:]
	}
	if !dispatch && (len(args) == 0 || (len(args) == 1 && (args[0] == "--help" || args[0] == "-h"))) {
		fmt.Fprint(out, help)
		return 0
	}
	if !dispatch && len(args) == 1 && args[0] == "--version" {
		fmt.Fprintf(out, "gh-mdzip %s\n", version)
		return 0
	}
	client, err := native.Find()
	if err != nil {
		fmt.Fprintf(stderr, "gh mdzip: %v\n", err)
		return 1
	}
	a := &application{client: client, io: native.Streams{In: in, Out: out, Err: stderr}}
	if !dispatch && args[0] == "setup" {
		return a.status(a.configure(args[1:]))
	}
	return a.execute(args)
}

type application struct {
	client native.Client
	io     native.Streams
}

func (a *application) execute(args []string) int {
	return a.status(a.run(args))
}

func (a *application) status(err error) int {
	if err != nil {
		var exit *native.ExitError
		if errors.As(err, &exit) {
			return exit.Code
		}
		fmt.Fprintf(a.io.Err, "gh mdzip: %v\n", err)
		return 1
	}
	return 0
}

func (a *application) configure(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: gh mdzip setup {bash|zsh|fish|powershell}")
	}
	script, err := setup.Script(args[0], a.client.Path())
	if err != nil {
		return err
	}
	_, err = io.WriteString(a.io.Out, script)
	return err
}

func (a *application) run(args []string) (result error) {
	original := args
	var err error
	args, err = a.resolveAliases(args)
	if err != nil {
		return err
	}
	at := scan(args, nativeFlags()).commandAt
	if at < 0 || (args[at] != "issue" && args[at] != "pr") {
		return a.client.Run(original, a.io)
	}
	v, err := parse(args)
	if err != nil {
		if possibleArchive(args) {
			return fmt.Errorf("cannot safely process MDZip body flags: %w", err)
		}
		return a.client.Run(original, a.io)
	}
	if !v.supported() || v.enabled("help") {
		return a.client.Run(original, a.io)
	}
	source, err := v.mdzip()
	if err != nil {
		return err
	}
	if source == nil {
		return a.client.Run(original, a.io)
	}
	if err := v.preflight(*source); err != nil {
		return err
	}
	if err := a.checkVersion(); err != nil {
		return err
	}
	prepared, err := bundle.Prepare(source.path)
	if err != nil {
		return fmt.Errorf("%s: %w", source.path, err)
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
	if err := v.mediaPreflight(*source, len(prepared.Attachments)); err != nil {
		return err
	}
	return a.client.Run(v.replace(args, *source, prepared.BodyFile, prepared.Attachments), a.io)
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
		return fmt.Errorf("MDZip bodies require gh 2.103.0 or newer; upgrade native gh")
	}
	return nil
}
