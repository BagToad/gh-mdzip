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

type option struct {
	name, value string
	start, end  int
	prefix      string
}

type archiveSource struct {
	option
	path string
}

type invocation struct {
	flags       *pflag.FlagSet
	options     []option
	attachments []option
	bodyFiles   []option
	words       []string
	positions   []int
	commandAt   int
	delimiter   int
}

// The union lets flags appear before or between command words, as in Cobra.
// Native gh remains the authority for which flags each command accepts.
func nativeFlags() *pflag.FlagSet {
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
	return f
}

func parse(args []string) (*invocation, error) {
	f := nativeFlags()
	if err := f.Parse(args); err != nil {
		return nil, err
	}
	v := scan(args, f)
	v.words = f.Args()
	return v, nil
}

// scan also works before parsing an alias, whose trailing flags belong to its
// expansion. Unknown options are left to native gh unless an archive is at risk.
func scan(args []string, f *pflag.FlagSet) *invocation {
	v := &invocation{flags: f, commandAt: -1, delimiter: len(args)}
	add := func(o option) {
		v.options = append(v.options, o)
		switch o.name {
		case "attach":
			v.attachments = append(v.attachments, o)
		case "body-file":
			v.bodyFiles = append(v.bodyFiles, o)
		}
	}
	for i := 0; i < len(args); i++ {
		token := args[i]
		if token == "--" {
			v.delimiter = i
			break
		}
		if strings.HasPrefix(token, "--") {
			name, value, equal := strings.Cut(token[2:], "=")
			flag := f.Lookup(name)
			if flag == nil {
				continue
			}
			start := i
			if flag.NoOptDefVal == "" && !equal {
				if i+1 == len(args) {
					continue
				}
				i++
				value = args[i]
			}
			add(option{name: name, value: value, start: start, end: i + 1})
		} else if strings.HasPrefix(token, "-") && token != "-" {
			for j := 1; j < len(token); j++ {
				flag := f.ShorthandLookup(token[j : j+1])
				if flag == nil {
					break
				}
				if flag.NoOptDefVal == "" {
					start := i
					value := strings.TrimPrefix(token[j+1:], "=")
					if j == len(token)-1 {
						if i+1 == len(args) {
							break
						}
						i++
						value = args[i]
					}
					prefix := token[:j]
					if prefix == "-" {
						prefix = ""
					}
					add(option{name: flag.Name, value: value, start: start, end: i + 1, prefix: prefix})
					break
				}
				if j+1 < len(token) && token[j+1] == '=' {
					break
				}
			}
		} else {
			v.positions = append(v.positions, i)
			if v.commandAt < 0 {
				v.commandAt = i
			}
		}
	}
	return v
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

func (v *invocation) stringValue(name string) string {
	values, _ := v.flags.GetStringArray(name)
	if len(values) == 0 {
		return ""
	}
	return values[len(values)-1]
}

func (v *invocation) preflight(source archiveSource) error {
	from := "--" + source.name
	if v.flags.Changed("body") {
		return fmt.Errorf("%s supplies the MDZip body and cannot be combined with --body (-b), even an empty value", from)
	}
	if len(v.bodyFiles) > 1 || (source.name == "attach" && len(v.bodyFiles) > 0) {
		return fmt.Errorf("%s supplies the MDZip body; do not also supply --body-file (-F), including plain files, stdin, or empty values", from)
	}
	for _, name := range []string{"template", "recover"} {
		if v.stringValue(name) != "" {
			return fmt.Errorf("%s supplies the MDZip body and cannot be combined with --%s", from, name)
		}
	}
	comment := v.words[1] == "comment"
	if comment {
		for _, name := range []string{"editor", "web", "delete-last"} {
			if v.enabled(name) {
				return fmt.Errorf("%s supplies a comment body and cannot be combined with --%s", from, name)
			}
		}
	}
	if slices.Contains([]string{"create", "new"}, v.words[1]) {
		if v.enabled("web") && v.enabled("editor") {
			return fmt.Errorf("--web cannot be combined with --editor")
		}
		if v.words[0] == "pr" && v.enabled("web") && v.enabled("dry-run") {
			return fmt.Errorf("--web cannot be combined with --dry-run")
		}
		if v.words[0] == "pr" && v.enabled("web") && (v.enabled("fill") || v.enabled("fill-first")) {
			return fmt.Errorf("%s supplies the MDZip body, but native PR --web with --fill or --fill-first would replace it; omit --web or the fill flag", from)
		}
	}
	if v.words[0] == "issue" && v.words[1] == "edit" && len(v.words) > 3 {
		return fmt.Errorf("an MDZip body can edit only one issue at a time")
	}
	return nil
}

func (v *invocation) attachmentCount(source archiveSource, media int) int {
	count := len(v.attachments) + media
	if source.name == "attach" {
		count--
	}
	return count
}

func (v *invocation) mediaPreflight(source archiveSource, media int) error {
	count := v.attachmentCount(source, media)
	if count > 50 {
		return fmt.Errorf("expanded attachments exceed the native limit of 50 files")
	}
	if count > 0 {
		for _, name := range []string{"web", "dry-run"} {
			if v.enabled(name) {
				return fmt.Errorf("--%s cannot upload media: the MDZip references media or --attach supplies additional files; omit --%s or use a text-only archive without attachments", name, name)
			}
		}
	}
	return nil
}

func (v *invocation) replace(args []string, target archiveSource, body string, media []string) []string {
	out := make([]string, 0, len(args)+2+2*len(media))
	out = append(out, args[:target.start]...)
	if target.prefix != "" {
		out = append(out, target.prefix)
	}
	out = append(out, "--body-file", body)
	for _, asset := range media {
		out = append(out, "--attach", asset)
	}
	return append(out, args[target.end:]...)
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

func (v *invocation) mdzip() (*archiveSource, error) {
	var matches []archiveSource
	for _, o := range v.options {
		name, alt := o.value, ""
		if o.name == "attach" {
			name, alt = splitFileArg(name)
		} else if o.name != "body-file" {
			continue
		}
		if !strings.EqualFold(filepath.Ext(name), ".mdz") {
			continue
		}
		if alt != "" {
			return nil, fmt.Errorf("--attach supplies an MDZip body, not image alt text; remove its #alt suffix")
		}
		matches = append(matches, archiveSource{option: o, path: name})
	}
	if len(matches) > 1 {
		return nil, fmt.Errorf("--%s and --%s both supply an MDZip body; choose exactly one archive via --body-file (-F) or --attach, even when the paths are the same", matches[0].name, matches[1].name)
	}
	if len(matches) == 0 {
		return nil, nil
	}
	return &matches[0], nil
}

func possibleArchive(args []string) bool {
	source, err := scan(args, nativeFlags()).mdzip()
	return source != nil || err != nil
}
