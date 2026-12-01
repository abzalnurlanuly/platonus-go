# Проверки / Validation

Версия от 1 декабря 2026 года. Проверенная среда: Go 1.27.4, Linux amd64; минимальная версия проекта — Go 1.26.0. Все тесты и проверки сервиса выполнялись без внешней сети.

## Автоматические проверки

- `go test -count=1 ./...`: **52 основных теста и 95 подслучаев — 147 успешных проверок, без отказов**.
- Сохранены **69 сравнений формата мобильных запросов с заранее подготовленными синтетическими fixtures**. Для запуска этих тестов другой runtime не нужен.
- Проверены вход, обновление токенов, профиль и ФИО, QR и Unicode, причины отказов, неизвестные результаты записи, TLS и отсутствие общих токенов между клиентами.
- Декодер проверен на PNG, JPEG, статичном WebP, повороте и инверсии. Проверены несколько кодов, дубликаты, неподдерживаемые QR, размеры до выделения изображения, отмена контекста и отклонение анимации.
- Проверены авторизация до чтения изображения, лимит тела, резервирование слотов, ошибки декодера, ограниченный вывод дочернего процесса, таймаут и завершение процесса.
- `go vet ./...`: успешно.

## Сборки и локальный запуск

- Linux amd64: сборка успешна. Запущенный HTTP-сервис прошёл **12 проверок**, включая настоящий вызов `/decode` с отдельным процессом, разбор QR, авторизацию, ошибочное изображение, методы и завершение.
- Локальная фотография JPEG 720 × 1280 успешно прочитана через `/decode` за 284 мс в одном измерении при ограничении тестового контейнера до 0,5 CPU. Это результат одного изображения, а не гарантия скорости для всех фотографий.
- Windows amd64: кросс-сборка успешна. На Windows бинарник в этой среде не запускался.
- Прочитанный текст фотографии не сохранялся и не включён в архив. Запросов к университетскому API в этих проверках не было.
- В ZIP входят только исходники и документация; тестовые бинарники, зависимости и фотографии не включены.

## Фактические ограничения

Распознавание QR не расшифровывает содержимое поля `c`. Декодер извлекает текст и проверяет поддерживаемый формат. Требование координат проверяется через известный запрос; формат передачи координат не подтверждён. Подмена геолокации не реализована. Результат `needs_location` не означает успешную отметку.

Контекст SDK прерывает чтение и проверяется между этапами. Жёсткий десятисекундный предел в готовом HTTP-сервисе обеспечивается отдельным процессом декодирования; это не обещание принудительного прерывания любой сторонней функции внутри SDK. Лимит Go-памяти дочернего процесса является мягким, размеры изображения проверяются отдельно.

PowerShell-скрипт публикации здесь не запускался. Удалённый репозиторий не создавался. Проверки подтверждают зафиксированный контракт и локальную реализацию, но не гарантируют постоянную совместимость с любым экземпляром сервера.

`SOURCE-MANIFEST.json` содержит контрольные суммы исходного ZIP. После назначения собственного module path файлы меняются; архивный манифест исключён из Git.

## English

Validated on 1 December 2026 using Go 1.27.4, Linux amd64. The module requires Go 1.26.0 or newer. All tests and HTTP smoke checks ran without external network access.

- **52 top-level tests plus 95 subtests: 147 passes, zero failures**, including 69 synthetic wire-contract fixtures.
- PNG, JPEG, static WebP, rotated/inverted images, Unicode, duplicates, multiple QR ambiguity, allocation limits, animation rejection and cancellation were tested.
- HTTP authentication, all-slot admission, child-process deadlines/output validation and no automatic attendance retries were tested.
- `go vet ./...` passed. Linux and Windows amd64 builds succeeded; Windows was cross-compiled, not executed on a Windows host here.
- The running Linux HTTP service passed 12 checks. A local 720 × 1280 JPEG photograph decoded through the isolated endpoint in 284 ms for one measurement under a 0.5 CPU limit. No decoded photo payload is included in the archive.
- No university requests or attendance submissions were made during validation.
- Location requirement lookup is implemented; the coordinate-submission contract is not established. Location spoofing is not implemented, and `needs_location` is not success.
- SDK cancellation is cooperative. The executable's HTTP decoder has a separate killable process and a ten-second deadline; its Go memory target is soft.
- The publishing script was not executed and no remote repository was created. Sources, documentation and dependency checksums are included; compiled binaries, downloaded dependencies and photographs are excluded.
