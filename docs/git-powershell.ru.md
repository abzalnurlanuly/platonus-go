# Создание приватного GitHub-репозитория из PowerShell

Команды рассчитаны на новую распакованную папку `C:\Repositories\platonus-go`. Git, Go и GitHub CLI должны быть установлены. В архиве нет `.git`; эти команды создают новый репозиторий.

## Войти и назначить адрес Go-модуля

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
```

Замена module path нужна, чтобы проект импортировался с адреса вашего репозитория. После неё импорты и документация используют один адрес. Без-BOM UTF-8 сохраняет совместимость с Windows PowerShell 5.1.

## Создать коммит и репозиторий

Если Git ещё не настроен, сначала укажите свои настоящие значения. Это локальные настройки данного репозитория; `git init` выполните перед ними:

```powershell
git init -b main
git config user.name 'YOUR NAME'
git config user.email 'YOUR GIT EMAIL'
```

Если имя и почта уже заданы глобально, две строки `git config` не нужны.

```powershell
git add -- .gitignore .env.example go.mod go.sum '*.go' README.md README.en.md docs cmd internal examples scripts testdata VALIDATION.md
git diff --cached --stat
git commit -m 'Initial standalone Platonus Go SDK and HTTP API'
if ($LASTEXITCODE -ne 0) { throw 'Commit failed; stop before creating repository' }
gh repo create "$Owner/$Repository" --private --source=. --remote=origin --push
```

Последняя команда создаёт репозиторий на GitHub, добавляет `origin` и отправляет локальные коммиты. Если такое имя уже занято, выберите другое до замены module path. Скрипт `scripts/new-github-repo.ps1` выполняет тот же процесс автоматически и останавливается, если `.git` уже существует.

## Следующие обновления

```powershell
git status --short
git diff
git add -- '*.go' go.mod go.sum README.md README.en.md docs cmd internal examples scripts testdata VALIDATION.md .gitignore .env.example
git diff --cached --stat
git commit -m 'Update Platonus client'
git push
```

`go.sum` уже входит в проект и должен обновляться вместе с зависимостями. Другие новые исходные файлы добавляйте явно. Не коммитьте `.private`, рабочий `.env`, токены, реальные аккаунты, QR или готовые бинарники. `.gitignore` не удаляет секрет из уже созданного коммита.

Официальная документация: [gh auth login](https://cli.github.com/manual/gh_auth_login), [gh repo create](https://cli.github.com/manual/gh_repo_create).
