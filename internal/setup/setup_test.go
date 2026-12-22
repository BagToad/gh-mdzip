package setup

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

type captured struct {
	Args  []string
	Stdin string
}

func TestMain(m *testing.M) {
	if os.Getenv("MDZIP_SETUP_HELPER") == "1" {
		input, err := io.ReadAll(os.Stdin)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(91)
		}
		if err := json.NewEncoder(os.Stdout).Encode(captured{os.Args[1:], string(input)}); err != nil {
			os.Exit(92)
		}
		fmt.Fprint(os.Stderr, "native stderr\n")
		os.Exit(37)
	}
	os.Exit(m.Run())
}

func shells(t *testing.T) []string {
	t.Helper()
	required := os.Getenv("MDZIP_REQUIRE_SHELL")
	var available []string
	for _, shell := range []string{"bash", "zsh", "fish", "pwsh"} {
		if required != "" && shell != required {
			continue
		}
		if _, err := exec.LookPath(shell); err != nil {
			if required != "" {
				t.Fatalf("required real shell %s is unavailable: %v", shell, err)
			}
			t.Logf("%s unavailable; not exercised on this machine", shell)
			continue
		}
		available = append(available, shell)
	}
	return available
}

func helper(t *testing.T) string {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	name := "native gh's $ [雪]"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	filename := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(filename, data, 0700); err != nil {
		t.Fatal(err)
	}
	return filename
}

