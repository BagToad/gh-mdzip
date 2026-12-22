package app

import (
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/BagToad/gh-mdzip/internal/native"
	"github.com/google/shlex"
	"gopkg.in/yaml.v3"
)

var missingParameter = regexp.MustCompile(`\$\d`)
var errShellAlias = errors.New("MDZip preprocessing cannot inspect a shell alias; use an explicit issue or pr command")

func readAliases(client native.Client) (map[string]string, error) {
	raw, err := client.Output("alias", "list")
	if err != nil {
		if strings.Contains(err.Error(), "no aliases configured") {
			return nil, nil
		}
		return nil, fmt.Errorf("inspect command aliases: %w; use an explicit issue or pr command", err)
	}
	var aliases map[string]string
	if err := yaml.Unmarshal(raw, &aliases); err != nil {
		return nil, fmt.Errorf("read native gh aliases: %w", err)
	}
	return aliases, nil
}

func expandAlias(expansion string, args []string, positions []int) ([]string, error) {
	if strings.HasPrefix(expansion, "!") {
		return nil, errShellAlias
	}
	var extra []string
	last := positions[len(positions)-1]
	template := expansion
	parameters := args[last+1:]
	for i, arg := range args[last+1:] {
		if !strings.Contains(expansion, "$") {
			extra = append(extra, arg)
		} else {
			expansion = strings.ReplaceAll(expansion, fmt.Sprintf("$%d", i+1), arg)
		}
	}
	if missingParameter.MatchString(expansion) {
		return nil, fmt.Errorf("not enough arguments for command alias")
	}
	words, err := shlex.Split(expansion)
	if err != nil {
		return nil, fmt.Errorf("parse command alias: %w", err)
	}
	if runtime.GOOS == "windows" {
		if err := restoreAliasFileArguments(template, words, parameters); err != nil {
			return nil, err
		}
	}
	out := append([]string{}, args[:positions[0]]...)
	next := 0
	for i := positions[0]; i <= last; i++ {
		if next < len(positions) && i == positions[next] {
			next++
		} else {
			out = append(out, args[i])
		}
	}
	out = append(out, words...)
	return append(out, extra...), nil
}

// Native alias interpolation passes quoted Windows paths through POSIX shlex,
// which removes their backslashes. Restore only complete file parameters after
// tokenization; metadata values and non-parameter alias syntax remain native.
func restoreAliasFileArguments(template string, words, parameters []string) error {
	tokens, err := shlex.Split(template)
	if err != nil {
		return fmt.Errorf("parse command alias template: %w", err)
	}
	files := func(v *invocation) []option {
		var out []option
		for _, o := range v.options {
			if o.name == "body-file" || o.name == "attach" {
				out = append(out, o)
			}
		}
		return out
	}
	before := files(scan(tokens, nativeFlags()))
	after := files(scan(words, nativeFlags()))
	if len(before) != len(after) {
		return nil
	}
	for i, o := range before {
		if len(o.value) < 2 || o.value[0] != '$' || after[i].name != o.name {
			continue
		}
		index, err := strconv.Atoi(o.value[1:])
		if err != nil || index < 1 || index > len(parameters) {
			continue
		}
		value := parameters[index-1]
		target := after[i]
		if target.end-target.start > 1 {
			words[target.end-1] = value
		} else if strings.HasPrefix(words[target.start], "--") {
			words[target.start] = "--" + target.name + "=" + value
		} else {
			prefix := target.prefix
			if prefix == "" {
				prefix = "-"
			}
			words[target.start] = prefix + "F" + value
		}
	}
	return nil
}

func (a *application) resolveAliases(args []string) ([]string, error) {
	original := args
	if len(scan(args, nativeFlags()).positions) == 0 {
		return args, nil
	}
	aliases, err := readAliases(a.client)
	if err != nil {
		return nil, err
	}
	for depth := 0; ; depth++ {
		positions := scan(args, nativeFlags()).positions
		var expansion string
		matched := 0
		for name, value := range aliases {
			path := strings.Fields(name)
			if len(path) <= matched || len(path) > len(positions) {
				continue
			}
			matches := true
			for i, word := range path {
				if args[positions[i]] != word {
					matches = false
					break
				}
			}
			if matches {
				expansion, matched = value, len(path)
			}
		}
		if matched == 0 {
			return args, nil
		}
		if depth >= 8 {
			if possibleArchive(args) {
				return nil, fmt.Errorf("command alias expansion is recursive or too deep")
			}
			return original, nil
		}
		expanded, err := expandAlias(expansion, args, positions[:matched])
		if err != nil {
			if !possibleArchive(args) {
				return original, nil
			}
			return nil, err
		}
		args = expanded
	}
}
