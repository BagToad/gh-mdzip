package app

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/BagToad/gh-mdzip/internal/fixtures"
	"github.com/BagToad/gh-mdzip/internal/native"
)

type fakeCLI struct {
	calls   [][]string
	outputs [][]string
	version string
	aliases string
	run     func([]string, native.Streams) error
}

func (c *fakeCLI) Path() string { return "/native/gh" }
func (c *fakeCLI) Run(args []string, streams native.Streams) error {
	c.calls = append(c.calls, append([]string{}, args...))
	if c.run != nil {
		return c.run(args, streams)
	}
	return nil
}
func (c *fakeCLI) Output(args ...string) ([]byte, error) {
	c.outputs = append(c.outputs, args)
	if reflect.DeepEqual(args, []string{"alias", "list"}) {
		return []byte(c.aliases), nil
	}
	if c.version != "" {
		return []byte(c.version), nil
	}
	return []byte("gh version 2.103.3 (fixture)\n"), nil
}

func archivePath(t *testing.T, name string) string {
	t.Helper()
	data, err := fixtures.Files.ReadFile("testdata/" + name + ".mdz")
	if err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(t.TempDir(), "report # 雪.mdz")
	if err := os.WriteFile(filename, data, 0600); err != nil {
		t.Fatal(err)
	}
	return filename
}

func TestExactPassThrough(t *testing.T) {
	for _, args := range [][]string{
		{"--version"},
		{"issue", "create", "--title", "quotes ' \" $; 雪"},
		{"issue", "create", "--title", "--attach", "--body", "not an attachment"},
		{"issue", "comment", "1", "--", "--attach", "literal.mdz"},
		{"issue", "create", "--attach", "ordinary.png#alt", "--body", "body"},
		{"pr", "edit", "--attach=ordinary.png", "--new-native-flag"},
		{"issue", "create", "--attach", "missing.mdz", "--help"},
		{"issue", "create", "--body-file", "ordinary.md", "--attach", "ordinary.png"},
		{"issue", "comment", "1", "-F", "-"},
		{"pr", "edit", "-Fordinary.md"},
		{"pr", "edit", "--body-file=ordinary.md"},
		{"issue", "create", "--title", "--body-file=report.mdz", "--body", "ordinary"},
		{"issue", "create", "--label", "-Freport.mdz", "--body", "ordinary"},
		{"issue", "comment", "1", "--", "-Freport.mdz"},
		{"pr", "create", "--body-file", "missing.mdz", "--help"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var out, stderr bytes.Buffer
			input := strings.NewReader("stdin is unchanged\n")
			client := &fakeCLI{run: func(got []string, streams native.Streams) error {
				if streams.In != input || streams.Out != &out || streams.Err != &stderr {
					t.Fatal("standard streams were replaced")
				}
				if !reflect.DeepEqual(got, args) {
					t.Fatalf("got %#v, want %#v", got, args)
				}
				return &native.ExitError{Code: 37}
			}}
			app := &application{client: client, io: native.Streams{In: input, Out: &out, Err: &stderr}}
			if code := app.execute(args); code != 37 {
				t.Fatalf("exit code %d, want 37", code)
			}
			if stderr.Len() != 0 || nonAliasOutputs(client.outputs) || len(client.calls) != 1 {
				t.Fatalf("pass-through performed extra work: outputs=%v stderr=%s", client.outputs, &stderr)
			}
		})
	}
}

func TestSixCommandFamilies(t *testing.T) {
	for _, group := range []string{"issue", "pr"} {
		for _, action := range []string{"create", "edit", "comment", "new"} {
			t.Run(group+" "+action, func(t *testing.T) {
				filename := archivePath(t, "image")
				args := []string{"--repo=BagToad/example", group, action, "-tA title with spaces", "--attach=" + filename, "--attach", "ordinary.png", "--", "123"}
				var bodyFile string
				client := &fakeCLI{run: func(got []string, streams native.Streams) error {
					if !reflect.DeepEqual(got[:4], args[:4]) {
						t.Fatalf("native arguments changed: %#v", got)
					}
					if got[len(got)-2] != "--" || got[len(got)-1] != "123" {
						t.Fatalf("new flags were placed after --: %#v", got)
					}
					for i, arg := range got {
						if arg == "--body-file" {
							bodyFile = got[i+1]
						}
					}
					body, err := os.ReadFile(bodyFile)
					if err != nil || !bytes.Contains(body, []byte("**formatted**")) {
						t.Fatalf("entry body missing: %s (%v)", body, err)
					}
					if !strings.Contains(strings.Join(got, "\n"), "ordinary.png") {
						t.Fatal("ordinary attachment lost")
					}
					return nil
				}}
				app := &application{client: client, io: native.Streams{Err: io.Discard}}
				if err := app.run(args); err != nil {
					t.Fatal(err)
				}
				if bodyFile == "" {
					t.Fatal("no body supplied to native gh")
				}
				if _, err := os.Stat(bodyFile); !os.IsNotExist(err) {
					t.Fatal("temporary body retained after native execution")
				}
			})
		}
	}
}

