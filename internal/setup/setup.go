// Package setup emits opt-in shell integration. It never edits shell profiles.
package setup

import (
	"fmt"
	"path/filepath"
	"strings"
)

func Script(shell, executable string) (string, error) {
	posixPath := filepath.ToSlash(executable)
	posix := "'" + strings.ReplaceAll(posixPath, "'", "'\\''") + "'"
	switch shell {
	case "bash", "zsh":
		return fmt.Sprintf(`unalias gh 2>/dev/null || true
gh() {
  if [ "$#" -gt 0 ] && [ "$1" = "mdzip" ]; then
    command %s "$@"
    return $?
  fi
  command %s mdzip -- "$@"
}
`, posix, posix), nil
	case "fish":
		fish := "'" + strings.NewReplacer(`\`, `\\`, "'", `\'`).Replace(posixPath) + "'"
		return fmt.Sprintf(`function gh
  if test (count $argv) -gt 0; and test "$argv[1]" = mdzip
    command %s $argv
    return $status
  end
  command %s mdzip -- $argv
end
`, fish, fish), nil
	case "powershell", "pwsh":
		ps := "'" + strings.ReplaceAll(executable, "'", "''") + "'"
		proxy := fmt.Sprintf(`$nativeArgs = $args
if (-not ($args.Count -gt 0 -and $args[0] -eq 'mdzip')) {
  $nativeArgs = @('mdzip', '--') + $args
}
if ($MyInvocation.ExpectingInput) {
  $input | & %s @nativeArgs
} else {
  & %s @nativeArgs
}
exit $LASTEXITCODE
`, ps, ps)
		// A PowerShell function resets $? even when its last native command
		// failed. A script alias can exit with the real status without exiting
		// the caller's shell or adding diagnostics.
		return fmt.Sprintf(`if ($PSVersionTable.PSVersion -lt [version]'7.4') {
  throw 'gh-mdzip shell setup requires PowerShell 7.4 or newer.'
}
$ghMdzipDirectory = [IO.Directory]::CreateTempSubdirectory('gh-mdzip-')
$ghMdzipShim = Join-Path $ghMdzipDirectory.FullName 'gh.ps1'
[IO.File]::WriteAllText($ghMdzipShim, '%s')
Set-Alias -Name gh -Value $ghMdzipShim -Scope Global -Force
Register-EngineEvent -SourceIdentifier PowerShell.Exiting -MessageData $ghMdzipDirectory.FullName -Action {
  Remove-Item -LiteralPath $event.MessageData -Recurse -Force
} | Out-Null
`, strings.ReplaceAll(proxy, "'", "''")), nil
	default:
		return "", fmt.Errorf("unsupported shell %q; choose bash, zsh, fish, or powershell", shell)
	}
}
