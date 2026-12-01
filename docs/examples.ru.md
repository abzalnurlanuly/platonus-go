# Примеры использования SDK

Примеры — запускаемые Go-программы. Распознавание изображения работает локально; профиль и подтверждение обращаются к серверу только при явном запуске. Тесты `go test ./...` их `main()` не выполняют.

## QR из фотографии

Для распознавания не требуются адрес сервера, логин или пароль. Передайте путь к изображению; бинарные данные не нужно пропускать через текстовый PowerShell pipeline:

```powershell
go run ./examples/decode .\.private\qr.jpg
```

Пример выводит распознанный `qr`, отпечаток, размеры и формат изображения. Это чтение текста QR, а не расшифровка значения `c`. Содержимое результата может быть чувствительным — не публикуйте его в логи или issue.

Можно сделать ту же операцию через HTTP, затем передать `qr.raw` для подтверждения. Сервисный токен в текущей консоли должен совпадать с запущенным процессом:

```powershell
$Headers = @{ Authorization = "Bearer $env:PLATONUS_WORKER_TOKEN" }
$Decoded = Invoke-RestMethod -Uri 'http://127.0.0.1:8090/decode' -Method Post -Headers $Headers -ContentType 'image/jpeg' -InFile '.\.private\qr.jpg'
if (-not $Decoded.ok) { throw "QR processing failed: $($Decoded.error.code)" }
$Credentials = Get-Credential -Message 'Учётная запись Platonus'
$Payload = @{ username = $Credentials.UserName; password = $Credentials.GetNetworkCredential().Password; qr = $Decoded.qr.raw } | ConvertTo-Json -Compress
$Result = Invoke-RestMethod -Uri 'http://127.0.0.1:8090/submit' -Method Post -Headers $Headers -ContentType 'application/json; charset=utf-8' -Body ([Text.Encoding]::UTF8.GetBytes($Payload))
$Payload = $null
$Result
```

Эта цепочка действительно отправляет запрос подтверждения при поддерживаемых условиях. `ok:true` ещё не означает положительную отметку: проверяйте `result.success`. При `needs_location` координаты не отправляются — их контракт не подтверждён. При `submission_unknown` не повторяйте запрос автоматически; проверьте официальный журнал.

## Профиль

Перед выполнением замените `https://university.example` на реальный HTTPS origin вашего экземпляра.

```powershell
$env:PLATONUS_ORIGIN = 'https://university.example'
$env:PLATONUS_MINIAPP_ORIGIN = 'https://m.platonus.kz'
$Credentials = Get-Credential -Message 'Учётная запись Platonus'
$env:PLATONUS_USERNAME = $Credentials.UserName
$env:PLATONUS_PASSWORD = $Credentials.GetNetworkCredential().Password
go run ./examples/profile
Remove-Item Env:PLATONUS_PASSWORD
Remove-Item Env:PLATONUS_USERNAME
```

Перед запуском настройте действительный адрес экземпляра через `PLATONUS_ORIGIN` и origin мини-приложения через `PLATONUS_MINIAPP_ORIGIN`; язык — через `PLATONUS_LANGUAGE`. Привязки к конкретному университету в примерах нет. Для своего CA bundle доступен `PLATONUS_CA_FILE`.

## Одно подтверждение

Передайте через stdin уже распознанный QR JSON. Папка `.private/` исключена из Git:

```powershell
$OutputEncoding = New-Object System.Text.UTF8Encoding($false)
Get-Content .\.private\qr.json -Raw -Encoding UTF8 | go run ./examples/attendance
```

Пример читает только поддерживаемую структуру `{a,c,l}`, входит с `PLATONUS_USERNAME`/`PLATONUS_PASSWORD` и вызывает `Submit`. Ошибку нельзя автоматически превращать в ещё одну попытку. Проверяйте `success` в результате и официальный журнал при неопределённом ответе.

## Несколько независимых аккаунтов

Формат `.private/batch.json` ниже — только шаблон с вымышленными значениями:

```json
{
  "qr": "{\"a\":\"j\",\"c\":\"example-code\",\"l\":0}",
  "accounts": [
    {"username":"student-one","password":"replace-locally"},
    {"username":"student-two","password":"replace-locally"}
  ]
}
```

```powershell
$OutputEncoding = New-Object System.Text.UTF8Encoding($false)
Get-Content .\.private\batch.json -Raw -Encoding UTF8 | go run ./examples/parallel -parallel 4
```

Допустимы 1–28 аккаунтов и 1–28 рабочих горутин. Для одновременной обработки всех 28 используйте `-parallel 28`. Каждый аккаунт получает отдельный `Client`, собственные токены и соединение. Искусственных задержек и повторных отправок нет. Результаты сохраняют порядок входа и содержат индекс вместо логина. Параметр параллельности относится к этому примеру, а не к отдельно запущенному HTTP-сервису.

Ввод ограничен 128 KiB. Клиенты имеют 30-секундный контекст. Это не обещание, что вся пачка завершится за 30 секунд: при меньшей параллельности часть аккаунтов начнёт работу после предыдущих. Сервер университета может ограничивать запросы или отвечать медленно.

Пароли нужны для выполнения операции и временно присутствуют в памяти. Обнуление буфера не является гарантией удаления всех копий Go-строк. Не сохраняйте файл аккаунтов в Git и не передавайте его вместе с репозиторием.
