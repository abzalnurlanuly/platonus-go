# Platonus Go

[Русский](README.md) · [Mobile protocol](docs/mobile-api.en.md) · [HTTP API](docs/http-api.en.md)

A standalone Go client for the Platonus mobile API, with image QR decoding and a ready-to-run authenticated HTTP service. Import the SDK into another Go application or run the executable and call it over HTTP.

The mobile request format was reconstructed through reverse engineering. Verified paths, headers, payloads and response rules are recorded here and covered by tests. This is an unofficial interface, not a vendor stability promise. Different instances may behave differently or change without notice.

## Included

- Pure-Go QR decoding from PNG, JPEG and static WebP.
- Strict QR parsing, canonical text and fingerprints.
- Username/password login, student profiles and token refresh.
- Display name, optional full name and patronymic, optional first/last name and student metadata.
- Location-requirement lookup and attendance submission when the known protocol is sufficient.
- An SDK, an HTTP wrapper, and complete single-account, parallel-account and image examples.

There is no university-specific configuration. Set `PLATONUS_ORIGIN` to the actual HTTPS origin of your instance. `https://university.example` is a placeholder, not a working server. `PLATONUS_MINIAPP_ORIGIN` supplies the `Origin` and `Referer` headers; the investigated mobile flow uses `https://m.platonus.kz`.

## Location support

The implemented `locationRequired` lookup determines whether coordinates are required. No verified coordinate-submission contract is available in this project, so coordinates are not sent and location spoofing is not presented as a working feature.

Required or unknown location stops the SDK with `needs_location`, without an attendance POST. An unverified payload or test mock is not advertised as upstream support.

## Build

Use **Go 1.26 or newer** and trusted system CAs. GoLand can open the module. The pure-Go QR dependencies are `gozxing` and `golang.org/x/image`, pinned in `go.mod` and `go.sum`. No CGO or Python runtime is required.

```powershell
go mod download
go test ./...
New-Item -ItemType Directory -Force .\bin | Out-Null
go build -trimpath -o .\bin\platonus-worker.exe .\cmd\platonus-worker
```

Linux:

```sh
go mod download
go test ./...
mkdir -p bin
go build -trimpath -o ./bin/platonus-worker ./cmd/platonus-worker
```

Minimal Linux images need a trusted CA bundle, such as the `ca-certificates` package, or an explicitly selected trusted `CAFile`. TLS verification cannot be disabled through this API.

## Start on Windows

Replace the example origin before running account operations. The token is generated locally in the current terminal:

```powershell
$Bytes = New-Object byte[] 32
$Rng = [Security.Cryptography.RandomNumberGenerator]::Create()
$Rng.GetBytes($Bytes)
$Rng.Dispose()
$env:PLATONUS_WORKER_TOKEN = [Convert]::ToBase64String($Bytes).TrimEnd('=').Replace('+','-').Replace('/','_')
$env:PLATONUS_ORIGIN = 'https://university.example'
$env:PLATONUS_MINIAPP_ORIGIN = 'https://m.platonus.kz'
$env:PLATONUS_LANGUAGE = '1'
$env:PLATONUS_CONCURRENCY = '4'
$env:PLATONUS_LISTEN_ADDR = '127.0.0.1:8090'
$Worker = Start-Process -FilePath '.\bin\platonus-worker.exe' -NoNewWindow -PassThru
```

The executable reads environment variables; `.env.example` is not automatically loaded. Its service Bearer credential is separate from university access tokens. It binds to loopback by default and is intended for trusted local networking or a separately protected gateway. Do not commit real credentials or QR codes.

## Local HTTP routes

| Method/path | Operation |
| --- | --- |
| `GET /health` | Process health |
| `POST /status` | Local readiness and concurrency limit |
| `POST /decode` | Decode PNG/JPEG/static WebP image bytes |
| `POST /qr/parse` | Parse a decoded QR JSON string |
| `POST /login` | Validate account credentials |
| `POST /profile` | Retrieve the signed-in student's profile |
| `POST /location-required` | Inspect the location requirement |
| `POST /submit` | Submit attendance |

All POST requests require the configured Bearer token. Normal operations use JSON bodies up to 16 KiB. `/decode` accepts **raw image bytes**, up to 8 MiB, using `image/png`, `image/jpeg`, `image/webp` or `application/octet-stream`. Do not send multipart or base64.

These are local wrapper routes, not university endpoints. See the [HTTP reference](docs/http-api.en.md), [OpenAPI](docs/openapi.json) and the separate [mobile protocol reference](docs/mobile-api.en.md).

`/health` and `/status` do not prove university availability. Image/text parsing is local. `/login` validates credentials but does not return tokens or create a reusable HTTP session. Each account operation creates its own SDK client and signs in again.

## Image to attendance result

1. Send the picture to `/decode`.
2. Check `ok` and read the returned `qr.raw` string.
3. Send that string with username/password to `/submit`.
4. Check `ok`, then `result.success`; HTTP 200 alone is not confirmation.

```powershell
$Headers = @{ Authorization = "Bearer $env:PLATONUS_WORKER_TOKEN" }
$Decoded = Invoke-RestMethod -Uri 'http://127.0.0.1:8090/decode' -Method Post -Headers $Headers -ContentType 'image/jpeg' -InFile '.\.private\qr.jpg'
$Decoded
```

