# Platonus mobile API: verified operations and client behavior

[Русская версия](mobile-api.ru.md) · [README](../README.en.md)

This document describes requests sent **to the university Platonus instance**, as implemented by the Go client. It is not official Platonus documentation or a promise of compatibility with every university. The protocol was reverse-engineered from the mobile flow and ported from the previously verified Python client. Request formats, headers, session renewal and response handling are retained and covered by offline tests.

The implemented operations are login, token refresh, the signed-in student's profile, checking whether location is required, and QR attendance confirmation. Grades, the complete student roster, teacher journals and timetable APIs are not claimed: those operations were not established by this implementation.

## Origins and two separate APIs

The university origin is configuration. The following is a template: replace `https://university.example` with the actual HTTPS origin of your instance.

| Value | Address | Purpose |
| --- | --- | --- |
| University origin | `https://university.example` | Login, profile and attendance requests |
| Mobile mini-app origin | `https://m.platonus.kz` | `Origin` and `Referer` headers |

An origin is a scheme and host, without `/rest`, query parameters, credentials or an application path. The mini-app origin is not the address of the local Go service.

The repository's local HTTP wrapper is **a different API**. For example, local `/profile` accepts credentials, signs in to Platonus and returns a limited profile. The upstream `/rest/mobile/personInfo/ru` accepts the token of an existing university session. Do not send the worker's local bearer credential to the university. The root README documents the local wrapper contract.

All usernames, passwords, tokens, profiles and QR codes below are synthetic format examples, not working credentials.

## Common headers

The client adds these headers to upstream requests:

```http
Accept: application/json, text/plain, */*
Accept-Encoding: identity
Origin: https://m.platonus.kz
Referer: https://m.platonus.kz/
User-Agent: python-httpx/0.28.1
```

The user agent is retained for compatibility with the original Python client. It does not prove that a request came from a physical phone. The client does not conceal a shared server IP, invent device identities or introduce random delays between accounts.

Protected profile and QR operations send the **access token in the custom `token` header**:

```http
token: ACCESS_TOKEN_PLACEHOLDER
```

Refresh is different: it uses `Authorization: Bearer REFRESH_TOKEN_PLACEHOLDER`.

## Language

| `Language` | Query | Profile path suffix |
| --- | --- | --- |
| `1`, Russian | `lang=1` | `/ru` |
| `2`, Kazakh | `lang=2` | `/kz` |
| `3`, English | `lang=3` | `/en` |

The zero configuration value selects `1`. Login sends **both** `lang` and `language`; other authorized requests send `lang`. Token refresh does not append a language query.

## 1. Login

SDK method: `client.Login(ctx, username, password)`.

```http
POST /rest/api/mobile/authentication/login?lang=1&language=1 HTTP/1.1
Host: university.example
Content-Type: application/json
Origin: https://m.platonus.kz
Referer: https://m.platonus.kz/

{
  "login": "student-login",
  "iin": "",
  "icNumber": "student-login",
  "password": "student-password"
}
```

`login` and `icNumber` contain the same supplied username. `iin` is an empty string in the verified request. The client does not derive a national identifier or search for other accounts. Surrounding username whitespace is removed; the password is not trimmed.

A successful response must contain a nonempty `auth_token`. Example shape:

```json
{
  "auth_token": "ACCESS_TOKEN_PLACEHOLDER",
  "refresh_token": "REFRESH_TOKEN_PLACEHOLDER"
}
```

Tokens are not assumed to be JWTs, and no student data is extracted from them. A token must be a printable ASCII string without spaces, up to 8192 bytes. The literal strings `"null"` and `"undefined"` are also rejected. `refresh_token` may be absent, but an expired session cannot be renewed without it.

HTTP 401/403 or `login_status: "invalid"` becomes `invalid_credentials`. An otherwise successful response without a recognized `auth_token` becomes `api_changed`, not a successful login. Starting another login clears the client's previous tokens.

The SDK keeps tokens inside the client instance. The local HTTP wrapper does not expose university tokens to its caller.

## 2. Session refresh

SDK method: `client.Refresh(ctx)`. The normal authorized flow also refreshes automatically after an explicit HTTP 401.

```http
POST /rest/api/mobile/authentication/refresh HTTP/1.1
Host: university.example
Authorization: Bearer REFRESH_TOKEN_PLACEHOLDER
Content-Type: application/json
Origin: https://m.platonus.kz
Referer: https://m.platonus.kz/

{}
```

The bearer value here is the **refresh token**, not the access token. The response must provide a new `auth_token`. If it includes another `refresh_token`, that replaces the previous one; otherwise the previous refresh token is retained.

