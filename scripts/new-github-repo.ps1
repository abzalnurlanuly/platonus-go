[CmdletBinding()]
param([ValidatePattern('^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$')][string]$Repository = 'platonus-go')

$ErrorActionPreference = 'Stop'
$Root = Split-Path -Parent $PSScriptRoot
Set-Location $Root

function Run-Native {
    param([string]$Program, [string[]]$NativeArgs)
    & $Program @NativeArgs
    if ($LASTEXITCODE -ne 0) { throw "$Program failed with exit code $LASTEXITCODE" }
}

foreach ($Tool in @('git', 'gh', 'go')) {
    if (-not (Get-Command $Tool -ErrorAction SilentlyContinue)) { throw "Install $Tool and reopen PowerShell." }
}
if (Test-Path (Join-Path $Root '.git')) { throw 'Use a fresh extracted directory. This script creates a new repository.' }
$GitName = & git config --get user.name
if ($LASTEXITCODE -ne 0 -or -not $GitName) { throw 'Configure Git author first: git config --global user.name "YOUR NAME"' }
$GitEmail = & git config --get user.email
if ($LASTEXITCODE -ne 0 -or -not $GitEmail) { throw 'Configure Git author first: git config --global user.email "YOUR GIT EMAIL"' }
& gh auth status --hostname github.com 2>$null
if ($LASTEXITCODE -ne 0) { throw 'Run: gh auth login --hostname github.com --git-protocol https --web' }
$Owner = (& gh api user --jq .login).Trim()
if ($LASTEXITCODE -ne 0 -or $Owner -notmatch '^[A-Za-z0-9-]+$') { throw 'Could not determine the authenticated GitHub account.' }
$Module = "github.com/$Owner/$Repository"
$ModPath = Join-Path $Root 'go.mod'
$OldModule = [regex]::Match([IO.File]::ReadAllText($ModPath), '(?m)^module\s+(\S+)').Groups[1].Value
if (-not $OldModule) { throw 'go.mod has no module declaration.' }
$Utf8 = New-Object System.Text.UTF8Encoding($false)
$Files = Get-ChildItem $Root -Recurse -File | Where-Object { $_.Extension -eq '.go' -or $_.Extension -eq '.md' -or $_.Name -eq 'go.mod' }
foreach ($File in $Files) {
    $Text = [IO.File]::ReadAllText($File.FullName)
    $Updated = $Text.Replace($OldModule, $Module)
    if ($Updated -ne $Text) { [IO.File]::WriteAllText($File.FullName, $Updated, $Utf8) }
}
Run-Native -Program go -NativeArgs @('test', './...')
Run-Native -Program git -NativeArgs @('init', '-b', 'main')
Run-Native -Program git -NativeArgs @('add', '--', '.gitignore', '.env.example', 'go.mod', 'go.sum', '*.go', 'README.md', 'README.en.md', 'docs', 'cmd', 'internal', 'examples', 'scripts', 'testdata', 'VALIDATION.md')
Run-Native -Program git -NativeArgs @('diff', '--cached', '--stat')
Run-Native -Program git -NativeArgs @('commit', '-m', 'Initial standalone Platonus Go SDK and HTTP API')
Run-Native -Program gh -NativeArgs @('auth', 'setup-git', '--hostname', 'github.com')
Run-Native -Program gh -NativeArgs @('repo', 'create', "$Owner/$Repository", '--private', '--source=.', '--remote=origin', '--push')
Write-Host "Created private repository: https://github.com/$Owner/$Repository"
