# zapretctl — a Go wrapper for zapret-discord-youtube

[Русский](README.md)

The wrapper does not replace the engine: `winws.exe` and the WinDivert driver
stay in `bin\`. The Go code replaces `general*.bat`, the `service.bat` menu and
the tests from `utils\test zapret.ps1`.

The window has a language switch (Russian / English; the default is the Windows
interface language). The CLI output and the saved diagnostics report are in
Russian.

## Quick start

1. Download `zapretctl-<version>-windows-amd64.zip` from the
   [zapretctl releases](https://github.com/WildeSR98/zapretctl/releases) and
   unpack `zapretctl.exe` and `zapretctl-gui.exe` into any folder.
2. Run `zapretctl-gui.exe`. There is no distribution next to it, so the window
   offers the first-run setup: it downloads the latest
   [Flowseal](https://github.com/Flowseal/zapret-discord-youtube/releases)
   release itself (SHA-256 is verified against the release digest), unpacks it
   into `C:\ProgramData\zapretctl\zapret` (you can choose your own empty
   folder), moves the zapretctl files to `C:\ProgramData\zapretctl` and creates
   a Start menu shortcut. The window then restarts.
3. On the **Home** tab there is the “Where to start” card. “Run without
   service”: the bypass works while the engine is running. “Install service”:
   the bypass starts together with Windows and runs permanently, the window
   serves as a control panel. “Run tests”: for when you do not know which
   strategy works with your provider (after the tests — “Apply best”).

If the distribution is already unpacked, or you need a portable setup, put
`zapretctl.exe` and `zapretctl-gui.exe` into the distribution root next to
`general.bat`: then nothing is downloaded or moved. From the console the
first-run setup is done by `zapretctl setup [FOLDER]`.

Take zapretctl only from the releases of this repository and verify the
checksums against `SHA256SUMS.txt` from the archive.

## It does not work

- **The window shows “First run” although the distribution is already
  unpacked.** zapretctl looks for the distribution next to the exe: put
  `zapretctl.exe` and `zapretctl-gui.exe` into its root, next to
  `general.bat`, and start again. During the first-run setup you can also
  choose your own folder, but it must be empty — setup never touches an
  existing installation.
- **After the first-run setup the zapretctl files “disappeared” from the
  Downloads folder.** They were moved to `C:\ProgramData\zapretctl`, the
  shortcut to the Start menu. The distribution folder is written to the
  `zapretctl.root` file next to the exe.
- **SmartScreen or an antivirus complains about the files.** The WinDivert
  driver intercepts traffic, and some security software considers this
  suspicious. In SmartScreen: “More info” → “Run anyway”. In the antivirus:
  add the distribution folder to exclusions. Take the files only from the
  official releases; archives from other places can be anything.
- **The window does not open: “Failed to start WebView2”.** Microsoft Edge
  WebView2 Runtime is required — on Windows 11 and on an updated Windows 10 it
  is usually already there; otherwise install the Evergreen Standalone
  Installer from the [Microsoft page](https://developer.microsoft.com/microsoft-edge/webview2/).
- **Windows 10 older than 1809.** Not supported: the window needs WebView2,
  and the engine log needs a pseudo console (`CreatePseudoConsole` appeared in
  1809), so `run` fails on such a system.
- **What to attach to a problem report:** the output of `zapretctl version`
  and `zapretctl status`, the latest log from the Home tab and the report from
  the Diagnostics tab.
- **The zapret service does not start after the files were moved.** The
  service runs `zapretctl.exe`: it must stay at the same path it had at
  installation. After moving the distribution, run `zapretctl install NAME`
  again.

## Running

| File | What it is |
|---|---|
| `zapretctl-gui.exe` | **graphical application** (WebView2 window, no TCP ports). Double-click. |
| `zapretctl.exe` | console CLI; without arguments it opens the terminal menu (`menu`). |

The GUI checks whether it is already running (single-instance mutex). If the
window runs without administrator rights, there is the “Run as administrator”
button in the lower left corner, and an attempt to perform a privileged action
offers a restart through UAC. WebView2 data is stored in `utils\webview2`
(fallbacks: `%LOCALAPPDATA%\zapretctl\webview2`, `%APPDATA%`, `%TEMP%`).

You need Go 1.26+ (tested on Go 1.26.1, Windows amd64) and Microsoft Edge
WebView2 Runtime (already installed on Windows 11; tested on 159.0.4402.72).

```powershell
cd zapretctl
go build -o zapretctl.exe .\cmd\zapretctl
go build -tags gui -ldflags "-H=windowsgui -s -w" -o zapretctl-gui.exe .\cmd\zapretctl
```

The `gui` tag makes the GUI build open the window when started without
arguments; the console build still shows the terminal menu.

Such a build has no icon and no version in the file properties — they are
added by `go-winres` (`cmd/zapretctl/winres/`). To build as in the release,
run in `cmd\zapretctl` before building:

```powershell
go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64 --product-version 0.3.1 --file-version 0.3.1.0
```

The zapretctl version lives in `cmd/zapretctl/version.go` (`appVersion`); it
is shown by `zapretctl version` and by the status line of the GUI.

The zapret root is looked up in this order: `--root`, then `ZAPRET_ROOT`, then
the `zapretctl.root` file next to the exe (written by the `setup` first-run
setup), then the current directory, the exe directory and its parent. A
directory is considered the root when it has `bin\winws.exe`. If you put the
exe into the zapret root next to `general.bat`, the `--root` flag is not
needed.

## Graphical interface

- **Home** — the status of the zapret service, WinDivert, the winws.exe
  process, rights; the “Where to start” card (while the service is not
  installed and the engine is not running); strategy selection, “Run” /
  “Stop”, installing/removing the service, “Start service” and the strategy of
  the installed service (an installed service can be reinstalled with the
  selected strategy); Game Filter switches (with TCP/UDP port ranges), IPSet
  Filter, the auto-update check; YouTube WS mode (in the 2.x build).
- **Strategies** — strategies from `general*.bat` with a short description
  (multisplit / fake / fake TLS / fake QUIC / seqovl), search and a preview of
  the real `winws.exe` arguments; “Packet templates (Active Fakes)” — which
  `*.bin` template from `bin` is substituted for Discord UDP and for Game
  Filter UDP, and its replacement.
- **Tests** — Standard or DPI checkers, strategy selection, pause/timeout/
  workers, progress with cancellation, live log, result table, “Apply best”,
  report history in `utils\test results`.
- **Sites** — checking a list of addresses: if a site fails to load, its domain
  is added to `lists\list-general-user.txt`, and its IPs to
  `lists\ipset-all.txt` and `lists\ipset-auto-user.txt`. There is an “add”
  switch and a timeout; the results are shown as a table with the reason and
  the added IPs.
- **Updates and hosts** — version check, downloading the zip archive of the
  latest release, updating the ipset, the “Update all lists” button (ipset +
  hostlist and exclusions from the repository), checking and updating the hosts
  block between the markers (with a backup), release links; the “zapretctl
  itself” panel — its own version, updating to the latest release and returning
  the previous version.
- **Diagnostics** — read-only checks: BFE, system proxy, TCP timestamps,
  Adguard, Killer, Intel Connectivity Network, Check Point, SmartByte, Cyrillic
  in the path, OneDrive, VPN services, the WinDivert driver, Secure DNS, hosts
  and YouTube, a hung WinDivert, competing bypass tools
  (GoodbyeDPI/discordfix_zapret/winws1/winws2); the last engine log —
  known winws messages are turned into hints (engine files missing, access
  denied, `general*.bat` and the engine from different versions, etc.).
- After the distribution is updated, the Home tab shows the card
  “Distribution updated”: the previous strategy may have stopped working —
  “Run tests” or “Don't remind me again”. It disappears after the first run
  of the tests.
- At the bottom — the background task panel: progress bar, cancel, log, “Hide”.
- All long operations (tests, updates, service installation) run in
  goroutines; the UI polls their state, so the window does not hang.
- The auxiliary `sc.exe`, `tasklist.exe`, `ping.exe`, `taskkill.exe` are
  started with `HideWindow` and `CREATE_NO_WINDOW` (package
  `internal/winproc`). Without this, a GUI process without a console would
  open a new flashing console window at every status poll (every 3 seconds).

The window talks to Go through one bound call `zret(method, payloadJSON)`
returning JSON. The page is loaded through `NavigateToString`, **no HTTP server
and no TCP port are created**. The GUI has nothing to do with a proxy on
`127.0.0.1` (for example TgWsProxy on 1080). Links from the interface open only
on `github.com`; changing hosts and starting winws.exe happen only by an
explicit user action.

Only the zapretctl page itself can run a script in the window. It carries a
CSP with a one-time nonce — Go issues it to every `<script>` when assembling
the page, so a foreign text (a strategy name, a log line), even if it gets
into the markup, does not become a script. The bridge accepts calls only from
the document loaded by zapretctl itself, and leaving the window for another
address (a link, a file dropped into the window) is cancelled.

## CLI commands

| Command | What it does |
|---|---|
| `list` | strategies from `general*.bat`, filter modes |
| `dump NAME` | expanded `winws.exe` arguments |
| `run NAME` | start `winws.exe` (checks that it is not running yet; with a running service it asks whether to stop it; writes a log to `utils\logs`) |
| `start` | start the installed zapret service if it is stopped (admin required) |
| `stop` | stop the zapret service (if running) and all `winws.exe` |
| `status` | the `zapret`, `WinDivert` services and the `winws.exe` process |
| `version` | zapretctl version |
| `install NAME` / `uninstall` | the `zapret` service through `zapretctl svchost` (with an engine log; admin required) |
| `game-filter [-tcp RANGE] [-udp RANGE] [off\|all\|tcp\|udp]` | show/change Game Filter and its port ranges (for example `1024-1934,1936-65535`; 2.x only) |
| `ipset-filter [loaded\|none\|any\|cycle]` | show/switch IPSet Filter |
| `youtube-ws [disabled\|ws-fake\|ws-disorder\|ws-disorder2]` | show/switch the YouTube WS mode (2.x only) |
| `fakes [discord\|game NAME]` | `*.bin` templates from `bin`: the list and the active ones; with `discord`/`game` — make the template NAME (name or number) active |
| `auto-update-check [on\|off\|toggle]` | auto-check of updates at `run` |
| `update-ipset` | download and merge `lists\ipset-all.txt` (user entries are preserved) |
| `update-lists` | update the ipset and the repository `list-general.txt`, `list-google.txt`, `list-exclude.txt`, `ipset-exclude.txt` by merging (all or nothing: files change only if all of them were downloaded) |
| `check-site [-timeout 10s] [-no-add] URL...` | check sites; if one fails to load — add the domain/IP to the lists (`-no-add` — check only) |
| `update-hosts [-apply]` | check hosts; `-apply` — merge the block between the zapretctl markers, keeping other entries (backup `hosts.zapretctl.bak`) |
| `check-updates [-open]` | `LOCAL_VERSION` from `service.bat` against `.service/version.txt` |
| `download-update` | download the zip of the latest release to `utils\updates\` + `.sha256` (without installing) |
| `auto-update` | automatically download, verify and install the new version (backup + restart + rollback) |
| `rollback-update` | roll back the last auto-update |
| `self-update` | update zapretctl itself to the latest release on GitHub |
| `self-rollback` | return the previous zapretctl version from the backup |
| `test [-all] [-dpi] [-init 5s] [-timeout 5s] [-workers 8] [-host HOST] [NAME...]` | strategy tests |
| `diagnose` | non-destructive diagnostics |
| `clear-discord-cache` | close the running Discord and clear Cache / Code Cache / GPUCache of all its channels |
| `remove-windivert` | stop and remove the WinDivert service if `winws.exe` is not running (admin required) |
| `remove-conflicts` | remove competing bypass tools: GoodbyDPI, discordfix_zapret, winws1/winws2 (admin required) |
| `enable-timestamps` | enable TCP timestamps (admin required) |
| `gui` | open the WebView2 window from the console build |
| `autostart [on\|off]` | starting the zapretctl window at sign-in to Windows: without an argument — show, `on`/`off` — turn on/off (the Run key of the current user, no administrator needed) |
| `setup [FOLDER]` | first-run setup: download the latest distribution release into FOLDER (by default `%ProgramData%\zapretctl\zapret`), move the zapretctl files to `%ProgramData%\zapretctl`, create a Start menu shortcut |
| `menu` | terminal menu |
| `help` | help |

`run` (except a start without rights, which only warns), `install`, `start`,
`stop` of the service, `test`, `update-hosts -apply` require administrator
rights. `install`/`uninstall`/`test` check Elevated.

### Strategies

The only source of truth is the existing `general*.bat`: the parser joins line
continuations through `^`, cuts out the command line after `winws.exe`, removes
quotes and replaces variables with placeholders. Other `*.bat` in the root
without a `winws.exe` start line (for example, `service.bat`) are skipped with
a warning; it is an error only if no strategies are left at all.

Variables are replaced like this:

| In .bat | In the template | At start |
|---|---|---|
| `%BIN%` | `{BIN}` | `<root>\bin\` |
| `%LISTS%` | `{LISTS}` | `<root>\lists\` |
| `%GameFilterTCP%` | `{GAME_TCP}` | the range from `utils\game_filter.enabled` |
| `%GameFilterUDP%` | `{GAME_UDP}` | the range from `utils\game_filter.enabled` |

Game Filter: `all` → both ranges `1024-65535`, `tcp`/`udp` → only the
corresponding one, no file → both `12` (as in `service.bat`). The port ranges
can be your own (`zapretctl game-filter -tcp 1024-1934,1936-65535 -udp
1024-2000` or the fields on the Home tab) — they are preserved when the mode
changes; an incorrect value in the file is replaced with the standard one.
After changing the mode or the ranges zapret must be restarted.

In the 2.x build the strategies also receive `%YoutubeWSOptions%` and
`%YoutubeWSProfile%` from `utils\youtube_ws.enabled` (`zapretctl youtube-ws`);
without the file — `ws-disorder`, as in `service.bat`.

Strategies with `fake` substitute the templates `bin\ACTIVE_DISCORD_UDP.bin`
and `bin\ACTIVE_GAME_UDP.bin`. `zapretctl fakes` shows which of the `*.bin`
templates matches them by SHA-256, and `zapretctl fakes discord|game NAME` (or
the panel on the Strategies tab) replaces the active template.

In 2.x `general*.bat` the groups of arguments inside a `^` continuation are
separated by empty lines — the parser skips them, like `cmd.exe` does.

### Filters, updates, hosts

- **IPSet Filter** — the state by `lists\ipset-all.txt`: empty → `any`, has
  `203.0.113.113/32` → `none`, otherwise `loaded`. Switching is cyclic
  `loaded → none → any → loaded`; in `none` the list is kept in
  `ipset-all.txt.backup`. If there is no backup, the transition `any → loaded`
  returns an error with a hint.
- **Auto-update check** — the presence of `utils\check_updates.enabled`. At
  `run` a soft version check is performed (a network error does not prevent
  the start).
- **update-ipset** — the same URL as in `:ipset_update`; an empty response is
  rejected. The list is not replaced but merged (see “Merging lists”).
- **update-lists** — `update-ipset` + `list-general.txt`, `list-google.txt`,
  `list-exclude.txt`, `ipset-exclude.txt` from the main branch (user
  `*-user.txt` files are not touched). First all files are downloaded and
  checked: if at least one failed to download or is empty — no local file is
  changed. Then each one is merged; for each file the log shows how many
  entries were added, removed upstream and how many user entries were kept.
- **Merging lists** — three-way: it remembers the previous upstream version
  (`utils\lists-base\`) and tells user entries from upstream entries. Manually
  added and auto-added IPs are kept; entries removed upstream go away; new
  ones are appended. Without a base (the first update) you get a union — what
  upstream removed before that moment stays. The previous file is saved in
  `utils\backups\lists\<time>\` before the change; unchanged files are not
  rewritten.
- **check-updates / auto-update** — the version is read from `service.bat`;
  the archive is downloaded through the GitHub API (only the
  `zapret-discord-youtube-*.zip` assets) and verified against the `digest`
  (SHA-256) from the GitHub API; without a `digest` the archive is not
  accepted. `auto-update` installs the update: stops the running zapret (the
  service or a manual `winws.exe`), saves a backup of the files to be replaced
  in `utils\backups\auto-update-<version>-<time>\`, unpacks the archive
  skipping user files (`lists\*-user.txt`, `auto-sites.json`,
  `ipset-auto-user.txt`, `lists\ipset-all.txt*`, settings,
  `utils\game_filter.enabled`, `utils\check_updates.enabled`, the hosts file,
  logs, updates, backups, webview2), restores the auto-IPs and starts zapret
  again. If a service was installed — it is recreated with the new engine and
  strategy arguments (the service command line is stored in the SCM and does
  not update by itself): a service that was running is started again, a
  stopped one stays stopped; if a manual winws was running — it is restored
  from the WMI snapshot. Stopping a running zapret requires administrator
  rights; if nothing is running — the update goes without UAC.
  `rollback-update` returns the files from the manifest of the last update,
  removes the new files it added (for example `lua\`) together with the
  directories that became empty, returns `game_filter.enabled` to the format of
  the restored version and likewise recreates the service. `download-update`
  is the manual download-only mode. Unchanged files are not rewritten (the
  loaded `WinDivert64.sys` driver cannot be replaced). If a failure happens in
  the middle of the update the manifest is still saved — `rollback-update`
  will return the files already replaced.
- **self-update / self-rollback** — updating zapretctl itself: the GitHub API
  of the latest release of this repository, the
  `zapretctl-X.Y.Z-windows-amd64.zip` archive is verified against the
  `digest` (without it the archive is rejected), the downloaded
  `zapretctl.exe` is started with `version` and must name the tag version. A
  running exe cannot be overwritten, but it can be renamed: the running copies
  stay under the names `*.old.exe` and are removed when they stop executing.
  The service and the engine are not restarted — for them the new version
  takes effect at the next start. The previous version is kept in
  `utils\backups\zapretctl`; `self-rollback` returns it (and itself becomes the
  backup). The GUI checks the releases at start and every 6 hours: having
  found a new version and waited for the end of a background task, it updates
  the files and restarts (the Updates and hosts tab has update and rollback
  buttons).
- **update-hosts** — downloads `.service/hosts` and computes what would
  change: the block between the zapretctl markers is merged with the new
  version the same way as the lists (manually added entries stay, entries
  removed upstream go away; entries already present in `hosts` outside the
  block are not added again). If there are no changes — `hosts` is fine;
  otherwise the downloaded block is saved to `utils\hosts.update.txt` and the
  merge result is shown. With `-apply` (or a confirmation in the GUI) and
  administrator rights the block is placed into `hosts` between the markers
  `zapret-discord-youtube hosts (added by zapretctl)`; the previous file is
  saved as `hosts.zapretctl.bak`. In the GUI a confirmation is shown before
  writing.

### zapret 2.x support

After an auto-update to 2.0.0 the launcher switches to the new engine by
itself: `Layout.IsV2()` detects `bin\winws2.exe`, `WinwsPath()` selects it
instead of `winws.exe`, the `general*.bat` parser understands `winws2.exe` and
the `%LUA%`, `%YoutubeWSOptions%`, `%YoutubeWSProfile%` variables (the values
of the last two are built from `utils\youtube_ws.enabled` by the 2.x modes:
`ws-fake`, `ws-disorder`, `ws-disorder2`, `disabled`). A `game_filter.enabled`
of the old format (`all`) is automatically converted to `mode=all`, as the 2.x
service.bat expects. `winws.Running/StopAll` and the WMI snapshot work with
both processes (`winws.exe`, `winws2.exe`). In a test copy of 2.0.0 all 24
strategies were parsed, and

```powershell
.\zapretctl.exe --root .. dump general
```

substituted Lua-init/YouTube WS without leftover placeholders.

### Auto-adding a site to the lists

Module `internal/sitelist` (CLI `check-site`, the Sites tab of the GUI):

1. Normalizes the input: accepts `https://Example.com/path`,
   `example.com:8443`, `sub.example.com`, an IP literal and IDN (Unicode →
   punycode).