func TestPreflightBeforeNativeMutation(t *testing.T) {
	file := archivePath(t, "image")
	for _, extra := range [][]string{
		{"--body="}, {"-bbody"}, {"-F", "-"}, {"--web"},
		{"--template", "bug"}, {"--recover", "state"},
		{"--attach", file}, {"--attach", file + "#alt"},
	} {
		t.Run(strings.Join(extra, " "), func(t *testing.T) {
			client := &fakeCLI{}
			app := &application{client: client, io: native.Streams{Err: io.Discard}}
			args := append([]string{"issue", "create", "--attach", file}, extra...)
			if err := app.run(args); err == nil {
				t.Fatal("conflict accepted")
			}
			if len(client.calls) != 0 {
				t.Fatalf("native mutation was invoked: %v", client.calls)
			}
		})
	}
	for _, name := range []string{"missing-media", "unsupported", "traversal", "symlink"} {
		client := &fakeCLI{}
		app := &application{client: client, io: native.Streams{Err: io.Discard}}
		if err := app.run([]string{"issue", "create", "--attach", archivePath(t, name)}); err == nil {
			t.Fatalf("%s archive accepted", name)
		}
		if len(client.calls) != 0 {
			t.Fatal("invalid archive reached native mutation")
		}
	}

}

type unreadableInput struct{}

func (unreadableInput) Read([]byte) (int, error) { panic("preflight read stdin") }

func TestBodyFileFormsAndMixedAttachments(t *testing.T) {
	for _, group := range []string{"issue", "pr"} {
		for _, action := range []string{"create", "edit", "comment", "new"} {
			for _, form := range []string{"long", "equals", "short", "joined", "short equals"} {
				t.Run(group+"/"+action+"/"+form, func(t *testing.T) {
					filename := archivePath(t, "image")
					upper := strings.TrimSuffix(filename, ".mdz") + ".MDZ"
					if err := os.Rename(filename, upper); err != nil {
						t.Fatal(err)
					}
					flag := map[string][]string{
						"long": {"--body-file", upper}, "equals": {"--body-file=" + upper},
						"short": {"-F", upper}, "joined": {"-F" + upper}, "short equals": {"-F=" + upper},
					}[form]
					args := append([]string{"-RBagToad/example", group}, flag...)
					args = append(args, action, "--attach", "extra one.png", "--", "123")
					client := &fakeCLI{run: func(got []string, _ native.Streams) error {
						parsed, err := parse(got)
						if err != nil {
							t.Fatal(err)
						}
						if len(parsed.bodyFiles) != 1 || parsed.bodyFiles[0].value == upper {
							t.Fatalf("archive forwarded as plain native body: %v", got)
						}
						body, err := os.ReadFile(parsed.bodyFiles[0].value)
						if err != nil || !bytes.Contains(body, []byte("**formatted**")) {
							t.Fatalf("wrong staged Markdown: %s (%v)", body, err)
						}
						if len(parsed.attachments) != 2 || parsed.attachments[1].value != "extra one.png" {
							t.Fatalf("ordinary attachment lost or reordered: %v", got)
						}
						if !reflect.DeepEqual(got[len(got)-2:], []string{"--", "123"}) {
							t.Fatal("real delimiter changed")
						}
						return nil
					}}
					a := &application{client: client, io: native.Streams{Err: io.Discard}}
					if err := a.run(args); err != nil {
						t.Fatal(err)
					}
					if len(client.calls) != 1 {
						t.Fatal("native command was not invoked exactly once")
					}
				})
			}
		}
	}
}

