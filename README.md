![gh-mdzip: one document, ready to post](assets/readme-banner.svg)

# gh-mdzip

Bring an entire [MDZip](https://mdzip.org/) document to a GitHub issue or pull request with `--body-file report.mdz`. Its Markdown becomes the body, and native `gh` uploads the referenced images and videos. One self-contained document, no manual uploads.

## Install and opt in

Requires [GitHub CLI](https://cli.github.com/) **2.103.0+**, authenticated with permission to upload attachments.

```sh
gh extension install BagToad/gh-mdzip
```

Optional agent usage skill: `gh skill install BagToad/gh-mdzip gh-mdzip@v0.0.2`.

In a shell that loads this setup, `gh-mdzip` is a drop-in proxy for your usual `gh` commands. Give agents the optional skill or add this to their guidance: "`--body-file`/`-F` also accepts a self-contained `.mdz` document and uploads its referenced media."

Run the setup command for your shell:

| Shell | Command |
| --- | --- |
| Bash | `eval "$(gh mdzip setup bash)"` |
| Zsh | `eval "$(gh mdzip setup zsh)"` |
| Fish | `gh mdzip setup fish \| source` |
| PowerShell 7.4+ | `gh mdzip setup powershell \| Out-String \| Invoke-Expression` |

Setup prints opt-in shell integration, not a multi-word alias. Bash, Zsh, and Fish use functions; PowerShell uses a temporary script alias to preserve failure status. No profile files are changed. Add the matching command to your shell startup file to keep it. Noninteractive agents must load it in each shell, or invoke `gh mdzip` explicitly.

After upgrading, re-run setup in already-open shells.

## Use

```sh
gh issue create --title "Field report" --body-file report.mdz
gh pr comment 42 -F report.mdz --attach extra.png

# Without shell setup:
gh mdzip issue edit 123 --body-file report.mdz
```

Works with `issue` and `pr` **create, edit, and comment**, including native `new` aliases and regular `gh` command aliases. `--attach report.mdz` remains supported. Ordinary Markdown body files, stdin, attachments, and calls without an MDZip stay native. Remove the function or alias, or start a fresh shell, to opt out.

Use **one archive body source**: `--body-file`/`-F` or legacy `--attach`, never both or another `--body`/body file. Ordinary image/video `--attach` values are compatible. See the [usage skill](skills/gh-mdzip/SKILL.md#flag-combinations) for precise flag conflicts.

Only the entry-point Markdown is published. Local references must use Markdown links/images and point to supported images or videos inside the archive; missing files, other file types, and local HTML media return errors before uploading. Unreferenced files are not uploaded.

Independent community extension. Not affiliated with or endorsed by GitHub or the MDZip project.
