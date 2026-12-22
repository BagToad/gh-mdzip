package app

import (
	"errors"
	"fmt"
	"regexp"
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