func TestArchiveSourceConflictsBeforeInputOrNativeCalls(t *testing.T) {
	file := archivePath(t, "image")
	for _, source := range [][]string{{"--body-file", file}, {"--attach", file}, {"-F" + file}} {
		for _, extra := range [][]string{
			{"--body", ""}, {"-bother"}, {"--body-file", "-"}, {"-Fplain.md"},
			{"--body-file="}, {"--body-file", file}, {"--attach", file},
			{"--template", "bug"}, {"--recover", "recovery.json"},
		} {
			for _, reverse := range []bool{false, true} {
				t.Run(fmt.Sprintf("%v/%v/reverse=%t", source, extra, reverse), func(t *testing.T) {
					args := []string{"issue", "create"}
					if reverse {
						args = append(append(args, extra...), source...)
					} else {
						args = append(append(args, source...), extra...)
					}
					client := &fakeCLI{}
					a := &application{client: client, io: native.Streams{In: unreadableInput{}, Err: io.Discard}}
					err := a.run(args)
					if err == nil || !strings.Contains(err.Error(), "--") {
						t.Fatalf("missing precise flag conflict: %v", err)
					}
					if len(client.calls) != 0 || nonAliasOutputs(client.outputs) {
						t.Fatalf("conflict reached native execution: calls=%v outputs=%v", client.calls, client.outputs)
					}
				})
			}
		}
	}
}

func TestNativeCompatibleArchiveModes(t *testing.T) {
	for _, test := range []struct {
		name, group, action, fixture string
		flags                        []string
		wantErr                      string
	}{
		{"create editor", "issue", "create", "image", []string{"--editor"}, ""},
		{"create false modes", "pr", "create", "image", []string{"--editor=false", "--web=false", "--dry-run=false"}, ""},
		{"fill", "pr", "create", "image", []string{"--fill"}, ""},
		{"fill first", "pr", "create", "image", []string{"--fill-first"}, ""},
		{"fill verbose", "pr", "create", "image", []string{"--fill-verbose"}, ""},
		{"empty template recovery", "issue", "create", "image", []string{"--template=", "--recover="}, ""},
		{"text web", "issue", "create", "text", []string{"--web"}, ""},
		{"text dry run", "pr", "create", "text", []string{"--dry-run"}, ""},
		{"web fill body loss", "pr", "create", "text", []string{"--web", "--fill"}, "--fill"},
		{"web fill first body loss", "pr", "create", "text", []string{"--web", "--fill-first"}, "--fill-first"},
		{"web false fill", "pr", "create", "text", []string{"--web", "--fill=false", "--fill-first=false"}, ""},
		{"web fill verbose", "pr", "create", "text", []string{"--web", "--fill-verbose"}, ""},
		{"media web", "issue", "create", "image", []string{"--web"}, "--web"},
		{"media dry run", "pr", "create", "image", []string{"--dry-run"}, "--dry-run"},
		{"text extra media web", "issue", "create", "text", []string{"--web", "--attach", "extra.png"}, "--web"},
		{"comment editor", "issue", "comment", "text", []string{"--editor"}, "--editor"},
		{"comment web", "pr", "comment", "text", []string{"--web"}, "--web"},
		{"comment delete", "pr", "comment", "text", []string{"--delete-last"}, "--delete-last"},
		{"comment false modes", "pr", "comment", "image", []string{"--editor=false", "--web=false", "--delete-last=false"}, ""},
		{"edit last", "issue", "comment", "image", []string{"--edit-last"}, ""},
		{"empty archive", "issue", "edit", "empty", nil, ""},
		{"clustered source", "pr", "create", "text", nil, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := archivePath(t, test.fixture)
			args := []string{test.group, test.action, "--body-file", file}
			if test.name == "clustered source" {
				args = []string{test.group, test.action, "-dfF" + file}
			}
			args = append(args, test.flags...)
			client := &fakeCLI{run: func(got []string, _ native.Streams) error {
				if test.name == "clustered source" && !slices.Contains(got, "-df") {
					t.Fatalf("short boolean cluster lost: %v", got)
				}
				return nil
			}}
			a := &application{client: client, io: native.Streams{Err: io.Discard}}
			err := a.run(args)
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) || len(client.calls) != 0 {
					t.Fatalf("got %v, native calls=%v", err, client.calls)
				}
			} else if err != nil || len(client.calls) != 1 {
				t.Fatalf("compatible mode rejected: %v", err)
			}
		})
	}
}

