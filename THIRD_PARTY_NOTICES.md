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

## Data

Film and TV metadata come from TMDB. This product uses the TMDB API but is not endorsed or
certified by TMDB.
