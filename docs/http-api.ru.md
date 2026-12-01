# HTTP API этого проекта

Это локальная обёртка над Go-клиентом. Университетские пути описаны [отдельно](mobile-api.ru.md). Адрес ниже — пример локального запуска, а не адрес университета:

```text
http://127.0.0.1:8090
```

## Общие правила

Для всех POST нужны `Authorization: Bearer <PLATONUS_WORKER_TOKEN>` и известная длина тела. Обычные операции принимают `application/json`, а `/decode` — байты изображения. Библиотеки HTTP обычно выставляют Content-Length сами, если передать строку или массив байтов. Chunked и HTTP Content-Encoding отклоняются. В JSON запрещены повторные ключи, неизвестные поля и неправильные типы. Query-параметры не допускаются. Предел JSON — 16 KiB, изображения `/decode` — 8 MiB.

Каждый запрос к аккаунту выполняет отдельный вход и использует отдельный клиент. Сервер не сохраняет аккаунты или университетские токены между запросами. В API нет метода получения чужого профиля по ID: `/profile` читает только профиль аккаунта, с которым был выполнен вход.

Ошибки самого сервиса используют HTTP 400/401/404/405/413/415/503. Ошибка университета или отрицательный результат операции обычно приходят с HTTP 200, поэтому обязательно проверяйте `ok` и затем `result.success`. Не считайте любой 200 успешной отметкой.

```json
{"ok":false,"error":{"code":"invalid_credentials","retryable":false,"upstream_status":401}}
```

В `upstream_status` находится код ответа университета, если он известен. Это не HTTP-статус текущего ответа локального сервиса. Поле необязательно. Исходные сообщения университета и токены клиенту не передаются.

## GET /health

Не требует авторизации. Не вызывает университет.

```json
{"ok":true}
```

Это проверка процесса. Она ничего не говорит о доступности Platonus, правильности пароля или возможности отметки.

## POST /status

Тело: `{}`. Проверяет локальную готовность и показывает установленный предел параллельности, не обращаясь к университету.

```json
{"ok":true,"mode":"direct","max_concurrency":4}
```

При занятых рабочих слотах сервис может ответить `503 worker_busy`.

## POST /login

```json
{"username":"student-login","password":"student-password"}
```

Успешный ответ:

```json
{"ok":true,"authenticated":true}
```

Метод только проверяет возможность входа. Он не возвращает access/refresh token и не создаёт сессию для следующего HTTP-запроса. При последующем `/profile` или `/submit` логин и пароль нужно передать снова.

## POST /profile

Тело такое же, как у `/login`.

Пример ответа с вымышленными данными:

```json
{
  "ok": true,
  "profile": {
    "display_name": "Омаров Азамат",
    "full_name": "Омаров Азамат Ержанұлы",
    "first_name": "Азамат",
    "last_name": "Омаров",
    "patronymic": "Ержанұлы",
    "student_id": "12345",
    "person_type": "student"
  }
}
```

`display_name` берётся из проверенного корневого поля `name`. `full_name` и `patronymic` необязательны и не подставляются вместо него. Отдельные `first_name`/`last_name` возвращаются только парой, когда оба значения корректны. `student_id` и `person_type` могут быть `null`. Другие поля сырого профиля, включая вложенные токены и фотографию, не выдаются.

## POST /decode

Принимает сырые байты PNG, JPEG или статичного WebP. Допустимые Content-Type: `image/png`, `image/jpeg`, `image/webp`, `application/octet-stream`. Это не JSON, не base64 и не multipart. Заголовок Content-Length должен быть известен. Авторизация проверяется до чтения тела.

```powershell
$Headers = @{ Authorization = "Bearer $env:PLATONUS_WORKER_TOKEN" }
$Decoded = Invoke-RestMethod -Uri 'http://127.0.0.1:8090/decode' -Method Post -Headers $Headers -ContentType 'image/jpeg' -InFile '.\.private\qr.jpg'
```

Условный ответ для вымышленного кода:

```json
{
  "ok": true,
  "qr": {
    "raw": "{\"a\":\"j\",\"c\":\"example-code\",\"l\":0}",
    "code": "example-code",
    "action": "journal",
    "location_flag": false
  },
  "fingerprint": "<64 lowercase hex characters>",
  "width": 1280,
  "height": 720,
  "format": "jpeg"
}
```

Распознавание читает текст из QR и проверяет структуру `{a,c,l}`. Оно не расшифровывает непрозрачное значение `c`, не восстанавливает токены и не проверяет QR у университета. Текст `qr.raw` можно передать в `/submit`, но декодер сам ничего не подтверждает.

Максимум входа — 8 MiB, до 8192 пикселей на сторону и до 16 миллионов пикселей всего. Заголовок и размеры проверяются до выделения полного изображения. Анимация не поддерживается. Занимаются все рабочие слоты; исполняемый HTTP-сервис запускает Go-декодер отдельным процессом с жёстким пределом 10 секунд и завершает просроченный процесс.

