# Local HTTP API

This wrapper runs at `http://127.0.0.1:8090` by default. It is separate from the [university mobile API](mobile-api.en.md).

All POST requests require the configured service Bearer token, `Content-Type: application/json` and known Content-Length. Maximum body size is 16 KiB. Duplicate JSON keys, unknown fields, wrong types, query parameters, compressed or chunked bodies are rejected. Process health is public; account operations require authentication.

## Routes

| Method/path | Exact request fields | Successful response |
| --- | --- | --- |
| `GET /health` | None | `{"ok":true}` |
| `POST /decode` | Raw PNG/JPEG/static WebP bytes | `{ "ok":true,"qr":{...},"fingerprint":"...","width":1280,"height":720,"format":"jpeg" }` |
| `POST /status` | `{}` | `{"ok":true,"mode":"direct","max_concurrency":4}` |
| `POST /login` | `username`, `password` | `{"ok":true,"authenticated":true}` |
| `POST /profile` | `username`, `password` | `{"ok":true,"profile":{...}}` |
| `POST /location-required` | `username`, `password`, `qr` | `{"ok":true,"location_required":true}` |
| `POST /submit` | `username`, `password`, `qr` | `{"ok":true,"result":{...}}` |
| `POST /qr/parse` | `qr` | `{"ok":true,"qr":{...},"fingerprint":"..."}` |

`/health`, `/status`, `/decode` and `/qr/parse` make no university requests. Health/readiness do not verify upstream availability. Busy slots can produce 503 even for authenticated readiness. `/login` validates credentials without returning university tokens or creating a reusable HTTP session. Each account operation logs in again using its own client.

## Profile

Synthetic request:

```json
{"username":"student-login","password":"student-password"}
```

Synthetic response:

```json
{"ok":true,"profile":{"display_name":"Omarov Azamat","full_name":"Omarov Azamat Erzhanuly","first_name":"Azamat","last_name":"Omarov","patronymic":"Erzhanuly","student_id":"12345","person_type":"student"}}
```

`display_name` preserves upstream root `name`; optional `full_name`/`patronymic` are independent and never inferred. First/last name are returned together only when both are valid. Student ID/person type may be null. Nested tokens, photographs and arbitrary profile properties are not exposed. Only the authenticated account's profile is retrieved; there is no arbitrary student-ID lookup.

## Decode an image

`POST /decode` accepts raw bytes using `image/png`, `image/jpeg`, `image/webp` or `application/octet-stream`. Do not send JSON, base64 or multipart. The known Content-Length is required and authentication precedes body reading.

```powershell
$Headers = @{ Authorization = "Bearer $env:PLATONUS_WORKER_TOKEN" }
$Decoded = Invoke-RestMethod -Uri 'http://127.0.0.1:8090/decode' -Method Post -Headers $Headers -ContentType 'image/jpeg' -InFile '.\.private\qr.jpg'
```

A positive response contains `ok:true`, the same `qr` object as `/qr/parse`, `fingerprint`, source `width`/`height` and `format` (`png`, `jpeg` or `webp`). The returned `qr.raw` string can be used in a later `/submit` request. Decoding itself never logs in or contacts the university.

Reading QR image text is not decryption of the opaque `c` value or token recovery. Limits are 8 MiB, 8192 pixels per side and 16 million pixels total. Headers/dimensions are checked before decoding; animation is rejected. The executable reserves all slots and uses a separate Go child with a ten-second hard deadline and kill/reap on timeout.

Processing errors use HTTP 200 with `ok:false` and one of `invalid_image`, `image_too_large`, `no_qr_found`, `unsupported_qr`, `decode_timeout`, `decode_failed`, `ambiguous_qr`; all have `retryable:false`. HTTP content-type errors use 415, oversized input 413, and busy slots 503. A blurred or cropped photo can fail decoding without implying that the upstream code is expired.

## QR and location

```json
{"qr":"{\"a\":\"j\",\"c\":\"example-code\",\"l\":0}"}
```

`/qr/parse` returns a canonical raw string, exact code, `action:"journal"`, boolean `location_flag`, and lowercase SHA-256 fingerprint. This does not verify expiration with the university. The response contains the QR; keep it out of public logs. The wrapper itself stores no history or deduplication state.

For `/location-required` and `/submit`, add username/password to the object. `qr` remains a **string containing QR JSON**, not a nested object. A location-only check does not submit attendance. With `l=0`, the SDK does not perform the upstream location GET; this behavior does not demonstrate a server-side bypass. Unknown location requirements fail closed. The sample code above is not a valid attendance code.

## Submission results

```json
{"ok":true,"result":{"success":true,"message":"Platonus confirmed attendance.","scanned_at":"2026-12-01T10:30:00","discipline":null,"reason_code":null,"upstream_status":200}}
```

The timestamp is illustrative. No missing timezone is fabricated. Discipline remains null because this operation has no verified discipline-name contract. `ok:true` means a recognized operation outcome; only `result.success:true` means positive confirmation. An explicit rejection can be `ok:true` with `success:false`, for example `reason_code:"qr_expired"`.

```json
{"ok":false,"error":{"code":"submission_unknown","retryable":false}}
```

An uncertain write may already have reached the university. Never automatically resubmit it. `needs_location` means the attendance POST was not sent. All `/submit` errors have `retryable:false` in this wrapper. There is no persistent duplicate-prevention database.

## HTTP vs operation errors

Service errors use 400/401/404/405/413/415/503. University/operation errors generally use HTTP 200 and an `ok:false` envelope:

```json
{"ok":false,"error":{"code":"invalid_credentials","retryable":false,"upstream_status":401}}
```

`upstream_status` is optional and describes the university response, not the wrapper response. Raw university errors and tokens are not returned. Always inspect the envelope instead of treating every HTTP 200 as confirmed attendance.

## PowerShell profile request

Set the same service token in this terminal as in the running server. The password is entered interactively rather than embedded in shell history:

```powershell
$Credentials = Get-Credential -Message 'Platonus account'
$Headers = @{ Authorization = "Bearer $env:PLATONUS_WORKER_TOKEN" }
$Payload = @{ username = $Credentials.UserName; password = $Credentials.GetNetworkCredential().Password } | ConvertTo-Json -Compress
$Profile = Invoke-RestMethod -Uri 'http://127.0.0.1:8090/profile' -Method Post -Headers $Headers -ContentType 'application/json; charset=utf-8' -Body ([Text.Encoding]::UTF8.GetBytes($Payload))
$Payload = $null
$Profile
```

## Limits

Default 4, maximum 28 concurrent operations, with no unbounded application queue. Profile and image operations reserve all slots to bound memory. Origins are fixed process configuration and cannot be changed through request JSON. Header read timeout 5 s, request read 15 s, account operation 30 s, response write 50 s. Separate clients share one process; context cancellation is not an OS-level child-process kill guarantee. All examples use synthetic account data.
