# mplay · Your media, anywhere

**English** | [简体中文](README.zh-CN.md)

[![ci](https://github.com/hktalent/mplay/actions/workflows/ci.yml/badge.svg)](https://github.com/hktalent/mplay/actions/workflows/ci.yml)
[![release](https://github.com/hktalent/mplay/actions/workflows/release.yml/badge.svg)](https://github.com/hktalent/mplay/actions/workflows/release.yml)
[![license](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
<img width="800" src="https://github.com/user-attachments/assets/df8b8341-875b-4e41-a3e8-9f85d0b1d979" />

Local-first audio/video player and media server: scan your folders, match lyrics and subtitles from filenames and tags, keep them in sync line by line while playing. One Go binary (zero CGO, frontend embedded via `go:embed`) serves both the website (m.51pwn.com) and the macOS / Linux / Windows desktop bundle (urlbox shell). Download builds from [Releases](https://github.com/hktalent/mplay/releases).

```
┌──────────────┐   HTTP(loopback) ┌─────────────────────────────┐
│ urlbox window│ ───────────────▶ │  mplay single binary (Go)    │
│ or browser   │◀──── same UI ─── │  go:embed web/ · zero CGO    │
└──────────────┘                  │  library index / ID3·FLAC·MP4│
                                  │  LRC·SRT·VTT·ASS parsing     │
                                  │  LRCLIB·Kugou·NetEase(opt)   │
                                  └─────────────────────────────┘
```

## Features

**Playback**
- Local audio (MP3/FLAC/M4A/AAC/OGG/OPUS/WAV/APE…) and video (MP4/MKV/WEBM/MOV/AVI…); HTTP Range streaming, cover art from tags with disk cache.
- Queue, previous/next, ±10 s, speed, 0–500% volume (above 100% via WebAudio + limiter), fullscreen, floating mini player.
- Gapless hand-off (next track preloaded, element swapped on `ended`) and 1–12 s crossfade, with the EQ/sound chain rewired onto the promoted element.
- Lock screen, headphone and keyboard media keys via `navigator.mediaSession` (title/artist/album/512×512 art, position state).
- Server-side transcoding when the browser cannot decode a file: `GET /api/transcode/{id}?format=mp3|aac|opus&br=&ss=` through the local ffmpeg (4 concurrent, 429 when busy), with an on-disk cache keyed by `id+size+mtime+format+br` so repeated plays and `Range`/`206` seeking are instant.
- Drag a local file into the page to play it without touching the library.

**Library & metadata**
- Incremental scan + `fsnotify` watch: added/changed/removed files appear within about a second; paged list (300 at a time) for large collections.
- Four headline numbers (all / audio / with lyrics / missing lyrics) double as filters; extra filters for instrumental and "all missing".
- Batch tags (≤500 tracks, templates, "only fill empty"): MP3 merges only the named ID3 frames (USLT/APIC preserved), FLAC rebuilds its Vorbis comment.
- Batch rename with templates and `.lrc` sidecars (preview by default), duplicate detection with a suggested keeper, and a trash-by-move cleanup under `<cache>/trash/<timestamp>/`.
- Online tagging: MusicBrainz by tags, optional AcoustID fingerprint. **Search first, write on pick** — and the pick is written into the file's own tags (MP3/FLAC), so a rescan does not fall back to the filename. Unsupported containers fall back to index-only with an explicit note.
- Online song search (Apple previews, Internet Archive, Jamendo, custom JSON source plugin), lyric-fragment reverse lookup, favorites, downloads with ID3 tagging, and "which playlists hold this song".
- Smart playlists store rules, not snapshots (14 fields, 10 operators, all/any, 9 sort orders) and are previewable from the ⚡ panel.

**Lyrics & subtitles**
- Order: same-name `.lrc/.srt/.vtt/.ass` → embedded tags (ID3 USLT/SYLT, FLAC, MP4) → cache → LRCLIB → Kugou → NetEase (off by default) → same-title borrowing → OpenSubtitles for video.
- Parses LRC (`[offset:]`, multi-timestamp, per-word), SRT, VTT, ASS/SSA; encoding detection (UTF-8/UTF-16/GB18030); bilingual merge; per-word highlight, click-to-seek, ±0.1 s sync, large-type mode, export/import.
- Instrumental tracks are **marked** ("no lyrics, instrumental") instead of force-matched, excluded from lyric counts and never retried in a loop.
- Background lyric caching with a progress ring; a KTV mode that lights characters one by one; a pop-out desktop lyric window that both follows and controls playback.
- Local rules + optional OpenAI-compatible AI for messy titles; AI output must still pass lyric-library validation before it is written back.

**Accounts & multi-user**
- Zero accounts = single-user (open and listen). The first registration becomes admin; afterwards everyone gets private favorites, playlists, ratings and resume positions.
- Login is an HttpOnly `mplay_session` cookie (45 days); per-account private media folders stay invisible to everyone else, including `/media/{id}` and `/cover/{id}`.

**Third-party clients (OpenSubsonic)**
- `GET|POST /rest/{method}[.view|.api]`, JSON by default, `f=xml` for XML, `openSubsonic:true`.
- Read: `ping`, `getArtists`, `getArtist`, `getAlbum`, `getAlbumList2`, `getSong`, `search3`, `getPlaylists`, `getPlaylist`, `getStarred2`, `stream`, `download`, `getCoverArt`, `scrobble`, `getPlayQueue`.
- Write: `star`/`unstar`, `setRating` (0–5), `createPlaylist`/`updatePlaylist`/`deletePlaylist`, `savePlayQueue`. Everything is scoped to the calling account.
- Token auth (`t`+`s`) works once the account sets a **Subsonic-only password** (`POST /api/auth/subsonic`); it is stored AES-256-GCM encrypted with a key file, while the main password stays a pbkdf2 hash.

**Casting (DLNA/UPnP)**
- SSDP discovery + `NOTIFY` alive/byebye, device description, `ConnectionManager` / `ContentDirectory` / `AVTransport`.
- Browse "all songs / favorites / playlists" and pull streams straight from `/media/{id}` — TVs, speakers, car head units, BubbleUPnP and VLC all work without any app.
- On by default (`dlna`, `dlnaName`); refuses to advertise when bound to loopback and tells you why, instead of being discoverable but unplayable.
- Chromecast is deliberately not implemented: it needs the Google Cast SDK (conflicts with `script-src 'self'`) and an HTTPS sender.

**Across instances / P2P**
- Instances sharing one access token form a union library: peer-only rows are labelled, and playing one streams **from the machine that owns the file** (direct 302 for https peers, proxied with Range for LAN http peers).
- Online count and sharing are always on; peer lists spread one hop; snapshots are de-duplicated by title+artist+size+kind.
- Searches are stored forever in `search-cache.json` and synced to peers, so a machine with no internet still shows what the others already found.

**Look & feel**
- Fixed header/footer, three themes (Amber Night / Deep Sea / Morning Mist), sticky library header, breadcrumb on the player page.
- WebAudio DSP chain: 3-band EQ, 4× oversampled exciter, multiband compression, gate, stereo widener, reverb spaces, LUFS normalization, limiter; neon spectrum with 13 styles, mini spectrum in the mini bar.
- English by default, Simplified Chinese optional (Settings → Language, `?lang=zh` override), mobile layout at 390 px.

## Install

**Prebuilt** — grab the archive for your platform from [Releases](https://github.com/hktalent/mplay/releases), unpack, run `./mplay`. macOS builds are ad-hoc signed: first launch needs right-click → Open.

**From source** (Go 1.26+):

```bash
git clone https://github.com/hktalent/mplay.git && cd mplay
./scripts/build.sh                  # -> bin/mplay (web/ already embedded)
./bin/mplay -media ~/Music -open    # http://127.0.0.1:8737
```

**Desktop bundle** (needs the `urlbox` window shell):

```bash
./scripts/desktop.sh                # build + loopback server + urlbox window
./scripts/package.sh                # 5 server targets into dist/
./scripts/package-desktop.sh        # desktop bundles (+ MPlay.app on macOS)
```

**Docker**:

```bash
docker build -f packaging/Dockerfile -t mplay .
docker run -p 8737:8737 -v ~/Music:/media mplay
```

**systemd / nginx** templates live in `packaging/` (`mplay.service`, `nginx-m.51pwn.com.conf`); nginx must disable `proxy_buffering` and relax timeouts for `/media` or scrubbing stutters.

## Configure

Config `~/.config/mplay/config.json` (or `-config`), cache `~/.cache/mplay` (`library.json`, `lyrics/`, `subtitles/`, `covers/`, `transcode/`, `playlists.json`, `favorites.json`, `ratings.json`, `playqueue.json`). Everything is plain JSON — copy the directory to migrate.

Flags:

| Flag | Description |
| --- | --- |
| `-addr` | Listen address, `127.0.0.1:8737` (default) or `:8737` |
| `-media` | Media folder, repeatable |
| `-lan` | Allow LAN access |
| `-desktop` | Desktop mode (loopback only + open urlbox) |
| `-open` | Open in the system browser after start |
| `-config` / `-cache` | Config file / cache directory |
| `-no-scan` | Skip the initial scan |
| `-version` | Print version |

Environment: `MPLAY_ADDR`, `MPLAY_MEDIA` (`:`-separated), `MPLAY_LAN`, `MPLAY_TOKEN`, `MPLAY_PEERS`, `MPLAY_NODE_NAME`, `MPLAY_JAMENDO_CLIENT_ID`, `MPLAY_OS_API_KEY`, `MPLAY_URLBOX`, `MPLAY_TRACE=1`.

Frequently changed config fields (all writable through Settings or `POST /api/config`):

| Field | Default | Meaning |
| --- | --- | --- |
| `mediaDirs` | `~/Music` etc. | Shared library roots |
| `authToken` | empty | Server access token; **set it for any public deployment** |
| `allowLan` | false | Allow LAN access |
| `language` | `en` | `en` or `zh-CN` |
| `enableLRCLIB` / `enableKugou` / `enableNeteaseSource` | true / true / false | Lyric sources |
| `autoCacheLyrics` | true | Cache lyrics in the background after a scan |
| `writeSidecar` | true | Write a same-name `.lrc` on a hit (never overwrites) |
| `aiIdentify`, `aiBaseUrl`, `aiModel`, `aiApiKey` | — | Optional OpenAI-compatible title identification |
| `acoustidKey` | empty | Enables AcoustID fingerprint tagging in the scraper |
| `peers` | [] | `{name,url}` of instances sharing the token |
| `dlna`, `dlnaName` | true / empty | DLNA media server |

## Run

- **Local**: `./bin/mplay -media ~/Music -open` → `http://127.0.0.1:8737`. Add folders, pick lyric sources and set a token in Settings.
- **LAN**: `./bin/mplay -addr :8737 -lan -media /srv/media`; open `http://<lan-ip>:8737` on the phone.
- **Public**: put nginx in front, keep `MPLAY_TOKEN` set. Without a token only *local direct* requests are allowed — anything through a proxy or from the internet gets `403`.
- **DLNA**: bind to `0.0.0.0:<port>` (or the LAN IP). Then pick `mplay` in the TV/speaker's media source list; `/api/dlna/status` shows the description URL or the reason it is off.
- **Subsonic clients**: point them at `http://<host>:8737`, any username, and either the account password (`p=`) or — after setting a Subsonic-only password in the account panel — token auth.
- **Desktop**: `./scripts/desktop.sh`; desktop builds self-update from GitHub releases (SHA256 verified) and can reveal files or hand playback to the system player.

## HTTP API

The web frontend is its first client; the full list with examples lives in `docs/RELEASE_NOTES.md`.

| Method | Path | Description |
| --- | --- | --- |
| GET | `/api/health`, `/api/version` | Health check, version |
| GET/POST | `/api/config` | Read/write config (secrets come back as booleans) |
| GET | `/api/library?q=&kind=&filter=&sort=&limit=` | Library; `filter=lyric\|nolyric\|pending\|instrumental` |
| POST | `/api/library/scan` | Rescan |
| GET | `/api/track/{id}`, `/api/stats` | Track detail, statistics |
| GET | `/media/{id}`, `/cover/{id}` | Media stream (Range), cover art |
| GET | `/api/lyric/{id}?force=&pick=` | Lyrics (parsed); instrumental returns a conclusion, not fake lines |
| GET | `/api/lyric/{id}/candidates`, `/api/remote/lyric` | Candidate matching |
| GET | `/api/search`, `/api/search/lyrics` | Online search, lyric-fragment reverse lookup |
| GET/POST/DELETE | `/api/playlists`, `/api/playlists/{id}` | Playlist CRUD, import, reorder |
| GET/POST/DELETE | `/api/favorites[/{id}]` | Favorites |
| GET/POST | `/api/smartlists[/{id}]` | Smart lists (`rules[]`, preview) |
| GET/POST | `/api/scrape/status`, `/api/track/{id}/scrape`, `/api/library/scrape` | MusicBrainz/AcoustID tagging |
| GET | `/api/transcode/status`, `/api/transcode/{id}` | Transcoding and its cache |
| GET/POST | `/rest/{method}?f=json` | OpenSubsonic (read + write, see above) |
| GET | `/api/dlna/status`, `/dlna/desc.xml` | DLNA status and UPnP description |
| GET/POST | `/api/auth/*`, `/api/me/*` | Accounts, per-user data, Subsonic password |
| GET (WS) | `/api/events?token=` | `hello`, `library-scan`, `chat-state` |

With `authToken` set, `/api`, `/media` and `/cover` accept `X-Mplay-Token`, `?token=` or the `mplay_token` cookie.

## Security

- No path traversal: `{id}` is a scan-time hash resolved against the library index, never concatenated into a path; static files go through `go:embed` + `path.Clean`.
- With no token, only local direct connections are allowed (loopback peer, no forwarding headers, not `Sec-Fetch-Site: cross-site`) — a reverse proxy cannot turn the internet into "local".
- Write methods require a same-origin `Origin` (CSRF), outbound URLs (custom sources, AI endpoint, downloads) are checked against private/loopback/link-local ranges on every request and redirect hop.
- Non-local readers get `path`/`dir`/`configPath` redacted and only folder names for `mediaDirs`.
- Recommended anyway: always set `authToken` on public deployments, and avoid pasting token-bearing URLs into chats (the nginx access log still records them).

## Known limitations

- Playback depends on the browser decoder: `.mkv/.avi/.wmv` usually fail on the web (the player then offers server transcoding), so prefer `.mp4/.webm` or the desktop build's "open in system player".
- Playable online sources are only previews (Apple 30 s) and public-domain/CC audio (Internet Archive, Jamendo, custom): no third-party full tracks are shipped.
- LRCLIB matches title/artist only, so lyric-fragment lookup relies on the local index + NetEase metadata search (metadata only, never audio).
- The lyric fragment index covers the local library only; NetEase is rate-limited per IP and therefore off by default.
- DLNA advertises but does not transcode on the fly; a renderer that cannot decode the original file needs the transcoded URL.
- AcoustID needs `fpcalc` plus a key; without them scrapers fall back to tag search, and `/api/scrape/status` reports `fpcalc:false`.

## Layout & maintenance

- `main.go` startup/listen/signals; `internal/config` config; `internal/media` scanning/tags/filename parsing/covers/Range; `internal/lyrics` parsing + lyric sources; `internal/music` online sources; `internal/identify` title identification; `internal/netguard` origin/SSRF guards; `internal/server` routes and API; `internal/dlna` UPnP; `web/` frontend (`app.js`, `player.js`, `lyrics.js`, …).
- Footer links come from `site-links/links.json`; regenerate with `python3 site-links/sync.py --only mplay` (never hand-edit `web/footer.js`).
- Bumping the version only touches `var version` in `main.go`; also bump the `?v=` cache strings in `web/index.html`.
- Checks: `gofmt -l`, `go vet ./...`, `go test ./internal/...`, `node --check web/*.js`.