2. Makes a direct HTTPS-GET (without the system proxy). Any HTTP response
   means the site is available — the lists are not changed.
3. If the site fails to load and adding is enabled:
   - the domain is appended to `lists\list-general-user.txt` (if it is not yet
     in `list-general.txt`, `list-general-user.txt` or `list-google.txt`); the
     paired `www.`/apex variant is added together with it (for example
     `example.com` ↔ `www.example.com`);
   - the IP addresses from DNS (A/AAAA) are appended to `lists\ipset-all.txt`
     (if they are not yet covered by an existing CIDR) and saved to
     `lists\ipset-auto-user.txt`;
   - domains from `list-exclude*.txt` and IPs from `ipset-exclude*.txt` are not
     added;
   - existing lines and comments are preserved, no duplicates are created, the
     write is atomic (temporary file + rename);
   - if the domain is already in the hostlist — the IPs are not added, the
     message says directly that the reason is probably the strategy; private,
     loopback, multicast and link-local IPs are dropped.
4. After adding, zapret must be restarted. In the GUI the “Fix access to a
   site” button does it itself: check → add → restart (service / running winws
   / selected strategy) → check again. If the site still does not open after
   the restart — a hint to run the tests. Every auto-add is written to
   `lists\auto-sites.json`; the Sites tab of the GUI has a log and a “Delete”
   button (removes the added domains and IPs). The “Check targets.txt targets”
   button runs all URLs from targets.txt.
