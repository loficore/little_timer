# Little Timer

Little Timer is a cross-platform timer application built with Go, Gin, SQLite, and WebView. It supports countdown and stopwatch features. The frontend uses Preact, TypeScript, Vite, and Tailwind CSS.

## Features

- 🎯 **Cross-Platform**: Supports Linux and Windows, with an experimental Wails build path for Android
- ⚡ **Reliable Backend**: Built with Go, Gin, and SQLite
- 🖥️ **Desktop Runtime**: Optional WebView window or HTTP-only mode
- 🎨 **Modern UI**: Responsive interface based on Preact + Tailwind CSS
- 🔄 **Modular Architecture**: Clear separation between frontend and backend
- 📱 **Mobile First**: Touch-friendly with mobile device optimization
- ✅ **Tasks**: task tree, projects, tags, scheduling, estimates, dependencies (`blocked_by`), recurring tasks
- 🗂️ **Multiple Views**: list / board / calendar views with filtering and search
- 📥 **Import / Export**: Markdown checklists and JSON round-trip
- 📊 **Stats**: task completion and focus time grouped by task / project / day
- 🔌 **MCP**: headless HTTP server that external agents can drive via `/mcp` or the `little-timer mcp` stdio proxy

## Tasks & Projects

- Tasks support a self-referencing tree (subtasks), projects, tags, scheduling, estimates, manual scores, and `blocked_by` dependencies. Completing a blocked task returns 409 `task_blocked`; pass `force` to bypass.
- Recurring tasks use an RRULE subset (`FREQ=DAILY` / `WEEKLY;BYDAY=…` / `MONTHLY`, with `COUNT` / `UNTIL`) and spawn the next instance on completion.
- The tasks page offers list / board / calendar views with filters for status, project, tag, keyword, and dates.
- Markdown import accepts `- [ ]` checklists with indented subtasks and inline `#tag`, `@project:name`, `@due:YYYY-MM-DD`, `@est:minutes`; JSON export/import round-trips.
- Every mutation carries a `version` optimistic lock; cross-device edit conflicts return a strict 409 and prompt a refetch.

## Headless & MCP

On headless servers without a system key service, run the HTTP-only backend with a file-backed master key:

```bash
cd neo-src
CGO_ENABLED=1 go build -tags embed_ui -o bin/server ./cmd/server
./bin/server serve --http-only --port 8081 \
  --db-path ~/.config/little_timer/little_timer.db \
  --keystore file --key-file ~/.config/little_timer/keystore.key
```

Enable auth with `POST /api/auth/enable` (body `{"version":0}`) to obtain a token; `/api` and `/mcp` then require `Authorization: Bearer <token>`. A systemd user unit template lives at `deploy/little-timer.service`.

- Streamable HTTP: `http://127.0.0.1:8081/mcp` (shared Bearer token).
- stdio proxy: `./bin/server mcp --url http://127.0.0.1:8081 --token <token>` (or `LITTLE_TIMER_URL` / `LITTLE_TIMER_TOKEN`). It forwards MCP requests to `/mcp` and never opens the database directly.

### OpenCode

```jsonc
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "servers": {
      "little-timer": {
        "type": "remote",
        "url": "http://127.0.0.1:8081/mcp",
        "oauth": false,
        "headers": { "Authorization": "Bearer {env:LITTLE_TIMER_TOKEN}" }
      }
    }
  }
}
```

### AstrBot

Add a server under `Plugins → MCP`: use URL `http://127.0.0.1:8081/mcp` with Bearer Token auth, or a stdio command of `["/path/to/server", "mcp", "--url", "http://127.0.0.1:8081"]` with `LITTLE_TIMER_TOKEN` in the environment. AstrBot's stdio allowlist only permits interpreters by default; add the binary to `ASTRBOT_MCP_STDIO_ALLOWED_COMMANDS` or use Streamable HTTP.

## License

This project is licensed under the [Apache License 2.0](./LICENSE). Please use it in compliance with the license.

## Quick Start

### Desktop (Linux / WSL / Windows)

The default development workflow starts the frontend development server and Go HTTP backend together:

```bash
just go-dev
```

To run only the HTTP backend on Linux:

```bash
cd neo-src
go run ./cmd/server serve --http-only
```

Use `just go-dev-webview` when you need a desktop WebView window. Linux WebView mode uses the system WebKitGTK: `webkit2gtk-4.0` on EL8/EL9, `webkit2gtk-4.1` on Ubuntu 22.04+ / Debian 12+. Source builds link 4.0 by default; on 4.1-only machines set `WEBVIEW_TAGS=webview,webkit41` in `justfile.local`. Packages are split accordingly.