func TestAliasesCanSupplyBodyFileWithoutAnExplicitSourceFlag(t *testing.T) {
	file := archivePath(t, "text")
	for _, test := range []struct {
		args    []string
		aliases string
	}{
		{[]string{"report", file}, "report: 'issue create -F \"$1\"'\n"},
		{[]string{"report"}, fmt.Sprintf("report: %q\n", "issue create --body-file '"+file+"'")},
		{[]string{"report", "--body-file", file}, "report: issue create\n"},
	} {
		client := &fakeCLI{aliases: test.aliases, run: func(args []string, _ native.Streams) error {
			v, err := parse(args)
			if err != nil || len(v.bodyFiles) != 1 || v.bodyFiles[0].value == file {
				t.Fatalf("alias sent archive bytes to native gh: args=%v err=%v", args, err)
			}
			return nil
		}}
		a := &application{client: client, io: native.Streams{Err: io.Discard}}
		if err := a.run(test.args); err != nil {
			t.Fatal(err)
		}
	}
}

func nonAliasOutputs(calls [][]string) bool {
	for _, args := range calls {
		if !reflect.DeepEqual(args, []string{"alias", "list"}) {
			return true
		}
	}
	return false
}

func TestNestedAliasesCannotForwardArchiveBodies(t *testing.T) {
	file := archivePath(t, "image")
	for _, group := range []string{"issue", "pr"} {
		for _, form := range [][]string{
			{"--body-file", file}, {"--body-file=" + file}, {"-F", file}, {"-F" + file},
			{"--attach", file}, nil,
		} {
			t.Run(fmt.Sprintf("%s/%v", group, form), func(t *testing.T) {
				expansion := group + " comment 123"
				if form == nil {
					expansion += " --body-file '" + file + "'"
				}
				client := &fakeCLI{
					aliases: fmt.Sprintf("%q: %q\n", group+" report", expansion),
					run: func(args []string, _ native.Streams) error {
						v, err := parse(args)
						if err != nil || len(v.bodyFiles) != 1 || v.bodyFiles[0].value == file {
							t.Fatalf("nested alias forwarded ZIP body: %v (%v)", args, err)
						}
						if !slices.Contains(args, "-RBagToad/example") {
							t.Fatal("interspersed alias flag was lost")
						}
						return nil
					},
				}
				args := append([]string{group, "-RBagToad/example", "report"}, form...)
				a := &application{client: client, io: native.Streams{In: unreadableInput{}, Err: io.Discard}}
				if err := a.run(args); err != nil || len(client.calls) != 1 {
					t.Fatalf("nested alias failed: %v calls=%v", err, client.calls)
				}
			})
		}
	}
	client := &fakeCLI{aliases: fmt.Sprintf("%q: %q\n", "issue report", "issue comment 123 -F '"+file+"'")}
	a := &application{client: client, io: native.Streams{In: unreadableInput{}, Err: io.Discard}}
	if err := a.run([]string{"issue", "report", "--body", ""}); err == nil || len(client.calls) != 0 || nonAliasOutputs(client.outputs) {
		t.Fatal("nested alias bypassed source conflict preflight")
	}
}

func TestOtherNativeCommandsKeepTheirOwnFlagMeanings(t *testing.T) {
	for _, args := range [][]string{
		{"api", "user", "-F", "field=report.mdz"},
		{"api", "--raw-field", "value=--body-file=report.mdz"},
		{"repo", "view", "--json", "url"},
		{"ordinary", "--body-file", "plain.md"},
	} {
		client := &fakeCLI{aliases: "ordinary: issue create\n"}
		a := &application{client: client, io: native.Streams{Err: io.Discard}}
		if err := a.run(args); err != nil {
			t.Fatal(err)
		}
		if len(client.calls) != 1 || !reflect.DeepEqual(client.calls[0], args) {
			t.Fatalf("unrelated native call changed: %v", client.calls)
		}
	}
	client := &fakeCLI{}
	a := &application{client: client, io: native.Streams{Err: io.Discard}}
	if err := a.run([]string{"issue", "create", "--unknown-native-flag", "--body-file", "report.mdz"}); err == nil || len(client.calls) != 0 {
		t.Fatal("unparsed archive body flags were forwarded as a plain native file")
	}
}

func TestFlagsAndAliases(t *testing.T) {
	file := archivePath(t, "text")
	for _, test := range []struct {
		name    string
		args    []string
		aliases string
		wantErr string
	}{
		{"shorthand values", []string{"-RBagToad/example", "issue", "create", "-t", "--attach", "--attach", file}, "", ""},
		{"clustered flags", []string{"pr", "create", "-df", "--attach", file}, "", ""},
		{"false booleans", []string{"issue", "create", "--editor=false", "--web=false", "--attach", file}, "", ""},
		{"regular alias", []string{"report", "--attach", file}, "report: issue create --title 'Alias title'\n", ""},
		{"parameter alias", []string{"report", "123", "--attach", file}, "report: issue comment $1\n", ""},
		{"recursive alias", []string{"report", "--attach", file}, "report: report\n", "recursive"},
		{"shell alias", []string{"report", "--attach", file}, "report: '!gh issue create'\n", "shell alias"},
		{"multiple issues", []string{"issue", "edit", "1", "2", "--attach", file}, "", "only one issue"},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := &fakeCLI{aliases: test.aliases}
			app := &application{client: client, io: native.Streams{Err: io.Discard}}
			err := app.run(test.args)
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) || len(client.calls) != 0 {
					t.Fatalf("got %v, calls=%v", err, client.calls)
				}
			} else if err != nil || len(client.calls) != 1 {
				t.Fatalf("got %v, calls=%v", err, client.calls)
			}
		})
	}
}

