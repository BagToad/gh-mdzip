package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/pflag"
)

type attachment struct {
	value      string
	start, end int
}

type invocation struct {
	flags       *pflag.FlagSet
	attachments []attachment
	words       []string
	commandAt   int
	delimiter   int
}

func potentialAttachment(args []string) bool {
	return slices.ContainsFunc(args, func(arg string) bool {
		return arg == "--attach" || strings.HasPrefix(arg, "--attach=")
	})
}

// The union lets flags appear before or between command words, as in Cobra.
// Native gh remains the authority for which flags each command accepts.
func parse(args []string) (*invocation, error) {
	f := pflag.NewFlagSet("native gh", pflag.ContinueOnError)
	f.SetOutput(io.Discard)
	for _, spec := range []string{
		"repo:R", "attach", "body:b", "body-file:F", "assignee:a", "title:t",
		"label:l", "milestone:m", "project:p", "template:T", "type", "parent",
		"blocked-by", "blocking", "recover", "base:B", "head:H", "reviewer:r",
		"add-assignee", "add-blocked-by", "add-blocking", "add-label",
		"add-project", "add-sub-issue", "add-reviewer", "remove-assignee",
		"remove-blocked-by", "remove-blocking", "remove-label", "remove-project",
		"remove-sub-issue", "remove-reviewer",
	} {
		name, short, _ := strings.Cut(spec, ":")
		f.StringArrayP(name, short, nil, "")
	}
	for _, spec := range []string{
		"editor:e", "web:w", "draft:d", "dry-run", "fill:f", "fill-first",
		"fill-verbose", "no-maintainer-edit", "remove-milestone", "remove-parent",
		"remove-type", "create-if-none", "edit-last", "delete-last", "yes", "help:h",
	} {
		name, short, _ := strings.Cut(spec, ":")
		f.BoolP(name, short, false, "")
	}
	if err := f.Parse(args); err != nil {
		return nil, err
	}
	v := &invocation{flags: f, words: f.Args(), commandAt: -1, delimiter: len(args)}
	for i := 0; i < len(args); i++ {
		token := args[i]
		if token == "--" {
			v.delimiter = i
			break
		}
		if strings.HasPrefix(token, "--") {
			name, value, equal := strings.Cut(token[2:], "=")
			flag := f.Lookup(name)
			start := i
			if flag.NoOptDefVal == "" && !equal {
				i++
				value = args[i]
			}
			if name == "attach" {
				v.attachments = append(v.attachments, attachment{value, start, i + 1})
			}
		} else if strings.HasPrefix(token, "-") && token != "-" {
			for j := 1; j < len(token); j++ {
				flag := f.ShorthandLookup(token[j : j+1])
				if flag.NoOptDefVal == "" {
					if j == len(token)-1 {
						i++
					}
					break
				}
				if j+1 < len(token) && token[j+1] == '=' {
					break
				}
			}
		} else if v.commandAt < 0 {
			v.commandAt = i
		}
	}
	return v, nil
}

func (v *invocation) supported() bool {
	return len(v.words) >= 2 &&
		slices.Contains([]string{"issue", "pr"}, v.words[0]) &&
		slices.Contains([]string{"create", "new", "edit", "comment"}, v.words[1])
}

func (v *invocation) enabled(name string) bool {
	value, _ := v.flags.GetBool(name)
	return value
}

func (v *invocation) preflight() error {
	for _, name := range []string{"body", "body-file", "template", "recover"} {
		if v.flags.Changed(name) {
			return fmt.Errorf("an MDZip supplies the body; do not combine it with --%s", name)
		}
	}
	for _, name := range []string{"editor", "web", "dry-run", "delete-last"} {
		if v.enabled(name) {
			return fmt.Errorf("an MDZip attachment cannot be combined with --%s", name)
		}
	}
	if v.words[0] == "issue" && v.words[1] == "edit" && len(v.words) > 3 {
		return fmt.Errorf("an MDZip attachment can edit only one issue at a time")
	}
	return nil
}

func (v *invocation) replace(args []string, target attachment, body string, media []string) []string {
	out := make([]string, 0, len(args)+2+2*len(media))
	out = append(out, args[:target.start]...)
	out = append(out, args[target.end:v.delimiter]...)
	out = append(out, "--body-file", body)
	for _, asset := range media {
		out = append(out, "--attach", asset)
	}
	return append(out, args[v.delimiter:]...)
}

// Existing names, including names containing '#', win over alt-text syntax.
func splitFileArg(arg string) (string, string) {
	if _, err := os.Stat(arg); err == nil {
		return arg, ""
	}
	for i := strings.LastIndex(arg, "#"); i > 0; i = strings.LastIndex(arg[:i], "#") {
		if _, err := os.Stat(arg[:i]); err == nil {
			return arg[:i], arg[i+1:]
		}
	}
	if i := strings.LastIndex(arg, "#"); i > 0 {
		return arg[:i], arg[i+1:]
	}
	return arg, ""
}

func (v *invocation) mdzip() (attachment, string, error) {
	var matches []attachment
	var path string
	for _, a := range v.attachments {
		name, alt := splitFileArg(a.value)
		if !strings.EqualFold(filepath.Ext(name), ".mdz") {
			continue
		}
		if alt != "" {
			return attachment{}, "", fmt.Errorf("an MDZip supplies Markdown, not image alt text; remove the #%s suffix", alt)
		}
		matches = append(matches, a)
		path = name
	}
	if len(matches) > 1 {
		return attachment{}, "", fmt.Errorf("attach exactly one MDZip per command; repeat --attach for additional images or videos")
	}
	if len(matches) == 0 {
		return attachment{}, "", nil
	}
	return matches[0], path, nil
}