5. `ipset-auto-user.txt` survives `update-ipset`/`update-lists`: when merging,
   the added IPs count as user entries and stay in `ipset-all.txt`.

Checking the module:

```powershell
go test ./internal/sitelist ./internal/update ./internal/winproc -v
.\zapretctl.exe --root .. check-site -no-add -timeout 8s https://example.com
.\zapretctl.exe --root .. check-site -timeout 8s https://www.youtube.com
```

The Sites tab of the GUI gives the same: the address field, the add checkbox,
the timeout, the “loads / added / excluded / does not load” table and what
exactly was changed. The module is covered by unit tests with substituted
Probe and LookupIP (no network) and was also checked manually in an isolated
copy of the directory.

### Tests

`test` is a port of `test zapret.ps1`. Before the start the list of running
`winws.exe` (PID, path, command line) is saved through WMI (`Win32_Process`).
For each strategy: `taskkill winws.exe`, start, the `-init` pause, checks,
stop. At the end (through `defer`, also on an error or cancellation) the
previously running instances are started again; duplicates are skipped. An
instance started by zapretctl from a strategy starts with the current strategy
arguments and with a log (the `loghost` process receives the strategy name,
the snapshot finds it by the parent PID), any other one — with its previous
command line. If the `zapret` service is installed and running, it is stopped
for the duration of the tests (the bypass is paused — the CLI and the GUI warn
about this) and started again at the end; a stopped service stays stopped.
Cancelling from the GUI interrupts the wait and the checks, then performs the
restore.