After a successful refresh, the original request is retried once with the new `token` header. Another 401 ends the session with `session_expired`. The client does not enter an unlimited password-login loop.

This differs from retrying a network failure: a 401 is an explicit authentication rejection. An uncertain attendance submission is not replayed through this mechanism.

## 3. The signed-in student's profile and name

SDK method: `client.GetProfile(ctx)`.

```http
GET /rest/mobile/personInfo/ru?lang=1 HTTP/1.1
Host: university.example
token: ACCESS_TOKEN_PLACEHOLDER
Origin: https://m.platonus.kz
Referer: https://m.platonus.kz/
```

Relevant response fields may look like this:

```json
{
  "name": "Омаров Тимур Серікұлы",
  "firstName": "Тимур",
  "lastName": "Омаров",
  "fullName": "Омаров Тимур Серікұлы",
  "patronymic": "Серікұлы",
  "studentID": 42,
  "personType": "student"
}
```

This is a fictional profile. The upstream response may contain additional data; the SDK does not forward the complete response.

| Upstream field | SDK field | Handling |
| --- | --- | --- |
| `name` | `AccountProfile.Name` | Required nonempty string, up to 256 Unicode characters |
| `firstName` | `FirstName` | Optional string, up to 200 characters |
| `lastName` | `LastName` | Optional string, up to 200 characters |
| `fullName` | `FullName` | Optional string, up to 512 characters |
| `patronymic` | `Patronymic` | Optional string, up to 200 characters |
| `studentID` | `StudentID` | Optional string; a nonnegative integer JSON number is converted to a string |
| `personType` | `PersonType` | Optional string, up to 64 characters |

Recognized text fields have repeated whitespace normalized. Structured first and last names are returned only when both are valid. If either is missing or invalid, both optional name fields remain empty. The SDK does not guess a surname from the word order in `name`.

String-valued `fullName` and `patronymic` were confirmed in the observed profile shape. The SDK returns them separately as `FullName` and `Patronymic` when each field is present and valid. The local `/profile` response exposes the optional `full_name` and `patronymic` fields. They are not guaranteed for every account or Platonus instance. `Name` still comes specifically from `name`: the client neither substitutes `fullName` nor assembles a name from separate components. These fields are read from the same profile response and require no additional requests.

This request retrieves the profile of the signed-in account. It is not an arbitrary-student lookup accepting a caller-supplied `studentID`.

## 4. QR format

SDK functions: `ParseQR(raw)` and `Fingerprint(qr)`. Both are local operations; they do not call Platonus.

Only this object shape is supported:

```json
{"a":"j","c":"example-attendance-code","l":0}
```

| Field | Meaning |
| --- | --- |
| `a` | Only the string `"j"`, journal attendance |
| `c` | The nonblank opaque code string, up to 1024 UTF-8 bytes |
| `l` | Integer JSON `0` or `1`; not a string, boolean or `1.0` |

Exactly these three keys are required. Extra or duplicate keys, invalid UTF-8, unpaired UTF-16 surrogate escapes, control characters inside `c` and oversized input are rejected. Raw QR input is limited to 4096 Unicode characters. A whitespace-only code is invalid; meaningful whitespace in an accepted code is preserved.

The parsed `AttendanceQR` contains canonical JSON in `Raw`, the unchanged code in `Code`, `Action: "journal"` and a boolean `LocationFlag`. Before submission, the SDK verifies that these fields agree. A caller cannot simply change `LocationFlag` while keeping a conflicting `Raw` value.

The fingerprint is:

```text
hex(SHA-256(UTF-8("journal") || 0x00 || UTF-8(c)))
```

It deliberately excludes `l`: changing a location flag should not turn the same attendance code into another operation in a caller's deduplication store. The SDK itself does not maintain a persistent history or deduplication table. An integrating application must store reservations and results when it needs that protection.

Reading a QR from a photograph is not a mobile API operation. This Go repository accepts decoded QR text; image decoding belongs in a separate component.

## 5. Whether location is required

SDK method: `client.LocationRequired(ctx, qr)`.

For `l=0`, the client returns `false` locally and does not send this GET. For `l=1`, it sends:

```http
GET /rest/mobile/qr-code/locationRequired/example-attendance-code?lang=1 HTTP/1.1
Host: university.example
token: ACCESS_TOKEN_PLACEHOLDER
Origin: https://m.platonus.kz
Referer: https://m.platonus.kz/
```

The code is escaped as one URL path segment. Characters such as `/`, `?`, `%`, `+`, `=`, `:`, `@`, `$`, `&` and special segments `.`/`..` must not change the request structure. Do not construct this path by concatenating an unescaped code.

The response field is at the root:

```json
{"locationRequired": false}
```

