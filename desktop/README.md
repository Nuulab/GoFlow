# GoFlow Factory desktop

The desktop app for a GoFlow factory: a [Wails v2](https://wails.io) shell
around the console UI, by [Nuulab](https://nuulab.com).

- **Same UI.** The web view loads the console UI (`ui/`, built into
  `pkg/console/dist` and embedded by `pkg/console`) from the shell itself.
  There is no local network listener.
- **The web view never holds a token.** You connect once with the factory URL
  and an API token; the token goes to the OS keychain (macOS Keychain, Windows
  Credential Manager, Linux Secret Service, through
  [go-keyring](https://github.com/zalando/go-keyring)). Every `/api` call from
  the web view goes through the Go shell, which drops the web view's cookies
  and `Authorization`, adds the keychain token, and strips `Set-Cookie` from
  the answer. Server-sent events stream through the same proxy.
- **Native notifications for "needs you" items:** a `t3` review waiting for a
  person, a blocked mission, changes requested. The shell follows
  `/api/factory/v1/events` itself and notifies once per item.

This is a **separate Go module** (`github.com/nuulab/goflow/desktop`, with
`replace github.com/nuulab/goflow => ../`), so Wails and its dependencies
never enter the main GoFlow module.

## Prerequisites

| Platform | Needs |
| --- | --- |
| All | Go 1.26, Node 22 (to build the UI), the Wails CLI v2.17.1: `go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.1` |
| macOS | Xcode Command Line Tools (`xcode-select --install`) |
| Windows | The WebView2 runtime (preinstalled on Windows 11) |
| Linux | `libgtk-3-dev`, `libwebkit2gtk-4.1-dev` (build with `-tags webkit2_41`) and a Secret Service (GNOME Keyring or KWallet) |

Check them with `wails doctor`.

## Build

```bash
cd desktop
wails build                # builds ../ui (npm ci && npm run build), then the app
# macOS:   build/bin/GoFlow Factory.app
# Windows: build/bin/goflow-desktop.exe
```

`wails dev` runs it with live reload. Without the Wails CLI you can still
check the module: `go vet ./... && go test ./...` (the Go side of the shell,
`internal/shell`, needs no Wails at all).

## Use

1. Start a factory (`goflow-server`, or a project made with
   `goflow factory init`) and give it an API key (`GOFLOW_API_KEY`).
2. Open the app, enter the factory URL (`https://…`; plain `http` only for
   `localhost`) and the key. The app checks it against
   `/api/factory/v1/stats` before storing it.
3. The console opens. Disconnecting (`POST /desktop/api/disconnect`, or
   removing the `goflow-desktop` entry from the keychain) forgets the token.

## Not yet

Sign-in with OAuth 2.1 and PKCE on a loopback redirect, with a refresh token
in the keychain, is not built yet; this shell takes an API token or a
personal access token. Deep links and
signed installers are left to your release pipeline.