Ошибки обработки возвращаются с HTTP 200 и `ok:false`: `invalid_image`, `image_too_large`, `no_qr_found`, `unsupported_qr`, `decode_timeout`, `decode_failed`, `ambiguous_qr`. У них `retryable:false`. Неверный HTTP Content-Type даёт 415, слишком большое тело — 413, занятые слоты — 503. Размытое или обрезанное фото может не распознаться; это не означает, что QR недействителен на сервере.

## POST /qr/parse

Работает локально, вход в аккаунт не нужен. Требуется серверный Bearer-токен.

```json
{"qr":"{\"a\":\"j\",\"c\":\"example-code\",\"l\":0}"}
```

Ответ содержит канонический QR и SHA-256 отпечаток:

```json
{
  "ok": true,
  "qr": {
    "raw": "{\"a\":\"j\",\"c\":\"example-code\",\"l\":0}",
    "code": "example-code",
    "action": "journal",
    "location_flag": false
  },
  "fingerprint": "<64 lowercase hex characters>"
}
```

Примерный `example-code` не является действующим кодом. Парсер не проверяет срок действия QR у университета. Не логируйте ответ в общедоступные журналы: он содержит исходный QR. Сам сервис QR не сохраняет и дедупликацию не ведёт.

## POST /location-required

```json
{
  "username": "student-login",
  "password": "student-password",
  "qr": "{\"a\":\"j\",\"c\":\"example-code\",\"l\":1}"
}
```

```json
{"ok":true,"location_required":true}
```

Метод не отправляет подтверждение. При `l=1` выполняется университетский GET проверки. При `l=0` SDK возвращает `false` без этого GET: это поведение клиента и оно не подтверждает недостаток серверной проверки. Неизвестный либо неподдерживаемый ответ проверки не трактуется как разрешение обойти геолокацию.

## POST /submit

Тело: `username`, `password`, `qr`, как выше. Сначала выполняется вход и проверка требования геолокации. Поле `c` отправляется в мобильный endpoint подтверждения только если клиенту не требуется геолокация.

```json
{
  "ok": true,
  "result": {
    "success": true,
    "message": "Platonus confirmed attendance.",
    "scanned_at": "2026-12-01T10:30:00",
    "discipline": null,
    "reason_code": null,
    "upstream_status": 200
  }
}
```

Время — условный пример. Его формат зависит от фактического ответа. Часовой пояс, который сервер не передал, клиент не добавляет. `discipline` остаётся `null`: подтверждённого названия дисциплины из этой операции у нас нет.

Явный отказ может выглядеть так:

```json
{"ok":true,"result":{"success":false,"message":"Platonus did not confirm attendance.","scanned_at":null,"discipline":null,"reason_code":"qr_expired","upstream_status":400}}
```

Неопределённая запись:

```json
{"ok":false,"error":{"code":"submission_unknown","retryable":false}}
```

`ok:true` означает, что получен распознанный результат операции. Положительная отметка — только `result.success:true`. `needs_location` означает, что SDK не отправил attendance POST. `submission_unknown` означает, что запись могла произойти: автоматический повтор запрещён логикой вызывающего приложения. Для всех ошибок `/submit` оболочка возвращает `retryable:false`.

## PowerShell: получить свой профиль

В этой консоли должен быть установлен тот же `PLATONUS_WORKER_TOKEN`, что и в запущенном сервисе. Пароль вводится в отдельном окне и не помещается в текст команды:

```powershell
$Credentials = Get-Credential -Message 'Учётная запись Platonus'
$Headers = @{ Authorization = "Bearer $env:PLATONUS_WORKER_TOKEN" }
$Payload = @{ username = $Credentials.UserName; password = $Credentials.GetNetworkCredential().Password } | ConvertTo-Json -Compress
$Profile = Invoke-RestMethod -Uri 'http://127.0.0.1:8090/profile' -Method Post -Headers $Headers -ContentType 'application/json; charset=utf-8' -Body ([Text.Encoding]::UTF8.GetBytes($Payload))
$Payload = $null
$Profile
```

Для отправки QR тело дополняется строковым полем `qr`. Не вставляйте рабочие пароли или QR в исходники, историю команд или issue. Примеры в документации синтетические.

## Ограничения

- До 28 одновременных операций аккаунтов, по умолчанию 4. Перегрузка возвращает `worker_busy`, не создавая неограниченную очередь.
- Профиль и декодирование занимают все рабочие слоты; профиль резервирует их, чтобы не удерживать десятки ответов по 2 MiB одновременно.
- Чтение заголовков — 5 с, чтение запроса — 15 с, операция после чтения — 30 с, запись ответа — 50 с.
- Входные origins фиксируются конфигурацией процесса. Клиент HTTP API не может подменить адрес университета через JSON.
- Отдельные клиенты разделяют процесс; это не изоляция ОС. Для жёсткого завершения всего процесса и квот памяти используйте внешний супервизор.