The Linux package's desktop entry (Little Timer in the application menu) starts the desktop form by default: the core stays in the tray and opens the `little-timer-ui` window. Closing the window leaves the app running in the tray; reopen the window, enter lightweight mode, or quit from the tray menu, or run `little-timer stop`. The entry's “Open in Browser” action uses the system browser against an HTTP-only server. On desktops without a tray host, the core keeps running and clicking the icon again brings the window back.

### Android

⚠️ **Current Status**: An experimental Wails-based Android build script is available, but it requires a local Android SDK, NDK, and Gradle setup. Android release support is not complete. Use `just apk` to build a debug APK, or `just apk-package` to run only the Gradle packaging step.

## Dependencies & Environment

- **Go**: Use Go **1.25.0**, as declared in `neo-src/go.mod`
- **Node.js + pnpm**: For frontend development and builds (frontend is under assets/)
- **System Libraries**: Desktop WebView mode on Linux requires GTK3 plus the distro's WebKitGTK (`webkit2gtk-4.0` on EL8/EL9, `webkit2gtk-4.1` on Ubuntu 22.04+ / Debian 12+). Builds link 4.0 by default; use `WEBVIEW_TAGS=webview,webkit41` for 4.1.

> If you only run the HTTP backend, existing frontend assets can be used directly. If you modify the UI, follow the “Frontend Development & Build” section below.

## Frontend Development & Build

Install dependencies in the frontend directory:

```bash
cd assets
pnpm install
```

Local development (HMR):

```bash
pnpm run dev
```

Production build (outputs to assets/dist):

```bash
pnpm run build
```

Lint:

```bash
pnpm run lint
```

## Scripted Build & Packaging

Build the Go backend (go-sqlite3 is cgo-only and needs a C compiler; the `justfile`
auto-detects gcc / clang / `zig cc`):

```bash
just go-build        # → neo-src/bin/server
just go-dev          # frontend dev server + Go backend, together
```

**Developing on Windows**: see [docs/windows-msys2-dev.md](docs/windows-msys2-dev.md) —
toolchain, cgo environment variables, and both run modes (HTTP-only and native WebView)
under msys2.

Packaging:

```bash
just package 1.0.0        # tar.gz (embed_ui, no webview dependency)
just package-linux 1.0.0  # rpm + deb
bash scripts/package-windows.sh 1.0.0   # Windows: NSIS installer + portable zip (needs NSIS)
```

## Configuration

Runtime configuration is now persisted in SQLite and no longer loaded from `settings.toml`.

- Main database: `little_timer.db` (default in the app working directory)
- Settings: stored in SQLite settings-related tables
- Presets and habits: stored in SQLite as well

You can read/update settings via API:

- `GET /api/settings`
- `POST /api/settings`

## Credential Security

WebDAV / S3 backup credentials are held by the **operating system's native key service**: Secret Service (D-Bus) on Linux, Android Keystore (StrongBox-backed when available) on Android, DPAPI (`CryptProtectData`, bound to the current Windows account, zero configuration) on Windows. There is no master password — the protection boundary is your **OS login account** on desktop, or the **device lock screen** on Android. We make **no hardware-backed promise** (no TPM attestation). Headless servers without a key service can store the master key in a 0600 file with `--keystore file --key-file <path>`.

Requirements and troubleshooting:

- Desktop environments (GNOME / KDE / Cinnamon) ship a key service; nothing to do.
- **sway / minimal installs** often do not. Run `gnome-keyring-daemon --daemonize --components=secrets`, or install KWallet / KeePassXC.
- If no key service is available at startup, the app **fails fast** with that command in the error message rather than starting with unusable credentials.
- **Windows (DPAPI)** needs no service or daemon — it works as soon as you are logged in. DPAPI blobs **cannot be used across accounts or machines**: after switching Windows accounts or moving the install to another machine the existing credentials are guaranteed unreadable (a platform property, not a defect). Use "Reset credentials" in Settings and re-enter your keys to recover.
- Tamper resistance: flipping any byte of the stored credential blob makes the app either reject it with an error or return content byte-identical to the original plaintext — **credential plaintext can never be silently altered**. Any flip inside the ciphertext/MAC tail (the last 16 bytes of the blob) is always rejected.

## Tooling

```bash
# Build and vet the Go backend
just go-build
just go-vet

# List available tasks
just --list
```

## FAQ

**Q: Why did the build fail?**  
A: Make sure Go 1.25.0, Node.js, and pnpm are installed. When embedding the frontend, run `pnpm run build` in `assets/` first.

**Q: Why is compilation so slow?**  
A: The first build downloads Go and frontend dependencies. Later builds use the local caches.

**Q: I want to know more technical details?**  
A: See the [neo-src/](./neo-src/) and [android/](./android/) directories.
