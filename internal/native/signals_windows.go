package native

import (
	"os"
	"os/exec"
)

func forwardedSignals() []os.Signal { return []os.Signal{os.Interrupt} }

func exitCode(err *exec.ExitError) int {
	if code := err.ExitCode(); code >= 0 {
		return code
	}
	return 1
}
