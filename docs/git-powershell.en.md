# Publish from PowerShell

Use a fresh extracted `C:\Repositories\platonus-go` directory. Install Git, Go and GitHub CLI first. These commands create a new private repository from the extracted sources.

```powershell
Set-Location C:\Repositories\platonus-go
gh auth login --hostname github.com --git-protocol https --web
gh auth setup-git --hostname github.com
$Repository = 'platonus-go'
$Owner = (gh api user --jq .login).Trim()
if ($LASTEXITCODE -ne 0) { throw 'GitHub account lookup failed' }
$Module = "github.com/$Owner/$Repository"
$OldModule = [regex]::Match([IO.File]::ReadAllText((Join-Path $PWD 'go.mod')), '(?m)^module\s+(\S+)').Groups[1].Value
if (-not $OldModule) { throw 'No Go module found' }
$Utf8 = New-Object System.Text.UTF8Encoding($false)
Get-ChildItem -Recurse -File | Where-Object { $_.Extension -in '.go','.md' -or $_.Name -eq 'go.mod' } | ForEach-Object {
    $Text = [IO.File]::ReadAllText($_.FullName)
    [IO.File]::WriteAllText($_.FullName, $Text.Replace($OldModule,$Module), $Utf8)
}
go test ./...
if ($LASTEXITCODE -ne 0) { throw 'Tests failed; stop before committing' }
git init -b main
```

If no Git author identity is configured, set your own values before committing:

```powershell
git config user.name 'YOUR NAME'
git config user.email 'YOUR GIT EMAIL'
```

```powershell
git add -- .gitignore .env.example go.mod go.sum '*.go' README.md README.en.md docs cmd internal examples scripts testdata VALIDATION.md
git diff --cached --stat
git commit -m 'Initial standalone Platonus Go SDK and HTTP API'
if ($LASTEXITCODE -ne 0) { throw 'Commit failed' }
gh repo create "$Owner/$Repository" --private --source=. --remote=origin --push
```

For later changes, inspect `git status` and `git diff`, stage source/documentation, commit, then run `git push`. Never commit real accounts, QR codes, tokens or `.private` files. The supplied script automates this initial setup but refuses an existing `.git` directory.

Official references: [authentication](https://cli.github.com/manual/gh_auth_login), [repository creation](https://cli.github.com/manual/gh_repo_create).
