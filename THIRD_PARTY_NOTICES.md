# Third-party notices

ReleaseMakerCommunity is built on ReleaseMaker 2.0 and on the open-source components listed
here. Each keeps its own licence; the full texts are in the source of each component.

## Companion (Go binaries)

| Component | Licence |
|---|---|
| Go standard library, golang.org/x/sys, golang.org/x/image | BSD-3-Clause |
| fyne.io/systray | Apache-2.0 |
| github.com/coder/websocket | ISC |
| github.com/ncruces/zenity | MIT |
| github.com/zalando/go-keyring | MIT |
| github.com/danieljoos/wincred | MIT |
| github.com/godbus/dbus/v5 | BSD-2-Clause |
| github.com/ulikunitz/xz | BSD-3-Clause |
| github.com/shirou/gopsutil | BSD-3-Clause |
| github.com/ebitengine/purego, github.com/tklauser/go-sysconf, github.com/tklauser/numcpus | Apache-2.0, BSD-3-Clause, Apache-2.0 |
| github.com/yusufpapurcu/wmi, github.com/go-ole/go-ole, github.com/lufia/plan9stats, github.com/power-devops/perfstat | MIT, MIT, BSD-3-Clause, MIT |
| github.com/dchest/jsmin (build tool of zenity) | MIT |

### Tools the companion downloads

The companion does not ship these programs. `rmc-companion deps install` downloads them from
their publishers and accepts a download only when its SHA-256 matches the value pinned in
`companion/internal/tools/manifest.json`. They run as separate programs.

| Tool | Source | Licence |
|---|---|---|
| FFmpeg / ffprobe (Windows x64) | gyan.dev "essentials" build on GitHub (GyanD/codexffmpeg) | GPL-3.0 |
| FFmpeg / ffprobe (Linux x86_64, arm64) | FFmpeg-Builds "gpl" builds on GitHub | GPL-3.0 |
| FFmpeg / ffprobe (macOS) | not downloaded: install with Homebrew (`brew install ffmpeg media-info`) | |
| MediaInfo CLI | mediaarea.net | BSD-2-Clause |

FFmpeg is a trademark of Fabrice Bellard. MediaInfo is a product of MediaArea.net SARL.

## Server (Python)

FastAPI, Starlette, Pydantic (MIT); SQLAlchemy, Alembic (MIT); psycopg (LGPL-3.0);
argon2-cffi (MIT); Jinja2 (BSD-3-Clause); defusedxml (PSF-2.0); pymediainfo (MIT); cryptography (Apache-2.0 or BSD-3-Clause); httpx (BSD-3-Clause);
Pillow (MIT-CMU); uvicorn (BSD-3-Clause). The exact versions are in `uv.lock`.

## Web app

React, React DOM (MIT); Vite (MIT); Tailwind CSS (MIT); lucide-react (ISC); zustand (MIT).
The exact versions are in `frontend/package-lock.json`.

## Artwork assets (cover info band)

| Component | Licence |
|---|---|
| Flags: flag-icons 7.9.0 (converted to PNG) | MIT |
| Font: Barlow Semi Condensed | OFL-1.1 |
| Google Fonts for the cast image: Bangers, Bebas Neue, Cinzel, Comic Neue, Dela Gothic One, Exo 2, Fredoka, Montserrat, M PLUS Rounded 1c, Nunito, Orbitron, Oswald, Playfair Display, Poppins, Roboto Condensed (licences next to the files in `assets/fonts/google`) | OFL-1.1 |

The licence texts are next to the files in `core/src/releasemaker_core/assets/`.

The format logos in `assets/logos/` (Dolby, DTS, Blu-ray Disc, Ultra HD Blu-ray, DVD, HD DVD,
HDR10+, FLAC, AAC, Opus, MP3, VVC, AV1, VP9, Xvid, DivX, x265) come from Wikimedia projects. They are
trademarks of their owners and are used only to name the format of a file; no endorsement is
implied. The other codec, source and resolution icons are original drawings.

## Data

Film and TV metadata come from TMDB. This product uses the TMDB API but is not endorsed or
certified by TMDB.
