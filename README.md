# ReleaseMaker Community — companion

The companion is the small program that runs on your computer for
**ReleaseMaker Community**, a web app for preparing media releases. The web app runs on a
server; the companion does the work that needs your files — MediaInfo, ffprobe, video frames,
torrent piece hashes, export copies — and sends back only the results. Your videos never leave
your computer.

This repository holds the companion's source and its releases. The web app itself is not part
of it: you need an account on a ReleaseMaker Community server, created by its administrator.

- Windows, macOS and Linux; a tray icon on desktops, a command line everywhere.
- One outgoing connection to your server; it opens no port on your computer.
- Updates itself from this repository's releases, only when the release is signed with the
  project's key.

## Install

You do this **once per computer**. Afterwards everything is done from the web app's
**Devices** page.

### Download

Open the [latest release](https://github.com/WikiZell/releaseMakerCommunity/releases/latest)
and download the file for your system:

| System | File |
| --- | --- |
| Windows (most PCs) | `rmc-companion-windows-amd64.zip` |
| Windows on ARM | `rmc-companion-windows-arm64.zip` |
| macOS, Apple silicon (M1 and later) | `rmc-companion-darwin-arm64.tar.gz` |
| macOS, Intel | `rmc-companion-darwin-amd64.tar.gz` |
| Linux, 64-bit PC | `rmc-companion-linux-amd64.tar.gz` |
| Linux, 64-bit ARM (Raspberry Pi 4/5, NAS), no tray icon | `rmc-companion-linux-arm64.tar.gz` |
| Linux, 32-bit ARM, no tray icon | `rmc-companion-linux-armv7.tar.gz` |

Extract it into a folder you keep, for example `C:\Users\<you>\ReleaseMakerCommunity` on
Windows or `~/ReleaseMakerCommunity` on macOS and Linux. The companion updates itself in that
folder later, so do not leave it in Downloads or in a folder you cannot write to.

The archive holds two programs: `rmc-companion` (command line) and `rmc-companion-tray`
(icon in the taskbar / menu bar; not in the ARM Linux builds).

### Link it to your account

**On Windows, without a terminal.** Double-click `rmc-companion-tray.exe` (or
`rmc-companion.exe`). A short wizard:

1. Offers to **install** it: it is copied to `%LOCALAPPDATA%\Programs\ReleaseMakerCommunity`,
   gets a *ReleaseMaker Community* Start menu entry and updates itself there. You can also keep
   running it from the downloaded folder (*Run from here*).
2. Asks for your **server's address** and checks that it answers.
3. Asks for the **computer's name** on the website (its host name by default).
4. Shows the **pairing code** and opens the website in your browser: sign in, open **Devices**
   and type the code. The window closes by itself as soon as the website confirms it.
5. Offers to download ffmpeg, ffprobe and MediaInfo, to start at sign-in, and to share a first
   folder.

Everything else is in the icon next to the clock (it may be behind the ^ arrow):

| Menu | What it does |
| --- | --- |
| Link account… | Links again, also to another server. |
| Approved folders | Adds or removes the folders the website can see. |
| Local tools | State of ffmpeg, ffprobe and MediaInfo, with the download. |
| Updates | Update state and check, automatic updates on or off. |
| Settings → Start at sign-in | Starts the companion when you sign in to Windows. |
| Settings → Let the website choose folders | When off, folders can only be changed here. |
| Settings → Details… | Version, server, account, where the settings and the log are. |
| Settings → Open the log | Opens `companion.log`, useful to understand a problem. |
| Settings → Unlink this computer | Unlinks the computer from your account. |
| Settings → Remove from this computer… | Unlinks, removes sign-in start and the Start menu entry, deletes the installed programs and, if you want, its settings and downloaded tools. |

The companion runs once per user: opening it again tells you it is already running.

**From a terminal (every system).** Open a terminal in that folder and run, with your
server's address:

```powershell
.\rmc-companion.exe setup https://your-server.example
```

On macOS and Linux:

```sh
./rmc-companion setup https://your-server.example
```

`setup` does everything that has to happen on the computer:

1. It shows a code such as `QQ6Q-EW9A`. In the web app open **Devices**, type the code and
   confirm. Your password is never typed in the companion.
2. It downloads ffmpeg, ffprobe and MediaInfo from their publishers (Windows and Linux PCs),
   accepted only if their checksum matches the one built into the companion.
3. It makes the companion start when you sign in to the computer: with the tray icon on a
   desktop, in the background on a server.

Then start it once (or sign out and in again): open `rmc-companion-tray`, or run
`rmc-companion run` on a computer without a desktop. On Linux without a desktop, `setup`
installs a user service: `systemctl --user enable --now rmc-companion`.

The computer appears in **Devices** under its host name, marked *connected*.

### System notes

- **Windows**: the programs are not code-signed yet, so SmartScreen may warn the first time.
  Choose *More info → Run anyway*.
- **macOS**: the programs are not notarized yet. After extracting, clear the download flag:
  `xattr -dr com.apple.quarantine ~/ReleaseMakerCommunity`. Install the tools with Homebrew:
  `brew install ffmpeg mediainfo`.
- **Linux**: the tray icon needs `libayatana-appindicator3-1` (Debian/Ubuntu). On 32-bit ARM,
  install the tools with your package manager: `sudo apt install ffmpeg mediainfo`.

The companion looks for the tools in a `tools` folder next to it, then in the ones it
downloaded, then in your PATH.

## Updates

The web app and the companion have separate versions, both shown at the bottom of the menu.
Most updates change only the web app. When a new companion is published, yours:

1. waits until its running jobs are finished,
2. downloads the new version for its system from this repository's releases,
3. checks the release's signature against the key built into the companion and the file's
   checksum — an update that does not check out is refused and nothing is changed,
4. replaces its own two programs and restarts.

**Devices** shows the companion's version, the new one if there is one, and the update's progress.
**Update now** starts it at once. In the tray, the **Updates** menu does the same and has
*Update automatically*, which you can turn off; `rmc-companion autoupdate off` does it from
the command line, and `rmc-companion update` updates by hand.

Companions in a container or in a folder they cannot write to do not update themselves:
**Devices** says so. Companions older than 0.4.0 have no updater: replace them once by hand.

## Commands

| Command | What it does |
| --- | --- |
| `setup <server-url>` | Link, install the tools, start at sign-in: the only step needed. |
| `pair <server-url> [--name N]` | Link only (shows the code). |
| `unpair` | Forget this computer's link. |
| `status` | Link, approved folders and tools. |
| `run` | Stay connected without a tray icon (Ctrl-C to stop). |
| `tray` | Same, with the tray icon. |
| `roots list` / `add <path>` / `remove <id or path>` | Approved folders. |
| `roots lock` / `unlock` | Forbid / allow choosing folders from the web app. |
| `deps install` / `deps status` / `doctor` | Download / check ffmpeg, ffprobe, MediaInfo. |
| `autostart on` / `off` / `status` | Start at sign-in. |
| `update [--check]` / `autoupdate on` / `off` / `status` | Updates. |
| `version` | The companion's version. |

## What the companion can and cannot do

- It connects **out** to your server only; it opens no port on your computer.
- It runs only a fixed list of jobs (list folders, MediaInfo, ffprobe, take frames, hash
  files, write and read export files, and a fixed set of calls to your qBittorrent WebUI: read
  its categories, add a torrent stopped, recheck, start, remove without deleting files). It
  never runs commands the server sends.
- Every path must be inside a folder you approved; links that lead outside are refused.
- Its access token is kept in the system keychain and can be revoked from **Devices** at any
  time.

## Build from source

Go 1.26 or later:

```sh
go build -o dist/ ./cmd/rmc-companion ./cmd/rmc-companion-tray
go test ./...
go test -tags notray ./...
```

On Linux the tray needs `libayatana-appindicator3-dev` at build time; `-tags notray` builds
without it. Releases are built and signed by `.github/workflows/release.yml` when a tag
`v*` is pushed.

## Licence

No licence is granted yet: the source is published for transparency and review, all rights
reserved. Third-party components keep their own licences, listed in
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

---

## In italiano

Il companion è il programma che gira sul tuo computer per **ReleaseMaker Community**: lavora
sui tuoi file (MediaInfo, ffprobe, fotogrammi, hash del torrent, copie dell'export) e manda
al server solo i risultati. I video non lasciano mai il tuo computer.

1. Scarica dall'[ultima release](https://github.com/WikiZell/releaseMakerCommunity/releases/latest)
   il file per il tuo sistema ed estrailo in una cartella che tieni (non in Download).
2. Su Windows fai doppio clic su `rmc-companion-tray.exe` e segui la procedura guidata; su
   tutti i sistemi puoi usare `rmc-companion setup https://il-tuo-server.example`.
3. Inserisci il codice mostrato nella pagina **Dispositivi** del sito.

Da lì in poi lo gestisci dal sito e si aggiorna da solo, solo con release firmate.