- **standard** — the targets from `utils\targets.txt`: HTTP(S) through
  `Range: bytes=0-0`, plus ICMP for `PING:...` through the system
  `ping.exe -n 1 -w <timeout>`. The checks run in parallel (`-workers`), the
  timeout is `-timeout`.
- **DPI checkers** (`-dpi`) — the suite
  `hyperion-cs.github.io/dpi-checkers/ru/tcp-16-20/suite.v2.json` (or a single
  host through `-host`). For each target POST 64 KB of random data through
  HTTP/1.1, TLS 1.2 and TLS 1.3. Statuses: `OK` (an HTTP response was
  received), `FAIL`, `UNSUP` (the server does not support the protocol),
  `LIKELY_BLOCKED` (part of the data was sent, no response, timeout). This is a
  heuristic, as in the PowerShell version.

The report with the analysis and the best strategy is saved to
`utils\test results\test_results_<date>_<time>.txt`.

### Service and logs

`install` repeats `service.bat`: removes the old `zapret` service, creates a
new one with autostart and starts it; if the service fails to start, it is
removed. Unlike `service.bat`, the service runs not the engine directly but
`zapretctl.exe svchost`: its process holds the engine's pseudo console and
writes its output to a log (see below), and stops the engine on a stop command.
That is why `zapretctl.exe` must stay in place while the service is installed
— after moving the files, reinstall the service. The path and arguments are
escaped by `mgr.CreateService` (`syscall.EscapeArg`). The strategy the service
was installed from is stored where `service.bat` writes it
(`HKLM\SYSTEM\CurrentControlSet\Services\zapret`, the value
`zapret-discord-youtube`) — the auto-update and the rollback use it to recreate
the service with new arguments, `status` and the Home tab show the service
strategy, and `service.bat` and zapretctl understand each other's
installations (zapretctl also stops and starts a service created by
`service.bat` — but without a log). `status` reads the state through the SCM
API — it does not depend on the Windows language and works without
administrator rights. The `WinDivert`/`WinDivert14` services are not removed.

