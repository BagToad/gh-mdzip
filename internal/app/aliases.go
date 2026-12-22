package app

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/BagToad/gh-mdzip/internal/native"
	"github.com/google/shlex"
	"gopkg.in/yaml.v3"
)

var missingParameter = regexp.MustCompile(`\$\d`)

func expandAlias(client native.Client, args []string, v *invocation) ([]string, bool, error) {
	if v.commandAt < 0 {
		return nil, false, nil
	}
	raw, err := client.Output("alias", "list")
	if err != nil {
		return nil, false, fmt.Errorf("inspect command aliases: %w; use an explicit issue or pr command", err)
	}
	var aliases map[string]string
	if err := yaml.Unmarshal(raw, &aliases); err != nil {
		return nil, false, fmt.Errorf("read native gh aliases: %w", err)
	}
	expansion, ok := aliases[v.words[0]]
	if !ok {
		return nil, false, nil
	}
	if strings.HasPrefix(expansion, "!") {
		return nil, false, fmt.Errorf("MDZip preprocessing cannot inspect a shell alias; use an explicit issue or pr command")
	}
	var extra []string
	for i, arg := range args[v.commandAt+1:] {
		if !strings.Contains(expansion, "$") {
			extra = append(extra, arg)
		} else {
			expansion = strings.ReplaceAll(expansion, fmt.Sprintf("$%d", i+1), arg)
		}
	}
	if missingParameter.MatchString(expansion) {
		return nil, false, fmt.Errorf("not enough arguments for command alias")
	}
	words, err := shlex.Split(expansion)
	if err != nil {
		return nil, false, fmt.Errorf("parse command alias: %w", err)
	}
	out := append([]string{}, args[:v.commandAt]...)
	out = append(out, words...)
	return append(out, extra...), true, nil
}