A missing, unrecognized or ambiguous value is treated as requiring location. Some safe-read failures also fail closed to `true`; an explicit 429 becomes `rate_limited`. When the result is `true`, `Submit` returns `needs_location` **before sending the attendance POST**.

The SDK does not fabricate coordinates. A client flag and a separate GET do not prove that the server permits bypassing location checks: its complete business rules cannot be inferred from this client implementation.

## 6. Attendance confirmation

SDK method: `client.Submit(ctx, qr)`.

Sequence: validate the QR → require an open session → check the location requirement → submit → classify the response.

```http
POST /rest/mobile/qr-code/journalAttendance?lang=1 HTTP/1.1
Host: university.example
token: ACCESS_TOKEN_PLACEHOLDER
Content-Type: text/plain
Origin: https://m.platonus.kz
Referer: https://m.platonus.kz/

example-attendance-code
```

The request body is **the exact `c` string only**. It is not the QR JSON object, a quoted JSON string, or a form such as `code=...`. The code is not trimmed or otherwise changed.

Example successful response:

```json
{"success":true,"scan_date":"2026-12-01 10:30:00"}
```

This becomes the following `AttendanceResult`:

```json
{
  "success": true,
  "message": "Platonus confirmed attendance.",
  "scanned_at": "2026-12-01T10:30:00",
  "discipline": null,
  "reason_code": null,
  "upstream_status": 200
}
```

Success requires a recognized `success` field in a valid 2xx response. HTTP 200/204 alone does not confirm attendance. Empty responses, unrecognized success types and malformed JSON become `submission_unknown`.

For protocol compatibility, the normalizer accepts booleans, integer `0`/`1`, and strings `"true"`/`"false"`/`"0"`/`"1"`, ignoring case and surrounding whitespace. Arbitrary strings, `null`, floating-point `1.0` and exponent notation `1e0` do not count as confirmation.

`scan_date` is normalized to an ISO-like string while preserving an existing offset. An absent offset is not invented. An unparseable date results in `scanned_at: null`, independently of the success flag. No discipline name is inferred from a timetable: `discipline` stays `null` because the verified response contract provides no reliable field for it.

For explicit rejections, known fields in the response and nested `error` object are classified into a limited set: `session_expired`, `already_recorded`, `qr_expired`, otherwise `attendance_rejected`. Recognized phrases cover Russian, Kazakh and English. This is classification of known responses, not a universal translation of every server message. Raw response bodies and personal details in them are not used as public messages.

## Retries and uncertain writes

| Situation | Behavior |
| --- | --- |
| Explicit 401 on an authorized request | One refresh, then one retry with the new access token |
| Transient failure of a safe GET | One retry with a 200 ms backoff is allowed |
| Location required | `needs_location`, no attendance POST |
| Disconnect, timeout, 5xx or redirect after a possible POST | `submission_unknown`, no automatic replay |
| Recognized Platonus rejection | A negative result or the corresponding safe error |

The 200 ms delay is a retry backoff for a safe read, not artificial staggering between students. An error's `Retryable` field is a hint, not an instruction to retry an action immediately. Do not wrap `Submit` in a generic “retry every request” loop. The HTTP wrapper separately prevents automatic replay of an uncertain write.

`submission_unknown` means the request may have reached Platonus, but the client has no confirmed outcome. Check the official journal first. Switching language, signing in again or using another process does not make replaying that POST safe.

## Transport and response limits

The client verifies TLS and hostnames, requires HTTPS origins, rejects redirects, does not maintain a cookie jar and does not inherit proxy settings. The university origin comes from application configuration, not an untrusted incoming request.

An upstream request has a 15-second limit. TCP/TLS establishment is limited to 5 seconds, response headers to 8 seconds. A caller's context may expire sooner. One client owns the session and connection of one account; use separate client instances for parallel accounts.

Response limits are 256 KiB for ordinary JSON, 2 MiB for a profile, and 8 KiB for attendance rejection diagnostics. Unsupported compression is rejected; the client requests `identity`. Automatic POST body replay is also disabled at the `net/http` layer.

The root README describes trusted CA selection for Windows and Unix in this standalone repository. It can differ from the fixed Linux bundle path in the original container worker; certificate verification remains enabled.

## Interpreting the research

The code records an observed protocol, not the server's internal implementation. Calling an API outside the official application is not by itself proof of a vulnerability. QR expiry, course membership, repeat checks and other restrictions may be enforced by the server or university-specific settings.

Repository tests establish request formatting and handling of synthetic responses. They do not guarantee that a particular QR is valid, that a student is entitled to a record, or that the server has not changed its API. A new university instance or a new operation requires separate agreed checks. Working credentials, tokens and historical QR codes are not included.