`run` does not allow a second winws.exe. If the zapret service is running,
`run` and the “Run” button ask whether to stop it: after the confirmation the
service is stopped and the engine runs manually; the service does not come up
by itself — it can be returned with the `start` command or the “Start service”
button. Lua file paths in `%YoutubeWSOptions%` are substituted as absolute:
for the service the working directory is not `bin`, and it would not find a
relative `..\lua\`. `run` and `install` create the missing user lists
`lists\*-user.txt` (the release does not have them — `service.bat` creates
them, and the strategies refer to them).

The engine output is written through a pseudo console (ConPTY): the winws
build is made in cygwin and buffers all output when writing to a file, so the
log stayed empty. At a manual start the engine starts the auxiliary process
`zapretctl loghost` — it holds the pseudo console, removes terminal sequences
from the stream and lives while the engine works, and the output goes to
`utils\logs\winws-<date>-<time>.log`. The service does the same: the service
process (`zapretctl svchost`) writes the engine output to
`utils\logs\winws-svc-<date>-<time>.log` at every service start; the rotation
is common — the 30 newest logs. If the pseudo console is unavailable, the
service starts the engine directly (without a log). In Windows 11 Insider 26300
`CreatePseudoConsole` has five parameters instead of the documented four
(`fiveArgABI` in `internal/winws/console.go` tells such a build by the thunk
code).

### Diagnostics

`diagnose` and the Diagnostics tab in the GUI only read. Unlike the original
`service.bat`, they **do not** remove WinDivert/conflicting services, do not
clear the Discord cache and do not enable TCP timestamps by themselves — they
only report problems and give links. Fixes are started separately: in the GUI —
by buttons (with a confirmation), in the CLI — by the commands
`clear-discord-cache`, `remove-windivert`, `remove-conflicts`,
`enable-timestamps`; they work without a distribution nearby too.

A separate check is “Engine log”: the last `utils\logs\winws-*.log` is read
and the frequent winws messages are turned into hints — engine files missing
(`WinDivert.dll`, `cygwin1.dll`), access denied (an administrator is needed),
WinDivert did not open, `general*.bat` and the engine from different versions,
a missing domain or IP list file, a lua script without the needed function.
The line `windivert initialized` means the capture works, the check is green.
No logs yet (zapret has not been started through zapretctl) is a warning, not
an error. If the engine error contains Cyrillic, moving the distribution to a
folder without Cyrillic is suggested additionally.

## Structure

```
zapretctl/
  cmd/zapretctl/main.go         CLI: commands and output
  cmd/zapretctl/version.go      zapretctl version (appVersion)
  cmd/zapretctl/winres/         icon and version for the exe properties (go-winres)
  cmd/zapretctl/menu.go         terminal menu
  cmd/zapretctl/tests.go        running strategies, reports, DPI/standard
  cmd/zapretctl/gui.go          WebView2 window, single-instance, UAC restart
  cmd/zapretctl/gui_api.go      JSON API for the window, background jobs, filters
  cmd/zapretctl/gui_assets/     index.html, style.css, app.js, tray icons (embed)
  cmd/mkicons/main.go           tray icons by the state of zapret (go run ./cmd/mkicons)
  cmd/zapretctl/gui_default_*   behaviour without arguments (gui tag)
  internal/zapret/layout.go     root, paths, Game Filter, IPSet Filter, auto-check
  internal/strategy/bat.go      parsing general*.bat → Strategy{Name, Args}
  internal/winservice/          service through the SCM API (status, command from the registry, strategy, Install/Uninstall)
  internal/winws/               start/stop, pseudo console and log (console.go), service process (svchost.go), Win32_Process snapshot
  internal/update/              ipset, hosts, version check, downloading the release
  internal/probe/               targets.txt, HTTP and ICMP checks
  internal/dpi/                 DPI checkers (suite.v2.json)
  internal/listmerge/           three-way merge of lists (merges upstream, keeps user entries)
  internal/appupdate/            self-update of zapretctl and returning the previous version
  internal/autostart/           starting the window at sign-in to Windows (the Run key)
  internal/diag/                non-destructive diagnostics (engine.go — hints by the engine log)
  internal/i18n/                English texts of the window (a dictionary without dependencies)
  internal/fileutil/            atomic file writing (temporary file + rename)
  internal/sitelist/            checking sites and auto-adding to hostlist/ipset
  internal/winproc/             hiding console windows of child processes
  third_party/go-webview2/      a fork of go-webview2 (HRESULT check, the bridge and navigation of the window)
