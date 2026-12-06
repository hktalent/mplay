# mplay · Your media, anywhere

**English** | [简体中文](README.zh-CN.md)

[![ci](https://github.com/hktalent/mplay/actions/workflows/ci.yml/badge.svg)](https://github.com/hktalent/mplay/actions/workflows/ci.yml)
[![release](https://github.com/hktalent/mplay/actions/workflows/release.yml/badge.svg)](https://github.com/hktalent/mplay/actions/workflows/release.yml)
[![license](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
<img width="800" src="demo.jpg" alt="mplay demo" />

Meet mplay — your self-hosted media library, anywhere.

mplay is a local-first audio/video player and media server built with Go. Scan your own library, match lyrics and subtitles, and access it through the web UI, desktop/mobile shells, DLNA, or OpenSubsonic clients.

Great for home servers, NAS setups, and people who want control over their own media library. Feedback and contributions are welcome.

Demo/info: [m.51pwn.com](https://m.51pwn.com/) · Packages: [Releases](https://github.com/hktalent/mplay/releases)

## Features

1. **P2P library sharing, both ways** — instances with the same access token form a federated library. Sharing is on by default and online peers are visible. Items only a peer has carry a source badge and stream **straight from the machine that owns the file** (302 for https peers, Range proxy for LAN http peers). Search results persist to disk and sync to peers, so an offline box still sees what others found.
2. **Listen together** — hit "chat" on the player and your "listening to this track" state is gossiped across peers (3-hop TTL, loop-safe): who is on the same song, and how many, shows up live. State-level presence, not text messages (see limits).
3. **Lyrics and subtitles, automatic** — sidecar `.lrc/.srt/.vtt/.ass` → embedded tags → cache → LRCLIB → Kugou → NetEase (optional) → same-title borrowing. LRC word-by-word and multi-timestamp, SRT, VTT, ASS/SSA, encoding detection, bilingual merge, click-to-seek, ±0.1 s calibration, big-text and a floating desktop lyric window. Instrumentals are marked "no lyrics, instrumental" instead of getting a bad match; videos go to OpenSubtitles.
4. **Gapless, seekable, always playable** — next track preloaded and swapped on `ended`, 1–12 s crossfade with the EQ/FX chain re-attached; HTTP Range seeking; formats the browser can't decode are one click away from server-side transcoding (mp3/aac/opus), cached by `id+size+mtime+format+br` and served with `206`.
5. **One binary everywhere** — Go, zero CGO, embedded assets; web, three desktop platforms, Android/HarmonyOS, DLNA and Subsonic all share the same service and the same library index.
6. **Handles thousands of tracks** — incremental scan + `fsnotify` (changes show up in ~1 s), 300-per-page paging, batch tag edits (fill-empty, templates), batch rename including `.lrc`, duplicate detection by size+title+duration with a "keep this one" hint, deletions moved to `<cache>/trash/`, smart playlists that store rules (preview before saving).
7. **Scraping writes real tags; covers become list icons** — MusicBrainz by tags plus optional AcoustID fingerprinting. Lookup-only by default: nothing changes until you pick a candidate, then it is written into the MP3/FLAC itself, so a rescan won't fall back to filenames. Without an embedded cover it fetches one from Cover Art Archive into the cache; `div.thumb` shows the cover, or the title's first character/letter (hue hashed from the title) when there is none, falling back to that letter if the image fails.
8. **Multi-user without mixing data** — no account means single-user mode; the first signup becomes admin; favorites, playlists, ratings and resume positions are per account; private media dirs stay invisible — other users can't even reach `/media/{id}` or `/cover/{id}`.
9. **TVs, speakers, car head units** — DLNA/UPnP with SSDP discovery and NOTIFY, `ContentDirectory` browsing (all / favorites / playlists), `AVTransport` control, `<res>` pointing at `/media/{id}` — BubbleUPnP and VLC work without an app. It deliberately stays silent on loopback so nothing is "discoverable but unplayable".
10. **Works with third-party clients** — OpenSubsonic read and write: `getArtists/getAlbum/getAlbumList2/search3/stream/getCoverArt/scrobble` plus `star/setRating/playlists/play queue`, all scoped to the calling account; `t`+`s` token auth via a per-account Subsonic password stored AES-256-GCM encrypted.
11. **Discover without knowing what to search** — one panel with three tabs (hot / most-downloaded / most-played), 20 songs per page with first/prev/numbered/next/last pager. The tab bar and pager stay pinned while only the song list scrolls; "what people are searching" sits in one compact row above. The hot chart merges NetEase, Kugou and Kuwo and deduplicates by song + lead artist. Source names never appear in the UI. Every search also pre-caches its first 16 results in the background — across all four sources — so an expiring signed URL never leaves you with a dead row. Kuwo's client-only "trial" tracks are re-sourced from Gequbao automatically.
12. **Looks and sounds right** — fixed header/footer, three skins (Amber Night / Deep Sea / Morning Mist), sticky table head, breadcrumbs, a 390 px mobile layout with an independently scrolling library list; WebAudio DSP chain (3-band EQ, oversampled exciter, multiband compression, noise gate, stereo widening, reverb, LUFS normalisation, limiter) and 28 spectrum plugins (heavy engines lazy-loaded and version-cached), including a mini one in the mini player.

## Spectrum plugins

Every visual is an independent plugin, 28 in total. Every plugin has its own minified file and content-hash URL (28 separate files in total); only the selected plugin is downloaded, and each file is cached by version. The five heavy engines (5D fountain, solar system, fluid, water, ocean) additionally run inside versioned iframes. The settings page shows each plugin's icon, generated from its own stage screenshot.

Five integrated engines:

| Plugin | What it does |
| --- | --- |
| 5D Fountain | Particle water jets driven by spectrum energy |
| Solar System 3D | Full-speed draggable solar system, default visual |
| Fluid | Audio-triggered random fluid bursts |
| Water | Audio-triggered random ripples |
| Ocean | Spectrum-driven waves and crest foam on a Three.js ocean |

<details>
<summary>All 28 plugin icons</summary>

<img src="web/viz/icons/cosmos.webp" width="96" height="96" alt="cosmos">
<img src="web/viz/icons/solar.webp" width="96" height="96" alt="solar">
<img src="web/viz/icons/fountain.webp" width="96" height="96" alt="fountain">
<img src="web/viz/icons/galaxy.webp" width="96" height="96" alt="galaxy">
<img src="web/viz/icons/fluid.webp" width="96" height="96" alt="fluid">
<img src="web/viz/icons/water.webp" width="96" height="96" alt="water">
<img src="web/viz/icons/ocean.webp" width="96" height="96" alt="ocean">
<img src="web/viz/icons/wspark.webp" width="96" height="96" alt="wspark">
<img src="web/viz/icons/wwater.webp" width="96" height="96" alt="wwater">
<img src="web/viz/icons/worb.webp" width="96" height="96" alt="worb">
<img src="web/viz/icons/wfog.webp" width="96" height="96" alt="wfog">
<img src="web/viz/icons/wbloomsel.webp" width="96" height="96" alt="wbloomsel">
<img src="web/viz/icons/wbloom.webp" width="96" height="96" alt="wbloom">
<img src="web/viz/icons/wlinks.webp" width="96" height="96" alt="wlinks">
<img src="web/viz/icons/neon.webp" width="96" height="96" alt="neon">
<img src="web/viz/icons/scope.webp" width="96" height="96" alt="scope">
<img src="web/viz/icons/led.webp" width="96" height="96" alt="led">
<img src="web/viz/icons/waterfall.webp" width="96" height="96" alt="waterfall">
<img src="web/viz/icons/radar.webp" width="96" height="96" alt="radar">
<img src="web/viz/icons/vu.webp" width="96" height="96" alt="vu">
<img src="web/viz/icons/lissajous.webp" width="96" height="96" alt="lissajous">
<img src="web/viz/icons/ripples.webp" width="96" height="96" alt="ripples">
<img src="web/viz/icons/speaker.webp" width="96" height="96" alt="speaker">
<img src="web/viz/icons/sand.webp" width="96" height="96" alt="sand">
<img src="web/viz/icons/bars.webp" width="96" height="96" alt="bars">
<img src="web/viz/icons/mirror.webp" width="96" height="96" alt="mirror">
<img src="web/viz/icons/dots.webp" width="96" height="96" alt="dots">
<img src="web/viz/icons/bands3.webp" width="96" height="96" alt="bands3">

</details>

## Quick start

**Prebuilt**: grab the archive for your platform from [Releases](https://github.com/hktalent/mplay/releases). macOS builds are ad-hoc signed — right-click → Open on first launch.

**From source** (Go 1.26+):

```bash
git clone https://github.com/hktalent/mplay.git && cd mplay
./scripts/build.sh                  # produces bin/mplay (web/ already embedded)
./bin/mplay -media ~/Music -open    # http://127.0.0.1:8737
```

**Desktop shell / packaging** (needs `urlbox`):

```bash
./scripts/desktop.sh                # build + loopback server + urlbox window
./scripts/package.sh                # 5 server targets → dist/
./scripts/package-desktop.sh        # three desktop packages (MPlay.app on macOS)
```

**Docker**:

```bash
docker build -f packaging/Dockerfile -t mplay .
docker run -p 8737:8737 -v ~/Music:/media mplay
```

**Common setups**: LAN — `-addr :8737 -lan`; public — behind nginx and **always set an access token**; DLNA — listen on `0.0.0.0:<port>`; Subsonic clients — `http://<host>:8737`. systemd/nginx templates live in `packaging/` (nginx must disable `proxy_buffering` for `/media` and raise its timeouts).

## Configuration

`~/.config/mplay/config.json` (or `-config`), cache in `~/.cache/mplay` (`library.json`, `lyrics/`, `subtitles/`, `covers/`, `transcode/`, `playlists.json`, `favorites.json`…). All plain JSON — copy the directory to back up or migrate.

| Key | Default | Meaning |
| --- | --- | --- |
| `mediaDirs` | `~/Music` etc. | Shared media directories |
| `authToken` | empty | Access token, **required for public hosting** |
| `allowLan` | false | Allow LAN access |
| `language` | `en` | `en` or `zh-CN` |
| `enableLRCLIB` / `enableKugou` / `enableNeteaseSource` | true / true / false | Lyric sources |
| `autoCacheLyrics` / `writeSidecar` | true / true | Background lyric cache / write `.lrc` on hit |
| `acoustidKey` | empty | Enables AcoustID fingerprinting (needs `fpcalc`) |
| `peers` | [] | Same-token peers `{name,url}` |
| `dlna` / `dlnaName` | true / empty | DLNA switch and display name |
| `keepAwake` | false | macOS keep-awake (caffeinate; screen stays on, no lid-close sleep on AC) |
| `aiIdentify`, `aiBaseUrl`, `aiModel`, `aiApiKey` | — | Optional OpenAI-compatible identification |

CLI: `-addr`, `-media` (repeatable), `-lan`, `-desktop`, `-open`, `-config`, `-cache`, `-no-scan`, `-version`. Env: `MPLAY_ADDR`, `MPLAY_MEDIA` (`:`-separated), `MPLAY_LAN`, `MPLAY_TOKEN`, `MPLAY_PEERS`, `MPLAY_NODE_NAME`, `MPLAY_JAMENDO_CLIENT_ID`, `MPLAY_OS_API_KEY`, `MPLAY_URLBOX`, `MPLAY_TRACE=1`.

## HTTP API

The web UI is its first client; the full list is in `docs/RELEASE_NOTES.md`.

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/api/health`, `/api/version`, `/api/stats` | Health, version, stats |
| GET/POST | `/api/config` | Read/write config (secrets reported as booleans) |
| GET | `/api/library?q=&kind=&filter=&sort=&limit=` | Library (paged, filtered) |
| POST | `/api/library/scan`, `/api/library/probe`, `/api/library/missing/clear` | Rescan, probe unplayable files, drop them from the index |
| GET | `/media/{id}`, `/cover/{id}` | Media stream (Range), cover |
| GET | `/api/lyric/{id}`, `/api/lyric/{id}/candidates`, `/api/remote/lyric` | Lyrics and candidates |
| GET | `/api/search?q=&page=&pageSize=`, `/api/search/lyrics` | Online track search: 1000 per source, merged/deduped, playable-only, paginated 20 (auto-caches page); lyric-fragment search |
| GET | `/api/charts`, `/api/trends`, `/api/stats/top`, `/api/stats/downloads` | Merged charts, 5-day search trends, most-played, most-downloaded |
| GET/POST | `/api/harvest/status`, `/api/harvest/run` | Nightly hot-keyword prewarm status / manual trigger |
| POST | `/api/stats/play` | Record a play for the leaderboard |
| GET/POST/DELETE | `/api/playlists`, `/api/favorites`, `/api/smartlists` | Playlists, favorites, smart lists |
| GET/POST | `/api/scrape/status`, `/api/track/{id}/scrape`, `/api/library/scrape` | MusicBrainz/AcoustID scraping |
| GET | `/api/transcode/{id}`, `/api/dlna/status` | Transcoding, DLNA status |
| GET/POST | `/rest/{method}?f=json` | OpenSubsonic (read/write) |
| GET (WS) | `/api/events?token=` | `hello`, `library-scan`, `chat-state` |

With `authToken` set, `/api`, `/media` and `/cover` accept `X-Mplay-Token`, `?token=` or the `mplay_token` cookie.

## Security

- No path traversal: `{id}` is a hash computed at scan time and resolved through the index before `os.Open`; request strings never reach a path. Static assets are `go:embed` + `path.Clean`.
- Without a token only "directly local" requests pass (loopback peer, no forwarding headers, same-site `Sec-Fetch-Site`), so a reverse proxy can't make the internet look local.
- Write endpoints check same-origin `Origin` (CSRF). Custom sources, AI endpoints and downloads are validated on every outbound request and every redirect hop, refusing private/loopback/link-local targets.
- Non-local reads redact `path`/`dir`/`configPath`. For public hosting, set a token and don't paste `token=` links into chats (nginx logs the full URL).

## Known limits

- **"Listen together" is presence-only today**: who is on the same track and how many, gossiped over P2P (3-hop TTL). No text messages, no private chat.
- Playback depends on browser codecs: `.mkv/.avi/.wmv` mostly won't play in the browser (the player offers a server-transcode button); prefer `.mp4/.webm` on the web, or hand files to the system player in the desktop app.
- Playable online sources are official previews (Apple 30 s) and public-domain/CC audio (Internet Archive, Jamendo, custom sources) — no full third-party catalogue tracks are shipped.
- Lyric-fragment search relies on the local full-text index plus NetEase metadata (titles/artists/pages only, no audio); NetEase is IP-rate-limited and off by default.
- DLNA delivers without live transcoding; point the renderer at the transcode URL when it can't decode the original.
- AcoustID needs `fpcalc` and a key; without them the scraper falls back to tag search and `/api/scrape/status` reports `fpcalc:false`.
- Scraped covers come from Cover Art Archive, which redirects image bytes to `archive.org`; when that host is unreachable the background attempt is dropped and the list falls back to the letter icon.
- Chromecast is deliberately out of scope: it needs the Google Cast SDK (blocked by `script-src 'self'`) and an HTTPS sender.

## Layout & maintenance

`main.go` wires startup/listeners/signals; `internal/config` config; `internal/media` scanning, tags, filename parsing, covers, Range; `internal/lyrics` parsing and sources; `internal/music` online sources; `internal/identify` title recognition; `internal/netguard` SSRF checks; `internal/server` routes and API (`peer.go`/`chat.go` are P2P and listen-together); `internal/dlna` UPnP; `web/` front end.

Maintenance: footer links come only from `site-links/links.json` (then run `python3 site-links/sync.py --only mplay`, never hand-edit `web/footer.js`); bumping the version means `var version` in `main.go` plus the `?v=` cache string in `web/index.html`; self-check with `gofmt -l`, `go vet ./...`, `go test ./internal/...`, `node --check web/*.js`.