Decoding reads QR text; it does not decrypt the opaque `c` value, recover tokens, sign in, check QR expiration or send attendance. Blurred, cropped, obstructed or very small QR images may return `no_qr_found`; successful decoding of every photo is not guaranteed. Distinct recognized supported codes produce `ambiguous_qr`. Identical copies are merged; conflicting location flags for the same code select the stricter requirement. Detection is best-effort, not a guarantee that every code in an image was found.

Image headers and dimensions are checked before full decoding. Limits are 8192 pixels per side, 16 million pixels and 8 MiB compressed input. Animated images are unsupported. The HTTP executable reserves all slots for decoding and runs a separate Go child with a ten-second hard deadline, then kills/reaps overdue work. It makes no university request.

## Embed the SDK

The initial module path is `github.com/abzalnurlanuly/platonus-go`. Replace it and imports with your repository address; the publication script does this for you.

Main entry points: `NewClient`, `Login`, `GetProfile`, `Refresh`, `LocationRequired`, `Submit`, `Close`, `ParseQR`, `Fingerprint`, `DecodeImage` and `DecodeStrictJSON`.

```go
client, err := platonus.NewClient(platonus.ClientConfig{
    Origin: "https://university.example",
    MiniappOrigin: "https://m.platonus.kz",
    Language: 1,
})
if err != nil { return err }
defer client.Close()
if err = client.Login(ctx, username, password); err != nil { return err }
profile, err := client.GetProfile(ctx)
if err != nil { return err }
fmt.Println(profile.Name)
```

Import `platonus "github.com/abzalnurlanuly/platonus-go"`. Supply the context, real origin and credentials from your application. `DecodeImage(ctx, imageBytes)` returns a decoded QR that can be used with `Submit`. SDK image cancellation is cooperative between stages; the hard process deadline belongs to the executable service.

Runnable programs are in `examples/profile`, `examples/attendance`, `examples/parallel` and `examples/decode`. Use a separate client per account. Methods on a single client are serialized. Account goroutines share one process; they do not provide OS isolation or conceal shared IP/request timing.

## Sessions and uncertain writes

`Refresh(ctx)` renews a live SDK session. An explicit upstream 401 permits one refresh and one retry. There is no HTTP `/refresh`: the wrapper stores no account session between requests. `Close()` clears the local client, not an upstream logout endpoint.

The upstream attendance body is the exact `c` value, not the full QR JSON. `discipline` remains null rather than being guessed. Optional `full_name` is taken from upstream `fullName`; it is not assembled from word order.

A lost connection after a possible write, timeout or unrecognized reply can be `submission_unknown`. Never automatically retry it: the server may already have recorded attendance. The HTTP wrapper returns `retryable:false` for every `/submit` error. There is no durable QR history or deduplication database; callers must prevent unintended repeated actions.

## Configuration and resource limits

| Variable | Meaning |
| --- | --- |
| `PLATONUS_ORIGIN` | Required HTTPS origin of your instance |
| `PLATONUS_MINIAPP_ORIGIN` | Required mini-app HTTPS origin |
| `PLATONUS_WORKER_TOKEN` | Required 32–256-character URL-safe service token |
| `PLATONUS_LISTEN_ADDR` | Default `127.0.0.1:8090` |
| `PLATONUS_CONCURRENCY` | 1–28; default 4 |
| `PLATONUS_LANGUAGE` | 1=`ru`, 2=`kz`, 3=`en`; default 1 |
| `PLATONUS_CA_FILE` | Optional absolute PEM CA-bundle path |

Start with 4 concurrent operations on a small server. Up to 28 are supported, but CPU, network and upstream latency still determine performance. There are no deliberate account delays. A transient safe-read failure can cause one retry after 200 ms.

Profiles reserve all slots to bound large replies. Normal upstream replies are capped at 256 KiB; profiles at 2 MiB. Account operation context: 30 seconds; request read: 15 seconds; response write: 50 seconds. The decoder child's Go memory limit is a soft runtime setting, not an OS memory quota; use a supervisor for additional process quotas.

TLS remains verified. Redirects and environment HTTP proxies are disabled. Windows/macOS use native system roots; Unix reads known CA bundles without `SSL_CERT_FILE`/`SSL_CERT_DIR` overrides. An explicit `CAFile` intentionally selects a trust store without hidden fallback.

## Contents and validation

SDK sources are at the module root. `internal/httpapi` implements the wrapper; `cmd/platonus-worker` is the executable and decode child. `examples`, `docs` and synthetic `testdata` are included. [VALIDATION.md](VALIDATION.md) records checks actually performed and their limits.

Grades, timetables, payments and administrative operations are not implemented because their contracts were not established. No real accounts, QR history, databases, secrets, sessions, binaries or production deployment configuration are included.

## Publish a private repository from PowerShell

Install Git, Go and GitHub CLI. Extract into a new `C:\Repositories\platonus-go` directory. Configure your Git author name/email if necessary.

```powershell
Set-Location C:\Repositories\platonus-go
gh auth login --hostname github.com --git-protocol https --web
Unblock-File .\scripts\new-github-repo.ps1
.\scripts\new-github-repo.ps1 -Repository platonus-go
```

The script sets your module path/imports, tests the code, initializes Git, commits, creates a private repository, adds `origin` and pushes. It requires a fresh directory without `.git`. If local scripts are blocked, use the [manual PowerShell commands](docs/git-powershell.en.md); no policy change is needed. Commit `go.sum` together with `go.mod`.
