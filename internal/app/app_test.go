package app

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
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
			if stderr.Len() != 0 || len(client.outputs) != 0 || len(client.calls) != 1 {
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
		{"--body="}, {"-bbody"}, {"-F", "-"}, {"--editor"}, {"-e"}, {"--web"},
		{"--template", "bug"}, {"--recover", "state"}, {"--delete-last"}, {"--dry-run"},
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
