# mplay · Your media, anywhere

**English** | [简体中文](README.zh-CN.md)

[![ci](https://github.com/hktalent/mplay/actions/workflows/ci.yml/badge.svg)](https://github.com/hktalent/mplay/actions/workflows/ci.yml)
[![release](https://github.com/hktalent/mplay/actions/workflows/release.yml/badge.svg)](https://github.com/hktalent/mplay/actions/workflows/release.yml)
[![license](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
<img width="800"  src="https://github.com/user-attachments/assets/df8b8341-875b-4e41-a3e8-9f85d0b1d979" />


Download builds: [Releases](https://github.com/hktalent/mplay/releases) — macOS universal (Intel + Apple Silicon), Linux x64, Windows x64. Unpack and run.

A local-first audio/video player: scan your media folders → match lyrics and subtitles from filenames and tags → keep them in sync line by line during playback.
**One frontend codebase serves both the website (m.51pwn.com) and the macOS / Linux / Windows desktop bundle (urlbox shell).**

```
┌──────────────┐   HTTP(loopback) ┌─────────────────────────────┐
│ urlbox window│ ───────────────▶ │  mplay single binary (Go)    │
│ or browser   │◀──── same UI ─── │  go:embed web/ · zero CGO    │
└──────────────┘                  │  library index / ID3·FLAC·MP4│
                                  │  LRC·SRT·VTT·ASS parsing     │
                                  │  LRCLIB·Kugou·NetEase(opt)   │
                                  │  OpenSubtitles               │
                                  └─────────────────────────────┘
```

## Capabilities

**Playback**
- Local audio and video: MP3/FLAC/M4A/AAC/OGG/OPUS/WAV/APE… and MP4/MKV/WEBM/MOV/AVI…
- HTTP Range streaming (scrubbing video, play-while-loading), cover art read from tags and cached
- Play queue, previous/next, ±10s, speed, volume, fullscreen, mini player bar
- **Playlists (v1.9.0)**: build them from the library (multi-select, drag, right-click), import the macOS Music app library or XML/M3U, then play a whole list or start from any row — see "Playlists, sound shaping, and karaoke lyrics" below
- **Lock-screen and media keys / OpenSubsonic / transcoding / smart lists / gapless / online tagging / desktop lyrics (v3.4.1)**: `navigator.mediaSession` gives the OS media panel, headphones and keyboard keys a working play/pause/next/prev/seek with title, artist, album and 512×512 art. Third-party Subsonic clients can point at `GET|POST /rest/{method}` (JSON by default, `f=xml` for XML, `openSubsonic:true`) — browsing, search, cover art, stream, download, scrobble, star/unstar, rating, playlist editing and play-queue sync are all implemented. Token auth (`t`+`s`) works once the account sets a Subsonic-only password (`POST /api/auth/subsonic`, AES-GCM at rest) — the main password stays a pbkdf2 hash. `GET /api/transcode/{id}?format=mp3|aac|opus&br=` streams through the local ffmpeg (4 concurrent, 429 when busy) and the player offers a "transcode and play" button whenever the browser chokes on a file. Smart lists store rules, not snapshots (14 fields, 10 operators, all/any, 9 sort orders) and are editable/previewable from the ⚡ panel. Gapless preloads the next track and swaps the element on `ended`; crossfade 1–12 s lets two tracks overlap, with the EQ/space chain rewired onto the promoted element so the tone does not jump. Online tagging queries MusicBrainz (optional AcoustID fingerprint) but only writes after you pick a candidate. The lyric page can pop out a desktop lyric window that both follows and controls playback.
- **Simple accounts, per-user favorites and libraries (v3.4.0)**: with nobody registered mplay stays single-user (open and listen); the first account becomes the admin, and after that every user gets a private favorites list, playlists and resume positions — no cross-talk. Login is an HttpOnly `mplay_session` cookie (45 days) so the frontend never handles a token. Beyond the shared scan folders, each account can add its own private directories, which nobody else (and no anonymous request) can list, search or fetch — `/media/{id}` and `/cover/{id}` are checked too.
- **Batch tags / batch rename / duplicate detection (v3.4.0)**: the 🛠 button opens library tools — filter up to 500 tracks, tick them, then rewrite title/artist/album/album artist/year/genre/comment in one go (with `{artist}{title}…` templates and an "only fill empty fields" switch). MP3 goes through a frame merge that replaces only the named frames, keeping USLT lyrics and APIC covers; FLAC rebuilds its Vorbis comment block. Rename follows a template, creates sub-folders, reports conflicts up front and carries `.lrc` sidecars along. Duplicates are grouped by size + title + duration with a suggested keeper and the reclaimable size; cleanup moves files to `<cache>/trash/<timestamp>/`. Every write can be previewed with `dryRun` first.
- **Paged library list**: the page loads 300 tracks at a time; a "Load more" button at the bottom (or just scrolling near the end) pulls the next page, so a library of a few thousand tracks is fully reachable instead of being cut off at the first few hundred
- **"Rescan" now waits for the scan to actually finish**: the button polls the scan status, then refreshes and reports what changed — if new files were found the list switches to Newest first so they are on screen immediately
- **Tokens are entered in Settings (v1.8.3)**: no pop-ups even on a token-protected instance. When a token is missing, a banner appears with an "enter token" button that jumps to Settings → Access & runtime; "token for this browser" is kept in `localStorage` and attached to every request, while "server access token" is the actual server setting.
- **Search looks in your library first (v1.8.2)**: the "songs" mode of the top search box lists local hits first (playable, with "show all in the library"), then online sources; only when neither has anything does it say "nothing found" — with a rescan button right there.
- **Fuzzy search in the current list and the play queue**: the library toolbar box filters the loaded list as you type (no server round-trip), accepts several words in any order, and tolerates gaps — `周稻` finds 周杰伦 · 稻香. Enter widens the same query to the whole library; the play queue (More actions → Play queue) has the same search, and clicking a row jumps straight to that track
- **One library across machines (v1.7.0)**: two or more mplay instances that share the same access token can be linked (`Settings → Across instances`). The list then becomes the union of both libraries — songs that only exist at home are tagged with the peer's name — and pressing play on one of those streams it **from the machine that has the file**. An `https` peer is fetched by the browser directly (no bandwidth on the machine you are browsing); a LAN-only `http` peer is proxied through that machine. When the peer drops, its rows go grey and say so instead of failing silently.
- **Online count and P2P sharing, always on (v2.2.8)**: the top bar shows `online 2 · 2 sharing`. Every instance always shares its library with the others holding the same token, so anyone can see what you have and play it with one click. Imported playlist tracks that live outside the scanned media folders are pinned into the library and shared too. Snapshots are de-duplicated by title + artist + file size + kind, and importing a duplicate pins the list entry to the existing track instead of adding a second row, so the same song on several machines or in both a scan folder and an import path appears once. Peer lists spread **one hop**: if A knows B and B knows C, A sees C too.
- **Repeat modes (v1.6.2)**: one button on the player bar (and on the mini bar) cycles Repeat all → Repeat one → Play through, no repeat; the choice is remembered per browser, `R` cycles it from the keyboard, and a toast names the mode you landed on. Repeat one highlights orange with a small "1" badge, no-repeat dims the icon. Manual previous/next always moves on — only a track ending on its own follows the mode (last track stops in no-repeat, replays in repeat-one, wraps to the first track in repeat-all)
- Volume lives on the same row as the progress bar (mute button + percentage), adjustable at any width; `M` to mute, `↑/↓` in 5% steps
- **Current lyric line always visible** just above the progress bar: the line being sung (plus translation), with dedicated text for intro/interlude and for instrumental tracks; on the library page the mini bar uses that line instead of the artist name
- **The minimized (mini) bar is a full player**: after you switch to library/search, the bar floating at the bottom has a volume slider, previous, play/pause, next, plus a 12-bar mini spectrum; clicking the cover or title returns to the player page. Skipping tracks from the mini bar does not yank you back to the player page.
- **Audio visualization**: a spectrum strip under the player area driven by WebAudio `AnalyserNode` (48 bars, low frequencies get more bins, peaks decay smoothly); while playing, the cover, type size and background glow breathe gently. Since v1.9.0 the style is switchable (bars / mirror / dots / three bands) and the analyser is tapped after the EQ, so the strip shows what you actually hear
- Drag a local file into the page to play it (not written to the library; a sibling `.lrc/.srt` is picked up too)

**Lyrics / subtitles**
- Match order: same-name lyric/subtitle file → embedded tags (ID3 USLT/SYLT, FLAC, MP4) → local cache → LRCLIB → Kugou → NetEase (off by default) → same-title borrowing → (video) OpenSubtitles
- Instrumental tracks are marked, not force-matched: when the lyric library says there is no lyric (Kugou returns "instrumental, enjoy"), the track is marked "no lyrics, instrumental", excluded from lyric counts and never retried in a loop
- Parses LRC (including `[offset:]`, multiple timestamps, enhanced per-word `<mm:ss.xx>`), SRT, VTT, ASS/SSA
- Bilingual merge: same-timestamp lines / two files with complementary languages / two-line SRT → primary line + translation line
- Encoding detection: UTF-8 BOM / UTF-16 / strict UTF-8 / GB18030 fallback (legacy Chinese lyrics do not turn into mojibake)
- Per-word highlight, click-to-seek, ±0.1s manual sync, large-type mode, export LRC, manual import
- **One-click collection play + Kuwo crawler (v2.1.1)**: each library stat tile (all / audio / with lyrics / missing lyrics) has a ▶ that turns the whole collection into the queue. A background crawler walks kuwo.cn search results and appends title/artist/album/duration to JSONL shards capped at 30 MiB each, with cross-restart dedupe — start/stop/status live in Settings.
- **Volume to 500% and a real sound chain (v2.1.0)**: the slider goes to 500%; above 100% the extra gain runs through WebAudio and a limiter (cross-origin tracks stay at 100%). A global "Sound & spectrum" panel holds EQ, LUFS, multiband compression, exciter, gate, stereo widening and the spectrum style, and the spectrum is redrawn as a neon canvas with glow, reflections and peaks. Double-click it to cycle styles.
- **Kuwo as an online source (v2.0.0)**: besides the existing sources, results from `kuwo.cn` are full-length mp3s (not 30-second previews). Each result points at the local `/api/kuwo/stream/<rid>` endpoint, which resolves the signed URL on demand and 302s to it — an expired link never breaks tomorrow's playback
- **Searches are stored forever and shared with everyone (v2.0.0)**: one successful search is written to `cache/search-cache.json`, surviving restarts and browsers. Peers on the same token sync both ways: a fresh search is pushed (best-effort) to every online instance, and peers only read their cache, never hitting the internet. Entries are invalidated by a fingerprint of the search pipeline (source switches, Jamendo ID, custom source URLs), not by time
- **Favorites, downloads and "which lists hold this song" (v2.0.0)**: heart a track from a library row, a search card or the player. Online tracks get a download button; the file lands on disk with ID3 tags (title/artist/album/year/cover/KUWO_RID) and enters the library immediately, and an identical title+artist already in the library is reused instead of duplicated. The list icon opens every playlist with add/remove per row, plus inline creation of a new one
- **KTV mode (v1.9.0)**: characters light up one by one, real per-character timing when the lyric has it
- Video subtitles rendered over the picture (Chinese primary line + translation line), font size follows the window

**Search**
- Online song search: Apple previews (official 30s), Internet Archive (public domain / CC, full playback), Jamendo (optional), **custom source plugin** (one line of JSON to plug in your own API)
- Reverse lookup by a lyric fragment: local full-text lyric index (jumps straight to that timestamp) + NetEase lyric search (metadata only) + lyric-library title matching

**Library**
- Four headline numbers: **all / audio / with lyrics / missing lyrics** — click one to filter (definitions in "The four library numbers" below)
- Toolbar "Open local folder": on a machine with a GUI it pops the **native directory picker** (macOS `choose folder` / Linux zenity·kdialog / Windows FolderBrowserDialog); the chosen folder is added to `mediaDirs` and scanned immediately, existing folders are not added twice
- Headless web deployments (systemd / containers / remote) fall back to the browser's directory picker: audio/video inside that folder are pushed into the play queue **temporarily**, not into the library (a browser cannot hand over real paths, so it cannot scan your disk for you)
- A single file can still be dragged into the window to play, without touching the library

**Page**
- Header / footer are `position: fixed` and always visible; body and overlays reserve space via `--header-h / --footer-h` in real time
- Footer links come from the single `site-links` data source (`python3 site-links/sync.py` generates it; never hand-edit `web/footer.js`)
- English by default, Chinese optional (Settings → Language), `?lang=` link override — see "Language (v1.5)" below
- Mobile: at 390px the header splits into two rows and the player bar wraps

## Playlists, sound shaping, and karaoke lyrics (v1.9.0)

- **Playlists live in the library, not in the browser**: `GET/POST /api/playlists`, stored as one JSON file under the cache dir (`playlists.json`, atomic temp-file + rename; a corrupt file is copied aside as `.broken` and treated as empty). A stored track is matched back to the library by id → absolute path → title+artist score, so an imported list keeps playing after a rescan changes ids. Duplicates are rejected by the same id or the same title+artist.
- **Import from the macOS Music app** (`Import from Music`): AppleScript walks `every user playlist` read-only, with a 20-second timeout. Without macOS automation permission the toast names the exact switch (System Settings → Privacy & Security → Automation) and the fallback: Music → File → Library → Export Library… then import that XML. A plain **XML / M3U** picker sits next to it, and a list imported from a file takes the file name (`周杰伦.m3u` → 周杰伦). Re-importing a same-named list updates it in place instead of creating a twin.
- **Normal playlist building**: "New playlist"; or ⌘/Ctrl-click (Shift-click for a range) tracks in the library — a floating bar shows how many are picked — then "Add to playlist"; or drag the selection onto the dock that slides up listing every playlist; or right-click a track → "Add to playlist…". Dropping an `.m3u/.xml` file on a playlist imports it.
- **Play the whole list, or from any row**: the play button on a card queues every playable track in list order; clicking any row starts there and keeps the rest of the list as the queue. Rows that are not in the library are struck through and skipped rather than breaking playback.
- **"N listening" per track**: a playing client heartbeats `POST /api/listen` every 15 seconds; the player shows `1 listening` / `2 listening` (Chinese: `1 人在听`) and the number falls back when a client stops or goes quiet for 45 seconds. It counts browsers/devices listening to that track, not plays.
- **Three-band EQ (−12…+12 dB)**: low shelf 220 Hz / peaking 1.1 kHz Q 0.9 / high shelf 4.2 kHz, each with a slider plus a number box (typing `6.5` works; values clamp to ±12 and snap to 0.5). Edits apply live to the track already playing, and one button zeroes all three. Stored per browser.
- **Space effects**: `off` (dry), `room` (studio near field), `ktv` (short reverb + slap echo), `hall`, `mall`, `square`, `stadium`. The impulse response is synthesised locally (seeded noise × exponential decay + three early reflections), so no sample is downloaded; wet/dry crossfades, and KTV adds a feedback delay on top.
- **Spectrum styles**: `bars` (default), `mirror` (grows up and down from the centre), `dots`, and `bands3` — one block each for low / mid / high with labels, reading the same analyser (bins split at 18% and 62%).
- **KTV lyrics**: a `KTV` button in the lyrics footer splits every line into single-character spans that light up one by one — real per-character timing when the lyric carries enhanced `<mm:ss.xx>` tags, otherwise an even split between the line's start and end. Unsung characters stay dim and the character being sung takes the accent glow.

Two honest limits: EQ and space effects only touch streams served by the same instance (same-origin library media) — a peer stream that redirects to another host is played directly and left unmodified, because feeding a cross-origin 302 into WebAudio would mute it; and the KTV sweep is as precise as the lyric file, so a plain LRC lights up evenly rather than following the singer exactly.

## Language (v1.5)

The UI ships **English by default**, with Simplified Chinese available as an alternative — the same frontend, no separate build.

- **Switch**: Settings → Language → `English` / `简体中文`. The choice is stored in `localStorage` and written to the server config (`language`), so other browsers and devices follow it.
- **Link override**: `?lang=en` / `?lang=zh` wins over the stored choice — handy for sharing a Chinese or English entry link.
- **Config field**: `language` = `en` (default) or `zh-CN`; `POST /api/config {"language":"zh-CN"}` flips it server-side.
- **How it works**: `web/i18n.js` holds a 691-entry phrase table keyed by the Chinese source text; `T()` replaces the longest matching phrase when the language is English, `MPI.localizeDOM()` translates the static markup in `index.html` once at boot. Content (titles, artists, lyrics, file paths) is never translated — only interface copy.
- **Server messages**: API errors are Chinese on the wire and pass through the same phrase table, so toasts and empty states come out English too.

## Across instances (v1.7.0)

Two machines, one library. The home machine holds the full collection; the public one (say `m.51pwn.com`) only holds a slice. Point one at the other and the outdoor client plays home's files without copying them anywhere.

**Setup** (either side can be the "hub"; links are one-way unless you add both):

```bash
# Same token on both machines — that token *is* the trust relationship.
MPLAY_TOKEN='one-long-secret' ./mplay -media /srv/media
# On the public box: peers, one per line, name=url
MPLAY_PEERS='家中=https://home.example.com:8737' ./mplay -media /srv/media
```
Or in the UI: Settings → **Across instances (same access token)** → one `name=url` per line → Save and refresh now. `MPLAY_NODE_NAME` (or the "This node's name" field) is what the other side shows as the source label.

**What happens on play**

1. Every 45 s each instance pulls `GET /api/peer/snapshot` from its peers, authenticated with the shared token. A wrong token is reported as "token mismatch", not as an empty library.
2. `/api/library` merges local + peer entries. A song present on both sides appears **once**, as the local copy (matched on title + artist + size, so different takes or bitrates are not folded together).
3. Clicking a peer-only song hits `/media/p<first 8 of the peer instance id>-<peer item id>`:
   - peer URL is `https` → `302` to `https://peer/media/<id>?token=…`; the browser talks to that machine directly, Range requests and all, so the public box spends no bandwidth;
   - peer URL is `http` (typically a LAN box) → proxied through the current instance with Range/`206` preserved, because the page's CSP only allows external `https` media sources.
4. Covers, `/api/track/<id>`, lyrics and lyric search follow the same split: covers redirect, the rest proxy. Track metadata is answered **from the peer snapshot**, never by replaying the peer's `/api/track`, so an absolute path from the peer cannot leak to a public browser.
5. Peer offline → its rows stay visible but greyed with `⚠`, and clicking one shows "「家中」is offline and there is no local copy" instead of a mysterious playback failure. The last snapshot is kept, so the list does not blink empty.

**When a direct connection fails**: a peer's song is normally fetched by the browser straight from that machine (an `https` 302, so this box spends no bandwidth). If the browser cannot play it (untrusted certificate, peer only on a private network, a WAF eating the query string), the page retries once with `?relay=1` and the current machine relays the stream, saying "relaying through this machine instead". **Check whether peers can stream** in Settings walks both steps — can the snapshot be pulled, does the first track return 1 KB — and prints where it broke.

**Deliberate limits**: peers come only from configuration plus the one-hop list a peer announces about itself; announced addresses must be http/https, link-local (169.254/fe80) and 0.0.0.0 are dropped, at most 32 are kept, they expire after 10 minutes without being re-announced, and they are never re-announced (so a chain cannot grow without bound); the library is a union, not a mirror (nothing is downloaded or cached locally); lyric *files* and covers are not cached on the public side; a peer must set a token, otherwise it rejects the request by design (see the security model).

## Fuzzy search (v1.6)

Two places where you search **inside a list you already have**, instead of going to the online search page:

- **Library toolbar box**: filters the currently loaded list on every keystroke — purely client-side, so there is no request per letter; the counter reads `Showing 12 / 584`. Press Enter and the same query runs against the whole library on the server (that is when the `Whole library: …` chip appears, click it to clear). Esc or the native ✕ clears it.
- **Play queue**: More actions → Play queue lists everything in the current queue with its real position, duration and a highlight on what is playing; the box on top searches it the same way, and clicking a row jumps to that track without disturbing the queue order.

Matching rules (identical in Go and JS, so the local filter and the server search agree):

1. The query is split on spaces and **every word must hit** — order and field boundaries do not matter (`稻香 周杰伦` = `周杰伦 稻香`).
2. A word hits as prefix > substring > "loose": its characters appear in order with at most 6 characters in between (`周稻` → `周杰伦 - 稻香`).
3. Hits are ranked by that score; ties keep the sort order you picked in the dropdown.

## Quick start

### Web / server

```bash
cd /Users/51pwn/MyWork/mplay
./scripts/build.sh                 # produces bin/mplay (frontend already embedded)
./bin/mplay -media ~/Music -open    # defaults to 127.0.0.1:8737
```

Then open `http://127.0.0.1:8737`. In "Settings" you can add media folders, toggle lyric sources, set an OpenSubtitles key, define custom sources and an access token.

Server deployment (public-facing):

```bash
./bin/mplay -addr :8737 -media /srv/media
# or systemd / Docker, see packaging/
```

### Desktop

```bash
./scripts/desktop.sh               # = build + start server locally + open the urlbox window
```

- Desktop mode binds the loopback address only, and steps to the next port if one is taken (up to 10)
- urlbox lookup order: `MPLAY_URLBOX` → PATH → next to the binary → `~/MyWork/urlbox/target/release` → `/usr/local/bin`, `/opt/homebrew/bin`
- If urlbox is missing it falls back to the system browser instead of failing to start
- Desktop adds three abilities: **reveal in Finder/Explorer**, **open in the system player**, and system-level fullscreen
- Desktop builds can **self-update**: ~20 seconds after launch, and every 6 hours, mplay checks the latest GitHub release, downloads the right platform package in the background, verifies `SHA256SUMS`, and probes the downloaded `mplay -version` before accepting it. Settings → Version updates shows when it is ready: restart now, or let it install silently when you quit. Only the mplay binary changes; library, config and cache are untouched. Server/container builds are excluded, and `POST /api/update` is loopback-only, so a remote request can never overwrite a running process.

### Packaging for three platforms

```bash
./scripts/package.sh               # server/web build: dist/mplay-<ver>-{os}-{arch}.* (5 targets)
./scripts/package-desktop.sh       # desktop build: mplay + urlbox + double-click launcher; macOS also gets MPlay.app
```

- The server package is **a single executable** (frontend embedded): double-click `mplay.exe` on Windows, `./mplay -open` on macOS/Linux
- The desktop package needs `urlbox` first: `MPLAY_URLBOX=/path/to/urlbox ./scripts/package-desktop.sh`
- Desktop bundle layout: `bin/mplay` + `bin/urlbox` + `start-mplay.{sh,command,cmd}` + `使用说明.txt`; macOS additionally gets an ad-hoc signed `MPlay.app`

### Automated releases (GitHub Actions)

`.github/workflows/release.yml` — push a tag and it builds the three desktop bundles plus the server packages and publishes a Release:

```bash
git tag v1.0.1 && git push origin v1.0.1
```

| Artifact | Contents |
| --- | --- |
| `mplay-desktop-<ver>-macos-universal.zip` | contains `MPlay.app` (mplay + urlbox lipo'd into a universal binary) |
| `mplay-desktop-<ver>-linux-x64.tar.gz` | `./start-mplay.sh` |
| `mplay-desktop-<ver>-windows-x64.zip` | `start-mplay.cmd` |
| `mplay-<ver>-{darwin,linux}-{amd64,arm64}.tar.gz`, `mplay-<ver>-windows-amd64.zip` | server/web single file |
| `SHA256SUMS` | checksums |

CI builds `urlbox` with `cargo build` on the spot (Linux installs the webkit2gtk dependencies), so the window shell in all three desktop bundles matches upstream.
Manual run: Actions → release → Run workflow (version number optional, draft optional).

`.github/workflows/ci.yml` — on every push: `gofmt` check, `go vet`, `go build`, frontend `node --check`, script `bash -n`, then boots the server once for an HTTP smoke test.

## Supported environments

### Runtime

| Form | Platforms | Requirements |
| --- | --- | --- |
| Server / web | macOS (Intel / Apple Silicon), Linux amd64 / arm64, Windows amd64 | **Single file, zero CGO**: no Go runtime, no database; unpack and run |
| Desktop | macOS universal bundle (`MPlay.app`), Linux x64, Windows x64 | "Open local folder" uses the native dialog: macOS `osascript`, Linux `zenity` or `kdialog`, Windows PowerShell; without a GUI session the frontend falls back to the browser picker. Also needs a `urlbox` window shell: Linux requires system `webkit2gtk` (wry dependency, install `libwebkit2gtk-4.1-0` on Debian/Ubuntu), Windows requires the WebView2 runtime (usually present on Win10/11); macOS builds are ad-hoc signed, so the first launch needs right-click → "Open" |
| Browser access | Modern Chrome / Edge / Firefox / Safari | Playback relies on the browser decoder: `.mkv/.avi/.wmv` mostly will not play, prefer `.mp4/.webm` on the web; the desktop build can fall back to "open in system player" |
| Mobile | Phone browser hitting the same address | At 390px the header splits into two rows and the player bar wraps; protect it with `MPLAY_TOKEN` when exposed via `-lan` or a reverse proxy |

### Build environment (when compiling yourself)

- **Go 1.26+** (`go.mod` declares `go 1.26.0`), cross-compile with `CGO_ENABLED=0`; `./scripts/build.sh` produces a binary for the current platform in one command.
- Packaging scripts: `bash` + `zip`/`tar`; the desktop bundle additionally needs a **Rust toolchain** (`cargo build --release` for `urlbox`).
- Zero frontend build: `web/` is plain HTML/CSS/JS embedded through `go:embed`; CI only runs `node --check` for syntax (Node 20+).
- Regenerating the footer needs `python3` (`site-links/sync.py`).

### Network and privacy

- Lyric matching talks to `lrclib.net`, `songsearch.kugou.com` / `krcs.kugou.com` / `lyrics.kugou.com`; all traffic honours the system proxy (`HTTP(S)_PROXY`). **Fully offline still works**: same-name lyrics, embedded lyrics, cached lyrics and decided conclusions all live locally.
- No audio upload by default: only title/artist/duration/filename leave the machine. With `aiUploadAudio` enabled, the first 6 MB of a clip is uploaded only when *you* manually identify one track.
- Data stays local: config in `~/.config/mplay/config.json`, cache in `~/.cache/mplay` (`lyrics/`, `subtitles/`, `covers/`, `library.json`). No cloud account, no telemetry.

## Flags and environment variables

| Flag | Description |
| --- | --- |
| `-addr` | Listen address, `127.0.0.1:8737` or `:8737` |
| `-media` | Media folder, repeatable |
| `-desktop` | Desktop mode (loopback only + launch urlbox) |
| `-open` | Open in the system browser after start |
| `-lan` | Allow LAN access |
| `-config` / `-cache` | Config file / cache directory |
| `-no-scan` | Skip the initial scan |
| `-version` | Print version |

Environment: `MPLAY_ADDR`, `MPLAY_MEDIA` (`:`-separated), `MPLAY_LAN`, `MPLAY_JAMENDO_CLIENT_ID`, `MPLAY_OS_API_KEY`, `MPLAY_TOKEN`, `MPLAY_URLBOX`, `MPLAY_TRACE=1` (debug log).

Config file: `~/.config/mplay/config.json`; cache: `~/.cache/mplay` (`lyrics/`, `subtitles/`, `covers/`, `library.json`).

Lyric-related settings:

| Field | Default | Description |
| --- | --- | --- |
| `enableLRCLIB` | true | LRCLIB source toggle (Settings → "Lyrics & subtitles") |
| `enableKugou` | true | Kugou source toggle (best coverage for Chinese internet singers and covers) |
| `enableNeteaseSource` | false | NetEase source toggle (easily 405-rate-limited per IP, off by default) |
| `language` | `en` | UI language: `en` or `zh-CN` |
| `autoCacheLyrics` | true | Cache lyrics in the background after a scan |
| `writeSidecar` | true | Write a same-name `.lrc` next to the media file on a hit; only when the file does not exist, never overwriting your lyrics |

## HTTP API (the frontend is its first client)

| Method | Path | Description |
| --- | --- | --- |
| GET/POST | `/rest/{method}[.view\|.api]?f=json` | OpenSubsonic layer (`ping`/`getArtists`/`getAlbumList2`/`search3`/`stream`/`download`/`getCoverArt`/`scrobble`…); drop `f=json` for XML |
| GET | `/api/transcode/status` | ffmpeg probe: `available/path/formats/maxLive/cacheFiles/cacheBytes/cacheLimit/range` |
| GET | `/api/transcode/{id}?format=mp3\|aac\|opus&br=&ss=` | Transcode stream (4 concurrent, 429 when busy). Cached on disk by `id+size+mtime+format+br`, cache hits support Range |
| GET/POST | `/rest/star` `/rest/unstar` `/rest/setRating` | Star / unstar (repeatable `id`, also `albumId`/`artistId`) and rate 0–5, per account |
| GET/POST | `/rest/createPlaylist` `/rest/updatePlaylist` `/rest/deletePlaylist` | Create (or update when `playlistId` is given), rename / remove by index / append, delete |
| GET/POST | `/rest/savePlayQueue` `/rest/getPlayQueue` | Store and restore the client's play queue (`id[]` + `current` + `position`) |
| GET/POST | `/api/auth/subsonic` | Set or clear this account's Subsonic-only password (AES-GCM at rest) so `t`+`s` token auth works |
| GET | `/api/dlna/status` `GET /dlna/desc.xml` `GET /dlna/state` | DLNA health, UPnP device description, and who is currently casting what |
| GET/POST | `/api/smartlists` | Smart lists: list (with `count/total`) / create `{name,match,sort,limit,reverse,rules[]}` |
| GET/POST/DELETE | `/api/smartlists/{id}` | Detail (`?preview=0` skips rule evaluation) / rename or replace / delete |
| GET | `/api/scrape/status` | Tagging availability: `musicbrainz/fpcalc/acoustid` |
| POST | `/api/track/{id}/scrape` | Scrape one track `{mode:tags\|fingerprint\|auto,apply,pick}`; `apply` defaults to false (search only) |
| POST | `/api/library/scrape` | Batch `{ids?\|limit?,onlyMissing,apply}`, max 10 tracks per call |
| GET | `/api/health`, `/api/version` | Health check, version |
| GET/POST | `/api/config` | Read/write config (secrets are returned as booleans only) |
| GET | `/api/library?q=&kind=&filter=&sort=&limit=` | Library; `filter=lyric|nolyric|pending|instrumental`, `kind=audio|video`; an entry's `noLyric` means "confirmed no lyrics (instrumental)" |
| POST | `/api/library/scan` | Rescan |
| GET/POST | `/api/chat` | Same-track chat presence: `GET ?track=&cid=` returns `{trackId,count,self}`; `POST {trackId,cid,active}` toggles and broadcasts `chat-state` over `/api/events` |
| GET (WS) | `/api/events?token=` | WebSocket: `hello`, `library-scan`, `chat-state` |
| POST | `/api/track/{id}/identify` | Identify one track (body `apply/audio/fetchLyrics`) |
| POST | `/api/library/identify` | Batch-identify unmatched tracks (body `limit/onlyMissing/apply`) |
| POST | `/api/ai/check` | Probe whether the AI endpoint works |
| GET | `/api/track/{id}`, `/api/stats` | Track detail, statistics (`total/audio/video/audioWithLyric/withLyric/noLyric/pending/bytes`) |
| GET | `/api/lyric/{id}?force=1&pick=` | Fetch lyrics (auto-parsed by priority); instrumental returns `{doc:{instrumental:true,note:"无歌词，纯音乐",cues:[]}}` |
| POST | `/api/lyric/{id}?ext=.lrc` | Import raw text (body is plain text) |
| GET | `/api/lyric/{id}/candidates` | LRCLIB candidates |
| GET | `/api/remote/lyric?track=&artist=&album=&duration=&pick=` | Online lyrics (no local track needed) |
| GET | `/api/search?q=&limit=` | Online song search |
| GET | `/api/search/lyrics?q=` | Reverse lookup by lyric fragment (local / remote / library) |
| GET | `/api/sources` | Current sources and their state |
| GET/POST | `/api/playlists` | List / create playlists (body `{name,ids?,tracks?}`) |
| GET/POST/DELETE | `/api/playlists/{id}` | Detail (each track carries `playable`) / rename or replace / delete |
| POST/DELETE | `/api/playlists/{id}/tracks[/{track}]` | Add tracks / remove one |
| POST | `/api/playlists/{id}/move` | Reorder (`{track,dir}` −1 up, +1 down) |
| POST | `/api/playlists/import` | `{kind:"music"\|"xml"\|"m3u",content?,name?}` → `{ok,playlists,names,skipped}` |
| POST | `/api/listen` | Heartbeat `{id,cid,stop?}` → `{count,total}` for the "N listening" badge |
| GET | `/api/listeners` | Current per-track listener counts |
| POST | `/api/pick/folder` | Native folder picker, returns `{ok,path}` (or `{ok:false,cancelled:true}`); local direct access only |
| POST | `/api/open` | `{"id":..,"action":"reveal"|"player"}` (desktop only) |
| GET | `/media/{id}`, `/cover/{id}` | Media stream (Range), cover art |

With `authToken` set, `/api`, `/media` and `/cover` all require the `X-Mplay-Token` header, `?token=`, or the `mplay_token` cookie.

**With no token (since v1.4.1)**: only requests that are *local direct connections* are allowed; anything arriving through a reverse proxy or from the internet gets `403`. The test is the request's origin, not the listen address: the peer must be loopback, no forwarding headers may be present (`X-Forwarded-For`/`X-Real-IP`/`Forwarded`…), and the browser must not mark the request `Sec-Fetch-Site: cross-site`. The reason is concrete — bind `127.0.0.1` and put an HTTPS reverse proxy in front, and `RemoteAddr` is forever `127.0.0.1`; judging by listen address alone treats the whole internet as "local". Details in "Security model" below.

## Track title identification (local rules + optional AI)

Files from media sites are often called `01. site - artist - title [320k].mp3`, sometimes `abc1234.mp3`, with no tags at all. Identification runs in three stages, **each more expensive than the last, so it short-circuits in order**:

1. **Local candidates**: embedded tags → filename (forward + reversed + de-bracketed/de-suffixed) → first line of an existing lyric. Zero cost, works offline.
2. **Lyric-library validation**: search candidates on LRCLIB and score them as "title 0.62 / artist 0.23 / duration 0.15"; only ≥0.62 counts as a hit, and the **library-confirmed title** is written back to the library (this stage does not need AI).
3. **AI fallback**: only when the first two stages are unsure (no hit or confidence <0.8) is the model asked. The model's answer **must still pass lyric-library validation**:
   - Batch identification (`POST /api/library/identify`) writes back only validated results; unsure entries get suggestions in the response and are not persisted;
   - Single-track identification (`POST /api/track/{id}/identify`) writes back when validation passes or model confidence ≥0.75, otherwise returns `apply:false` with "not confident, not written back: closest is …", so noise never overwrites the original filename clue.

### Configuration (Settings → "AI metadata identification (optional)")

| Field | Description |
| --- | --- |
| `aiIdentify` | Master switch. When off, local rules + lyric library still work normally |
| `aiBaseUrl` | OpenAI-compatible endpoint, e.g. Doubao Ark `https://ark.cn-beijing.volces.com/api/v3`, `https://api.openai.com/v1`; self-hosted vLLM/Ollama also take `/v1` |
| `aiModel` | Model / inference endpoint ID, e.g. `doubao-seed-1-6` |
| `aiApiKey` | Key (after saving, the API only returns the `aiConfigured` boolean, never the plaintext) |
| `aiUploadAudio` | Allow sending an audio clip to the model. Off by default; when on, only a **manually triggered single-track identification** uploads, batch identification is always text-only |

- Entry points: library toolbar "Identify unmatched" (batch; by default only audio missing a title/artist, max 20 per run, 90s total); player lyric toolbar "Identify" (single track, may include an audio clip); Settings "Test connection".
- Audio upload details: only the first 6 MB of the file, `m4a/mp4` sent as `mp4`, everything else by extension, via `input_audio` (base64); on failure it degrades to text-only identification.
- Privacy boundary: without `aiUploadAudio`, only the filename, duration and the first few lyric lines leave the machine; with it, a clip is uploaded only when you manually identify a single track.
- Fully usable without AI: the local-rules + LRCLIB-validation path involves no external model.

## Lyric sources and multi-candidate matching (v1.3)

Lyric matching has three layers: **filename/tag cleanup → multi-candidate arbitration → multi-source fallback**. The principle is unchanged — better a track with no lyrics than a track with wrong lyrics.

### Three lyric sources (in order, individually switchable)

| Source | Default | Description |
| --- | --- | --- |
| LRCLIB | on | Global community library, best coverage for Western and mainstream Chinese music, timed lyrics; `/api/search` to query, `/api/get` for exact matches |
| Kugou | on | Best for Chinese internet singers, covers, folk/ethnic instrumental music; fetch path is "search → lyric candidates → download base64 LRC"; rate limit 900ms |
| NetEase | **off** | The API works but is rate-limited per IP; in testing, dense request bursts produce persistent 405 "too frequent" and no cooling-off, so it ships off with the code retained (`enableNeteaseSource`) |

Same-title borrowing comes last: search by title only, require `title ≥0.92` and (`artist ≥0.45` or duration delta ≤3s) before borrowing, so an ethnic-music "无问" never gets Mao Buyi's lyrics.

### How to use

- Settings → "Lyrics & subtitles" card: `enableLRCLIB`, `enableKugou`, `enableNeteaseSource` toggles take effect on save and are pushed to the background cache worker.
- Or edit the config directly: the same three boolean fields in `~/.config/mplay/config.json`.
- API: `GET /api/config` reads the current state, `POST /api/config` takes partial updates such as `{"enableKugou":false}`; `GET /api/sources` shows the current source state.

### Matching details (all learned on a real library)

1. **Cleanup** (`internal/media/guess.go`): drop the extension, site prefixes, bracketed noise (bitrate / format / resolution / `live` / `remix` / full version / accompaniment / "double bitrate" / master / Dolby / test disc / audiophile / DJ version / Douyin / Kuaishou / site names…), plus bare noise tokens outside brackets; `01.` numbering supports 1–4 digits, both `037刘至佳` (number glued to Han characters) and `067LBI利比` (number + letters + Han) are split, while `9420-麦小兜` keeps its 9420; a bare `-` is split only when "one side is CJK text, or both sides are multi-word" (`All Night-少女时代` splits, `Taylor-Swift` does not).
2. **Tags cannot be trusted blindly**: bulk transcoding by media sites often writes garbage tags (`Love Story-Taylor` / `Swift`, `kuwo` / `kuwo`, `8.潇湘水云`, `2、相思（live）`, `artist=小高网分享xgw5.com`). Tag values now go through site-word filtering + `CleanName`, then are used **as the first-ranked candidate only**, with filename candidates queued behind them for the lyric library to arbitrate.
3. **Version suffixes are not a different song**: `coreTitle` strips bracketed attachments such as `(Live)`/`(DJ版)`/`(女版)`/`(古琴名曲)`/`(翻奏)` before comparison, so `做你的爱人` and `做你的爱人 (DJ 慢摇版)` are not treated as two songs, and duration then rejects the wrong version (in testing it picked the 285s original, not the 194s slow-mix).
4. **Artist spelling normalization**: `normArtistToken` strips brackets and numeric prefixes like `003`, and treats `& / , 、 ; | x vs feat ft with -` as separators, taking the best score — `003L（桃籽）` matches Kugou's `L（桃籽）、周林枫、三楠`.
5. **Double threshold + reversed-order ambiguity**: a hit needs `title ≥0.75` and `artist ≥0.55`; if both A/B and B/A orders exist among candidates, a record that only supports the non-preferred direction and is the sole one is rejected (one community upload does not prove who is who); reversed dirty entries are dropped outright.
6. **Request economy**: at most 4 candidates, 3 concurrent within a batch, 6 globally, LRCLIB throttled at 600ms, 15s per-request timeout; only a single hit triggers one keyword-search top-up, zero hits trigger none.
7. **Write-back**: confirmed spellings go into the library index only (`metaSource=lrclib`); **audio files and tags are never modified**.

### Measured (584-track real library)

| Metric | Result |
| --- | --- |
| With lyrics | 498 / 584 (85.3%) |
| Instrumental (marked as no lyrics) | 48 |
| After excluding instrumental/sfx/very short clips | 498 / 511 (97.5%) |
| Surface hit rate (counting instrumental placeholders, the pre-v1.3 metric) | 546 / 584 (93.5%) |

The 38 leftovers: 19 instrumental/folk/sfx, 6 very short or untagged clips, 13 covers that neither library actually has.

An earlier focused test on 28 extremely dirty filenames hit **27/28 canonical records** (all with title similarity 1.00), correcting all 4 previous "hit but wrong entry" cases; the single miss was LRCLIB rate limiting and matched when retried individually.

## Instrumental tracks: marked, not force-matched

For instrumental pieces the lyric library often returns a "lyric" whose content is literally `纯音乐，请欣赏` ("instrumental, please enjoy"). Such placeholder text used to count as a hit, producing a fake lyric line in the UI and inflated statistics.

Current handling:

- **Detection**: strip LRC time tags and `[ti:]/[total:]/[qq:]` metadata first, then test for fixed phrasings such as `纯音乐+欣赏`, `纯音乐`, `暂无歌词`/`无歌词`; a real lyric that happens to contain "纯音乐" is not misclassified (locked by a test case).
- **Persistence**: `<cache>/lyrics/<id>.nolyric.json` (`reason=instrumental`, `note=无歌词，纯音乐`), and the corresponding fake lyric cache is deleted.
- **Library**: entries gain a `noLyric` field (mutually exclusive with `lyricSource`, **not counted as "with lyrics"**), the list badge shows "no lyrics, instrumental", and the detail page states it instead of "lyrics not found".
- **No repeat asking**: the pending-cache list skips these entries — which also fixes the old "permanent miss retried forever every round" behaviour.
- **Automatic migration of old data**: on startup the cache is scanned and stored placeholder lyrics are converted into conclusions (48 entries corrected in one run during testing).

To overturn a conclusion: delete `<cache>/lyrics/<id>.nolyric.json`, then force a re-match with `GET /api/lyric/{id}?force=1`.



## The four library numbers and the player UI (v1.4)

| Number | Definition | Clicking it means |
| --- | --- | --- |
| All | Total audio + video in the library | no filter |
| Audio | Entries with `kind=audio` | `kind=audio` |
| With lyrics | Audio entries that have lyrics (instrumental conclusions do not count) | `filter=lyric` |
| Missing lyrics | Audio entries with no lyrics and no instrumental conclusion yet | `filter=pending` |

`GET /api/stats` and the `stats` object in `/api/library` carry: `total / audio / video / audioWithLyric / withLyric / noLyric / pending / bytes`. `withLyric` counts video subtitles too, `audioWithLyric` counts audio only — the UI's "with lyrics" uses the latter.
The toolbar also has two supplementary filters: `Instrumental` = `filter=instrumental` (entries with a `noLyric` conclusion), `All missing` = `filter=nolyric` (no `lyricSource`, instrumental included).

**Player**

- **Volume always there**: the slider sits on the same row as the progress bar, followed by the mute button and percentage; `M` mutes, `↑/↓` step 5%, double-clicking the slider resets to 80%. Even at 390px it is not hidden — only the slider narrows to 88px and the percentage text disappears.
- **Current lyric line**: a fixed row above the progress bar showing the line being sung plus its translation; intro/interlude shows `♪ 前奏 / 间奏…`, instrumental shows the conclusion, no lyrics shows "no lyrics". On the library page the mini bar uses that line in place of the artist name.
- **Minimized (mini bar)**: floats at the bottom once you leave the player page; volume, previous/play/next, plus a 12-bar mini spectrum (sharing the same spectrum data as the player page, no extra analysis); skipping from the mini bar does not jump back to the player page. At 390px the full button set stays, only the spectrum is dropped and the slider narrows.
- **Per-track chat presence (v2.2.3)**: a bubble button on the player and a `💬 N in chat` badge on library rows; clicking opens `chat.51pwn.com/?cnId=<track id or title>&atRd=true&stChat=1` and pushes “someone opened a chat for this song” over WebSocket to other listeners of the same track on the instance. State follows the current track only: 15 s heartbeat, 60 s expiry, cleared on track change or page unload.
- **Auto watch (v2.2.3)**: the library header shows `Auto watch · N folders`; the backend watches media folders from startup and refresh the list within about a second after add/change/delete, with no manual Rescan.
- **Instant audio settings (v2.2.3)**: the Sound & Spectrum panel no longer has a Done button; every slider/switch applies immediately and is persisted to browser `localStorage`, so closing with × / Esc loses nothing.
- **Spectrum color fix (v2.2.4)**: the color dropdown inside Sound & Spectrum now has a `change` listener, so amber / green / blue / white applies to the canvas immediately and stays in sync with Settings and `localStorage`.
- **Three appearance themes (v2.2.8)**: Settings → Appearance offers Amber Night, Deep Sea and Morning Mist. Every colour is a CSS token, switching is instant, and the choice is persisted in `localStorage` (`mplay.theme`) across reloads.
- **Sticky page summaries (v2.2.7)**: playlists (`N lists · M songs`), favorites (`N songs…`), search (`title / mode / preview vs full note`), a single playlist and settings all keep their title and summary pinned under the top bar while the content scrolls.
- **Sticky library header (v2.2.6)**: title, stat tiles, filters and the peer status line (including `peer x online · n songs · not sharing`) are one sticky block, so they stay visible while scrolling a long library.
- **Player breadcrumb (v2.2.6)**: the player shows a clickable path such as `Library › Playlists › My list › Song`, plus a one-click back button to the exact list you started from; the origin survives reload through the saved session.
- **Cross-instance chat presence (v2.2.5)**: chat counts for the same track are now merged across P2P peers. Each instance stores remote counts by origin, republishes its local count every 15 s with a 75 s expiry, and forwards `POST /api/peer/chat` up to 3 hops, so A→B→C also sees the same listeners without double-counting.
- **Settings masonry (v2.2.5)**: the 11 settings cards are packed into the currently shortest column (3 / 2 / 1 columns by width) instead of a row-aligned grid, removing the large blank areas under short cards and the left/right height gap of CSS columns.
- **Lifted UI (v2.2.4)**: top/bottom bars, cards, lyric side, player bar and modals get a top inner highlight, bottom dark edge and deeper drop shadow; stats tiles, library rows and buttons lift on hover with warm rim light and a pointer-following soft spotlight.
- **Audio visualization**: 13 cover-background styles (neon / scope / LED / waterfall / radar / VU meters / Lissajous / ripples / dual speakers / bars / mirror / dots / three bands); a spectrum strip between the player area and the player bar (48 bars, low frequencies get more bins, peaks decay smoothly), with the cover/type/background glow breathing gently during playback. The real spectrum comes from WebAudio `AnalyserNode`; to avoid sacrificing playback compatibility, **the main playback element is not bound into WebAudio** (a cross-origin source would be muted if bound), instead a hidden `<audio>` pulls the same stream for analysis with gain 0 (no second audible copy). So the local library yields a real spectrum, while cross-origin online sources / browsers without WebAudio / 5 consecutive seconds without signal fall back to a decorative animation (still following play/pause). The strip is hidden during video playback. Reloading the page resumes the last queue, track and position; the “Dual speakers” style moves both woofer cones with the bass, and v2.2.2 adds VU meters, Lissajous and ripples. The library is watched with fsnotify: added or removed files refresh the list within about a second, and an unchanged incremental rescan measured 3 ms.

## Volume to 500%, neon spectrum, and a real DSP chain (v2.1.0)

- **Volume 0–500%**: above 100% the media element stays at 1 and the rest goes through a WebAudio gain node with a limiter at the end of the chain, so it gets louder without clipping. Cross-origin/peer tracks stay at 100% because they can't join WebAudio.
- **Sound & spectrum panel**: the player's EQ button opens a global panel — live LUFS, master volume, three-band EQ, upsampling / loudness / multiband / gate switches, exciter and widener strength, reverb space, spectrum style. Double-clicking the spectrum cycles five styles.
- **DSP chain, upsampling first and on by default**: 48 kHz AudioContext and 4× oversampled exciter → EQ → three-band compression (250 / 2500 Hz splits) → harmonic exciter → noise gate → mid/side widener → reverb → LUFS normalization (-16 target, ±12 dB) → user gain → limiter. Loudness is measured with an approximate BS.1770 K-weighting every 120 ms.
- **Neon spectrum**: canvas renderer with DPR scaling, trail-based decay, glowing gradient bars, peak caps, reflections below the horizon, drifting sparks, a loudness-breathing glow and a sweeping light band; it idles at 30 fps when paused instead of going blank.

## Kuwo, searchable-forever caching, and favorites (v2.0.0)

This release is about keeping what you searched, sharing it with your other machines, and actually saving the songs you want.

### Kuwo (kuwo.cn) as a source
- Search hits `search.kuwo.cn/r.s`, which returns pseudo-JSON with single quotes; a small lenient parser handles names like `Guns N' Roses` without truncating them.
- Stream URLs come from `antiserver.kuwo.cn/anti.s` as plain text and are cached in memory for 30 minutes only (signatures last about an hour). **Search results carry `/api/kuwo/stream/<rid>`**, so a stale cache, another machine, or tomorrow's playback never sees a dead link.
- Only numeric `rid`s returned by search are accepted (`KuwoRID` allows digits only, which doubles as the first SSRF gate); arbitrary rid probing is not exposed.
- `sw-kuwo` in settings toggles it off, removing it from results and invalidating the search cache as a whole.

### Searches stored forever, shared with everyone
- `<cacheDir>/search-cache.json` is keyed by the normalized query (lower-cased, whitespace collapsed), not by limit; capped at 400 entries evicted by age, written atomically (temp file + rename), mode 0644 so other instances on the same box can read it.
- Invalidation is fingerprint-based, not time-based: `music.CacheStamp` hashes the source switches, Jamendo ID and custom source URLs under the prefix `mplay-search-3`. Only a change in the search pipeline invalidates entries.
- Lookup order: local cache → peers' `/api/search/shared` (cache only, 6 s timeout, richest result wins) → live search.
- A successful live search is pushed asynchronously to every online peer via `POST /api/search/shared`, so each machine keeps a copy even when offline; push failures never affect the local response.

### Hearts, downloads, and "which lists hold this song"
- Favorites live in `<cacheDir>/favorites.json` (`Item` keeps Path/Stream/Page and survives restarts; a corrupt file is renamed `.bad` instead of blocking startup). `GET/POST/DELETE /api/favorites[/{id}]` enriches each response with `mode`, `stream`, `cover`, `inLibrary`, `online`.
- `POST /api/download` accepts `kind=kuwo` (resolve the signed URL now) or `kind=url` (checked by `netguard.CheckURL`, which rejects loopback/private ranges); **every redirect hop is also checked** so a public URL cannot bounce into the LAN. 400 MB / 5 min caps, temp file first, byte sniffing plus Content-Type as two judges, then ID3v2.3 tags (TIT2/TPE1/TALB/TYER/COMM/APIC/TXXX:KUWO_RID/KUWO_URL/MPLAY_SOURCE), covers up to 4 MB sniffed as jpeg/png/webp, and `Lib.AddFile` puts it in the index immediately.
- An identical title+artist already in the library (with the file still present) is reused instead of downloaded twice; files are placed with `link` rather than `rename`, so concurrent downloads of the same name cannot overwrite each other.
- `GET /api/playlists/by-track/{id}` lists **every** playlist with an `in` flag; each row in the modal adds or removes the song, and a new playlist can be created on the spot. Online tracks are stored as `kuwo:<rid>` and resolved at play time.

## Background lyric caching

After a scan you no longer have to open each track in the player to fetch its lyrics:

- A successful scan starts background caching (`Library.OnScanned` hook); a round also runs at startup; toggling settings triggers it immediately too.
- **Asynchronous, concurrency-limited**: a dedicated worker (4 concurrent + LRCLIB 600ms / Kugou 900ms throttling, 429/503 backoff), 120s per-track timeout, using the same parsing path as playback — it never competes with playback requests or affects listening.
- **Only fills gaps**: handles only audio entries with no lyrics, no embedded subtitles, no cache hit and no instrumental conclusion; everything else is skipped.
- **Shows progress while caching**: each hit immediately updates the library (lyric badge + duration/title corrections); the toolbar badge is a **ring + percentage + `3/12`**, with the full hit/miss/skip breakdown on hover; on completion it shows a green full ring and hit rate, collapsing after 4 seconds.
- **Failures retry, but not forever**: rate-limited or network failures stay in the queue and are retried on the next heartbeat (every 15s); entries the lyric library confirms as "instrumental/no lyrics" get a conclusion and leave the queue.

| Setting / API | Description |
| --- | --- |
| `autoCacheLyrics` | Default **true**. Settings → "Automatic lyric caching" |
| `enableKugou` / `enableNeteaseSource` | Kugou default **true**, NetEase default **false**; two toggles in Settings → "Lyrics & subtitles" |
| `GET /api/cache/status` | `{enabled,lrclib,kugou,pending,audio,withLyric,progress:{running,total,done,hit,miss,skipped,...}}`; `skipped` = already concluded instrumental/no-lyrics |
| `POST /api/cache/run` | Cache lyrics for tracks missing them right away; returns `{already:true,pending}` if already running, or a `hint` when there is nothing to cache |

## Security model (v1.4.1)

Someone asked, point blank: "If I open m.51pwn.com from the internet, can it read non-audio files on my Mac?" So the whole external boundary was re-audited against that question — black-box reproduction first, then code changes, then re-testing. Conclusions and measures are below, with the reproducible parts kept as verification methods.

**Conclusion first: no arbitrary file read was found, but there were several genuinely exploitable privilege gaps — all now closed.**

- **Path traversal: does not exist.** The `{id}` in `/media/{id}`, `/cover/{id}` and `/api/lyric/{id}` is a track hash computed at scan time; `Lib.Get(id)` resolves an index entry first, then `os.Open(entry.Path)` runs. A request string is never concatenated into a filesystem path. Static assets go through `go:embed` + `path.Clean` + rejecting `..`. Measured with `--path-as-is` against `/media/../../../../etc/passwd` and friends: `mux` first 307-redirects to `/etc/passwd`, which lands on the static handler and 404s — **no file content is ever returned**. The `ext` parameter of lyric upload only affects parsing; the file always lands at `<cache>/lyrics/<id>.json`.
- **The scanner only accepts audio/video extensions.** Inside `WalkDir` only `audioExts`/`videoExts` produce index entries (`.mp3 .flac .m4a … .mp4 .mkv …`); everything else never becomes an entry, so the "add one entry to the library" route cannot read `.txt`/`.json`/key files either. Same-name sidecars only read subtitle/lyric files such as `.lrc/.srt/.vtt/.ass`.
- **The real risk was "change the config", not "traversal".** On old versions with no token behind a reverse proxy, anyone could `POST /api/config` and repoint `mediaDirs` at `/Users/<you>` or even `/`, trigger a rescan, get every audio/video file on the disk indexed, then download them one by one through `/media/{id}` (private recordings and home videos included); `/api/library`, `/api/track` and `/api/config` also handed out absolute paths, the config path and the library inventory. Now: public/proxied requests get 403 by default, and for non-local direct connections `path`/`dir`/`configPath` are blanked while `mediaDirs` returns folder names only.
- **SSRF is closed.** The custom source `searchUrl` and the AI endpoint are both server-initiated outbound requests; the old version could point them at any port on `127.0.0.1`, and error strings carried the first 256 bytes of the response body (a read primitive — the measured `ssrf: HTTP 404 404 page not found` was the internal endpoint's own text). Now the URL is validated when the config is written and again before each request: only `http/https`, and any address resolving into private/loopback/link-local/`169.254.169.254` ranges is rejected.
- **GUI actions are judged by request origin.** "Open folder" dialogs and "open in the system player" used to check only whether `Cfg.Addr` was loopback — which, behind a reverse proxy, meant open to the whole world. Now the request itself must be a local direct connection.
- **CSRF.** Write methods require `Origin` to match this site; a third-party page POSTing to the local API through a browser gets 403.
- **Health check no longer leaks paths.** `/api/health` stays public (for monitoring) but now returns the *count* of media folders instead of their absolute paths.

Two operational habits are **still recommended**: always set `authToken` for public deployments (`MPLAY_TOKEN` or the settings page); and when the token travels as `?token=` in a URL, avoid pasting token-bearing links into chats (even though the page sets `Referrer-Policy: no-referrer`, the upstream nginx access log still records the full URL).

## Deploying to m.51pwn.com

```bash
./scripts/build.sh
sudo install -Dm755 bin/mplay /usr/local/bin/mplay
sudo useradd -r -s /sbin/nologin mplay
sudo mkdir -p /srv/media /srv/mplay/cache && sudo chown -R mplay:mplay /srv/mplay
sudo cp packaging/mplay.service /etc/systemd/system/ && sudo systemctl enable --now mplay
sudo cp packaging/nginx-m.51pwn.com.conf /etc/nginx/conf.d/m.51pwn.com.conf && sudo nginx -s reload
```

- Nginx disables `proxy_buffering` and relaxes timeouts for `/media`, so scrubbing is unaffected
- For public exposure also set `MPLAY_TOKEN` (write it into `/etc/mplay/env`)
- Container: `docker build -f packaging/Dockerfile -t mplay . && docker run -p 8737:8737 -v ~/Music:/media mplay`

## Maintenance

- **Footer**: the single source of truth is `../site-links/links.json`; after editing run `python3 ../site-links/sync.py --only mplay`. `web/footer.js` is generated — do not hand-edit it; the `?v=` in `web/index.html` is synchronized automatically.
- **Code layout**:
  - `main.go` startup/listen/signals; `webembed.go` embeds the frontend
  - `internal/config` config and environment variables; `internal/media` scanning, tags, filename parsing, covers, Range
  - `internal/lyrics` LRC/SRT/VTT/ASS parsing, encodings, LRCLIB / Kugou / NetEase sources, instrumental conclusions, subtitle service, fragment index
  - `internal/music` online source aggregation, NetEase lyric search, custom sources
  - `internal/identify` title identification: local candidate generation + LRCLIB scoring + OpenAI-compatible client
  - `internal/netguard` request-origin and outbound-URL checks (local direct access, SSRF guards)
  - `internal/server` routes and API; `internal/desktop` urlbox/browser/system player
  - `web/` frontend: `index.html` structure, `style.css` fixed header/footer and player, `lyrics.js` parsing + sync, `player.js` playback engine, `app.js` routing and business logic

## Known limitations (measured, not guessed)

- When the browser engine cannot decode a container (`.mkv/.avi/.wmv` and similar), playback fails; the UI says so and offers "open in system player" (desktop mode). On the web you have to switch to `.mp4/.webm`.
- **Playable** online sources are only two kinds: official 30-second previews (Apple) and public domain / CC audio (Internet Archive, Jamendo, custom sources). The project ships no audio URLs for any third-party music platform.
- LRCLIB matches by title/artist only (it does not search lyric text), so "reverse lookup by lyric fragment" relies on the **local full-text index + NetEase metadata search**; a NetEase hit only yields title/artist/home page, never audio.
- The lyric fragment index covers the **local library only** (including already-cached remote lyrics); new lyrics pulled by an online preview do not enter the index.
- Internet Archive's search endpoint occasionally times out from mainland China (8s); failures are surfaced as "some sources failed".
- Lyric coverage is bounded by the lyric libraries: of 584 real tracks 38 still have no lyrics — 19 instrumental/folk/sfx, 6 very short or untagged clips, 13 covers that neither library has (mostly covers and internet singers). The NetEase source is off by default; enable it in Settings when needed (it may be rate-limited by IP).

## Verified

- Real library (584 dirty files from media sites, neither tags nor filenames clean): **498/584 (85.3%)** with lyrics, **48** instrumental placeholders all marked "no lyrics, instrumental", **498/511 (97.5%)** after excluding instrumental/sfx/very short clips; spot checks on `做你的爱人` (285s original), `相思` (红豆生南国…), `晚风作酒` all match the original recordings — no misassignments.
- Instrumental detection and migration: one startup run corrected 48 historical placeholder caches; `GET /api/lyric` returns the conclusion for instrumental tracks in 0.03s without any network call; the pending count dropped from 48 to 38 and no longer loops forever.
- Library: 2 audio + 1 video, 3 lyrics, `cueCount` correct.
- 晴天 (same-name subtitle) 8 synchronized lines; Blank Space (LRCLIB) 82 lines; video SRT bilingual (Chinese primary line + English translation).
- Range: `206 Partial Content` with a correct `Content-Range`.
- Lyric fragment `故事的小黄花` → local hit "晴天 @0.5s", NetEase returns 10 rows including the matched lyric line.
- Player page: lyrics highlight line by line while scrolling, video subtitles overlay the picture, header/footer always visible.
- Title identification (fake AI endpoint + real LRCLIB): `abc1234.mp3` became "夜空中最亮的星 - 逃跑计划" via AI, then validated by LRCLIB at 0.99, written back with 33 synchronized lyric lines; when AI only offered "测试歌曲/测试歌手" (0.55), single-track identification returned `apply:false` and batch mode only suggested without persisting; with no AI configured the feature degrades to local candidates and does not error.
- Settings page: fill base/model/key → save → "Test connection" echoes the model name, and `/api/config` returns only the `aiConfigured` boolean.

**Security (v1.4.1)**: 9 new unit cases in `internal/netguard` (IP ranges, request origin, same-origin) and `internal/server` (proxy 403, token, same-origin, redaction); black-box re-tests with `X-Forwarded-For` on a tokenless instance returned 403 for `/api/config`, `/api/library`, `/api/stats`, `/media/*`, `/cover/*` while local direct access stayed 200; a token + proxy browser session loaded 584 tracks and played normally with `errors: []`; the previous path-traversal payloads still return 404 with no content.