func TestNativeFailureAndVersion(t *testing.T) {
	for _, version := range []string{"gh version 2.102.0", "unparseable version"} {
		client := &fakeCLI{version: version}
		app := &application{client: client, io: native.Streams{Err: io.Discard}}
		err := app.run([]string{"pr", "comment", "1", "--attach", archivePath(t, "image")})
		if err == nil || !strings.Contains(err.Error(), "2.103.0") || len(client.calls) != 0 {
			t.Fatalf("unsupported native version accepted: %v", err)
		}
	}
	var body string
	client := &fakeCLI{run: func(args []string, _ native.Streams) error {
		for i, arg := range args {
			if arg == "--body-file" {
				body = args[i+1]
			}
		}
		return &native.ExitError{Code: 17}
	}}
	var stderr bytes.Buffer
	app := &application{client: client, io: native.Streams{Err: &stderr}}
	if code := app.execute([]string{"pr", "comment", "1", "--attach", archivePath(t, "image")}); code != 17 {
		t.Fatalf("native exit status changed: %d", code)
	}
	if stderr.Len() != 0 {
		t.Fatal("native error received duplicate diagnostics")
	}
	if _, err := os.Stat(body); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("temporary files retained on native failure")
	}
}

func TestExpandedAttachmentLimit(t *testing.T) {
	for _, total := range []int{50, 51} {
		client := &fakeCLI{}
		app := &application{client: client, io: native.Streams{Err: io.Discard}}
		args := []string{"issue", "create", "--attach", archivePath(t, "image")}
		for i := 1; i < total; i++ {
			args = append(args, "--attach", fmt.Sprintf("other-%d.png", i))
		}
		err := app.run(args)
		if total == 50 && (err != nil || len(client.calls) != 1) {
			t.Fatalf("inclusive 50-file limit rejected: %v", err)
		}
		if total == 51 && (err == nil || len(client.calls) != 0) {
			t.Fatal("51 expanded attachments accepted")
		}
	}
}

func TestBodyFileDoesNotConsumeAnAttachmentSlot(t *testing.T) {
	for _, total := range []int{50, 51} {
		client := &fakeCLI{}
		a := &application{client: client, io: native.Streams{Err: io.Discard}}
		args := []string{"issue", "create", "-F", archivePath(t, "image")}
		for i := 1; i < total; i++ {
			args = append(args, "--attach", fmt.Sprintf("extra-%d.png", i))
		}
		err := a.run(args)
		if total == 50 && (err != nil || len(client.calls) != 1) {
			t.Fatalf("body source consumed an attachment slot: %v", err)
		}
		if total == 51 && (err == nil || len(client.calls) != 0) {
			t.Fatal("body-file media expansion exceeded the native attachment limit")
		}
	}
}

func TestAliasFileArgumentsPreserveWindowsPathsWithoutChangingMetadata(t *testing.T) {
	path := `C:\reports\field report # 雪.mdz`
	for _, fileFlag := range [][]string{
		{"--body-file", `C:reportsfield report # 雪.mdz`},
		{"--body-file=C:reportsfield report # 雪.mdz"},
		{`-FC:reportsfield report # 雪.mdz`},
	} {
		words := append([]string{"issue", "create", "--title", "C:reportsfield report # 雪.mdz"}, fileFlag...)
		err := restoreAliasFileArguments(`issue create --title "$1" --body-file "$1"`, words, []string{path})
		if err != nil {
			t.Fatal(err)
		}
		v, err := parse(words)
		if err != nil || len(v.bodyFiles) != 1 || v.bodyFiles[0].value != path {
			t.Fatalf("Windows file argument damaged: %v (%v)", words, err)
		}
		if words[3] != "C:reportsfield report # 雪.mdz" {
			t.Fatal("repair changed native metadata interpolation")
		}
	}
}