func quote(shell, value string) string {
	if shell == "pwsh" {
		return "'" + strings.ReplaceAll(value, "'", "''") + "'"
	}
	if shell == "fish" {
		return "'" + strings.NewReplacer(`\`, `\\`, "'", `\'`).Replace(value) + "'"
	}
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func runShell(t *testing.T, shell, script string, input io.Reader, helperMode bool) ([]byte, []byte, int) {
	t.Helper()
	dir := t.TempDir()
	filename := filepath.Join(dir, "run")
	var args []string
	switch shell {
	case "bash":
		filename += ".sh"
		args = []string{"--noprofile", "--norc", filename}
	case "zsh":
		filename += ".zsh"
		args = []string{"-f", filename}
	case "fish":
		filename += ".fish"
		args = []string{"--no-config", filename}
	case "pwsh":
		filename += ".ps1"
		args = []string{"-NoProfile", "-NonInteractive", "-File", filename}
	}
	if err := os.WriteFile(filename, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(shell, args...)
	cmd.Env = isolatedEnvironment(dir)
	if helperMode {
		cmd.Env = append(cmd.Env, "MDZIP_SETUP_HELPER=1")
	}
	cmd.Stdin = input
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		} else {
			t.Fatal(err)
		}
	}
	return stdout.Bytes(), stderr.Bytes(), code
}

func isolatedEnvironment(dir string) []string {
	return append(os.Environ(),
		"GH_CONFIG_DIR="+dir, "ZDOTDIR="+dir, "HOME="+dir, "USERPROFILE="+dir,
		"XDG_CONFIG_HOME="+dir, "XDG_CACHE_HOME="+dir, "XDG_DATA_HOME="+dir,
		"TMPDIR="+dir, "TMP="+dir, "TEMP="+dir, "DOTNET_CLI_HOME="+dir,
		"POWERSHELL_TELEMETRY_OPTOUT=1", "DOTNET_CLI_TELEMETRY_OPTOUT=1")
}

func scriptInvocation(shell string, args []string) string {
	var out strings.Builder
	out.WriteString("gh")
	for _, arg := range args {
		out.WriteByte(' ')
		out.WriteString(quote(shell, arg))
	}
	switch shell {
	case "pwsh":
		out.WriteString("\nexit $LASTEXITCODE\n")
	case "fish":
		out.WriteString("\nexit $status\n")
	default:
		out.WriteString("\nexit $?\n")
	}
	return out.String()
}

func TestShellSetupPreservesArgumentsStreamsAndExit(t *testing.T) {
	executable := helper(t)
	for _, shell := range shells(t) {
		t.Run(shell, func(t *testing.T) {
			setup, err := Script(shell, executable)
			if err != nil {
				t.Fatal(err)
			}
			for _, test := range []struct {
				name  string
				args  []string
				route bool
			}{
				{"ordinary", []string{"issue", "create", "--title", "quotes ' \" $; 雪", "--body", ""}, false},
				{"attachment", []string{"issue", "create", "--attach", "report # 雪.mdz", "--title", "a,b"}, true},
				{"equals", []string{"pr", "edit", "--attach=space name.mdz"}, true},
				{"explicit extension", []string{"mdzip", "pr", "comment", "2", "--attach", "report.mdz"}, false},
			} {
				t.Run(test.name, func(t *testing.T) {
					stdout, stderr, code := runShell(t, shell, setup+scriptInvocation(shell, test.args), strings.NewReader("input\nwith bytes\n"), true)
					if code != 37 {
						t.Fatalf("exit %d, want 37; stderr=%s stdout=%s", code, stderr, stdout)
					}
					if string(stderr) != "native stderr\n" {
						t.Fatalf("stderr changed: %q", stderr)
					}
					var got captured
					if err := json.Unmarshal(stdout, &got); err != nil {
						t.Fatalf("bad helper output %q: %v", stdout, err)
					}
					want := test.args
					if test.route {
						want = append([]string{"mdzip"}, want...)
					}
					if !reflect.DeepEqual(got.Args, want) || got.Stdin != "input\nwith bytes\n" {
						t.Fatalf("got %#v, want args %#v and original stdin", got, want)
					}
				})
			}
			if shell == "pwsh" {
				stdout, stderr, code := runShell(t, shell, setup+"'pipeline body' | gh issue comment 1 --attach report.mdz\nexit $LASTEXITCODE\n", nil, true)
				var got captured
				if err := json.Unmarshal(stdout, &got); err != nil || code != 37 || strings.TrimSpace(got.Stdin) != "pipeline body" {
					t.Fatalf("PowerShell pipeline lost: stdout=%s stderr=%s exit=%d err=%v", stdout, stderr, code, err)
				}
			}
		})
	}
}

func TestShellSetupKeepsRealNativeVersion(t *testing.T) {
	executable, err := exec.LookPath("gh")
	if err != nil {
		if os.Getenv("MDZIP_REQUIRE_SHELL") != "" {
			t.Fatal("real gh is required for the shell matrix")
		}

		t.Skip("real gh unavailable")
	}
	want, err := exec.Command(executable, "--version").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, shell := range shells(t) {
		t.Run(shell, func(t *testing.T) {
			setup, err := Script(shell, executable)
			if err != nil {
				t.Fatal(err)
			}
			stdout, stderr, code := runShell(t, shell, setup+scriptInvocation(shell, []string{"--version"}), nil, false)
			if code != 0 || !bytes.Equal(stdout, want) || len(stderr) != 0 {
				t.Fatalf("real native version changed: stdout=%s stderr=%s exit=%d", stdout, stderr, code)
			}
		})
	}
}

func TestPowerShellNativeFailureStatus(t *testing.T) {
	required := os.Getenv("MDZIP_REQUIRE_SHELL")
	if required != "" && required != "pwsh" {
		t.Skip("another shell is selected")
	}
	if _, err := exec.LookPath("pwsh"); err != nil {
		if required == "pwsh" {
			t.Fatal(err)
		}
		t.Skip("PowerShell unavailable on this machine")
	}
	executable := helper(t)
	setup, err := Script("pwsh", executable)
	if err != nil {
		t.Fatal(err)
	}
	probe := setup + `
gh --version
if ($?) { throw 'native failure became success' }
if ($LASTEXITCODE -ne 37) { throw 'numeric native status changed' }
gh issue create --attach report.mdz && 'unexpected-success-branch'
gh issue create --attach report.mdz || 'expected-failure-branch'
if ($LASTEXITCODE -ne 37) { throw 'numeric attachment status changed' }
exit 0
`
	stdout, stderr, code := runShell(t, "pwsh", probe, nil, true)
	if code != 0 || bytes.Contains(stdout, []byte("unexpected-success-branch")) ||
		!bytes.Contains(stdout, []byte("expected-failure-branch")) {
		t.Fatalf("PowerShell conditionals changed: stdout=%s stderr=%s exit=%d", stdout, stderr, code)
	}
	if string(stderr) != strings.Repeat("native stderr\n", 3) {
		t.Fatalf("wrapper added diagnostics: %s", stderr)
	}
	for _, command := range []string{
		"& " + quote("pwsh", executable) + " --version",
		setup + "\ngh --version",
	} {
		cmd := exec.Command("pwsh", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", command)
		cmd.Env = append(isolatedEnvironment(t.TempDir()), "MDZIP_SETUP_HELPER=1")
		var out, errOut bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errOut
		err := cmd.Run()
		exit, ok := err.(*exec.ExitError)
		if !ok || exit.ExitCode() != 1 || errOut.String() != "native stderr\n" {
			t.Fatalf("enclosing PowerShell -Command status changed: exit=%v stdout=%s stderr=%s", err, &out, &errOut)
		}
	}
}
