package native

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv("MDZIP_NATIVE_HELPER") == "1" {
		input, err := io.ReadAll(os.Stdin)
		if err != nil {
			os.Exit(90)
		}
		_ = json.NewEncoder(os.Stdout).Encode(struct {
			Args  []string
			Input string
		}{os.Args[1:], string(input)})
		fmt.Fprint(os.Stderr, "native diagnostics\n")
		os.Exit(23)
	}
	os.Exit(m.Run())
}

func TestNativeProcessPreservesArgumentsStreamsAndExit(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MDZIP_NATIVE_HELPER", "1")
	args := []string{"issue", "create", "--title", "' \" ; $ ( ) 雪", "--body", "", "--", "--attach"}
	var out, stderr bytes.Buffer
	err = (&CLI{Executable: executable}).Run(args, Streams{In: bytes.NewBufferString("stdin\nbytes\n"), Out: &out, Err: &stderr})
	exit, ok := err.(*ExitError)
	if !ok || exit.Code != 23 {
		t.Fatalf("native exit status changed: %v", err)
	}
	var result struct {
		Args  []string
		Input string
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.Args, args) || result.Input != "stdin\nbytes\n" || stderr.String() != "native diagnostics\n" {
		t.Fatalf("subprocess contract changed: %#v stderr=%s", result, &stderr)
	}
}

func TestFindRejectsRelativeOverride(t *testing.T) {
	t.Setenv("GH_PATH", "relative-gh")
	if _, err := Find(); err == nil {
		t.Fatal("relative executable accepted")
	}
}