```

### Why the project has a fork of go-webview2

In `third_party/go-webview2/pkg/edge/chromium.go` the HRESULT check is fixed:
the library checked `int64(res) < 0`, because of which a 32-bit error code
`0x8000xxxx` looked positive and instead of an error message there was a
nil-pointer panic. Now `int32(res) < 0` is checked and the real codes are
printed.

The same place adds three things the library does not have:
`WebViewOptions.TrustedSource` — the `Bind` bridge discards calls from
documents with a foreign address; `NavigationStartingCallback` — cancelling
leaving the window for another address; and `WindowOptions.Hidden` — a window
that starts minimized to the tray is not shown at all, otherwise it would
flash before minimizing. Without `TrustedSource` the library behaves as
before. Connected through
`replace github.com/jchv/go-webview2 => ./third_party/go-webview2`.

## Known limitations

- The GUI/CLI are Windows only: WinDivert, SCM, WMI, WebView2.
- The auto-update does not overwrite user data and, if an update fails, tries
  to restart the zapret that worked before; the manual rollback is
  `rollback-update`.
- Diagnostics do not fix anything by themselves: the fixes (WinDivert,
  conflicting services, TCP timestamps, the Discord cache) are started only by a
  button with a confirmation; all but clearing the Discord cache require
  administrator rights.
- Tests and a manual run stop the bypass for the duration of their work: the
  tests stop the service (and start it again) or a manually started winws.exe
  (they restore it at the end, also on cancellation or an error).
- The live DPI test goes to the network: `ZAPRETCTL_LIVE_DPI=1 go test ./internal/dpi -run TestLiveSuite -v`.

## Settings, themes, log

- `zapretctl.json` in the zapret root: the selected strategy,
  `autoInstallUpdates`, theme (`dark`/`light`), `lang` (`ru`/`en` — the window
  language), `startHidden` (start minimized to the tray), `testsRecommended`
  (the “Distribution updated” card), `testInit`, `testTimeout`, `testWorkers`,
  `siteTimeout`, `siteAdd`. The file is read/written through the Go API, so
  the choice is preserved between starts (localStorage is unavailable on a
  WebView2 data: page). The auto-update is enabled by default: the GUI checks
  the version at start and every 6 hours; when a new version is found, the
  `auto-update` job starts.
- The light theme is switched by the button in the side bar; the hotkeys
  Ctrl+1…6 switch the tabs.
- Tray: an icon with the menu “Open window”, “Minimize window”, “Exit”; the
  side bar has the “Minimize to tray” button. If the environment has no access
  to Shell_NotifyIcon, minimizing is disabled so that the window cannot be
  lost. Closing the window with the cross, as before, quits the application.
- The tray icon shows the state of zapret with a colored circle: green — the
  service is running, yellow — the engine is started manually, red — the
  service is installed but not running, grey — zapret is not running; the
  icon tooltip says the same in words. The state is checked every 5 seconds.
- While the window is minimized to the tray, a finished background job
  (tests, an update, installing the service) is reported by a notification
  from the icon: “done”, “cancelled” or the error text. It is shown by
  Windows, so in the “Do not disturb” mode or with notifications turned off
  it is not visible.
- The “zapretctl window” panel on the Home tab: “Start with Windows” is the
  `zapretctl` value in the `Run` key of the current user (`zapretctl autostart`
  in the console), no administrator rights are needed. It starts the window
  itself, not the bypass: the zapret service starts the bypass at sign-in to
  Windows. “start minimized to the tray” — at sign-in only the tray icon is
  shown; if the tray has not come up, the window opens after 5 seconds.
- The Home tab shows the actual service command (`ImagePath` from the service
  key in the registry: `QueryServiceConfig` for full-strategy command lines of
  5–7 KB fails with error 1734), the “Show last log” button (the last ~64 KB
  of `utils\logs\winws-*.log`); old logs (more than 30) are removed at start.
- Diagnostics: the “Save report” button writes the text to
  `utils\test results\diagnostics-<date>.txt`.
- CI: `.github/workflows/ci.yml` (go vet, go test, building the CLI and the
  GUI).

### Language of the window

- By default the window is in the language of the Windows interface: Russian
  for a Russian Windows, English otherwise.
- The “Language / Язык” list in the side bar switches the language right away
  — the page, the window title and the tray menu; the choice is saved to
  `zapretctl.json` (`lang`), including the one made in the first-run window.
- The English texts are the project's own dictionary in `internal/i18n`
  (`dict_ui.go`, `dict_jobs.go`, `dict_diag.go`, `dict_errors.go`) — no
  third-party
  dependencies. Russian is the source: the page is translated by the exact
  text of a node or by a template with substitutions (`Скачано {0} из {1} МБ`).
- The tests keep the dictionary in order: every dictionary entry must be a
  real interface text, and every Russian phrase of the markup, the script and
  the Go strings that get into the window must be in the dictionary
  (`gui_i18n_test.go`).
- The CLI output and the saved diagnostics report are in Russian.

### Release

1. Update `appVersion` in `cmd/zapretctl/version.go`, add a `## X.Y.Z` section
   to `CHANGELOG.md` — the release notes are built from it.
2. Commit and tag: `git tag vX.Y.Z && git push origin vX.Y.Z`.
3. `.github/workflows/release.yml` checks that the version in the code matches
   the tag, runs the tests, builds both exe files with the icon and version and
   attaches `zapretctl-X.Y.Z-windows-amd64.zip` with `SHA256SUMS.txt` to the
   release.

## License

The zapretctl code is distributed under the MIT license (the `LICENSE` file,
© WildeSR98). It includes the fork `third_party/go-webview2` — MIT, © its
authors (see the `LICENSE` in its directory). The zapret-discord-youtube
distribution and the zapret engine themselves are separate projects with their
own licenses; zapretctl only runs them.
