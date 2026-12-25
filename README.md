<p align="center"><img src="icon.svg" width="96" alt="Otogakure"></p>

# Otogakure

**Your own music, played on your Sonos speakers, from your Unraid server.**

Otogakure is a music player that runs on Unraid as a plugin, with its own web page (the way Plex has one). It plays
the music files stored on your Unraid server straight to your Sonos speakers. You don't need the Sonos app, an
account or a streaming service.

## What it is (and isn't)

- **Mostly offline.** Browsing, searching, playlists, playing, the queue and volume all run on your own network
  between your Unraid server and your Sonos speakers, and they keep working when the internet is down.
  The **only** thing that goes online is the music info lookup: for albums whose files have no release year or
  genre, Otogakure looks them up on [MusicBrainz](https://musicbrainz.org) once and keeps the answer. (Installing
  and updating the plugin also downloads it from GitHub, like any Unraid plugin.)
- **Unraid only.** It's an Unraid plugin: it uses Unraid's shares, users, certificate and settings pages. It does
  not run anywhere else.
- **Sonos only.** It only finds and plays on Sonos speakers. It doesn't play in the browser or on other speakers.
- **Your own files.** It plays music you own and keep on the server. It does not stream from Spotify, Amazon Music,
  TIDAL or any other service.
- **Read-only with your music.** Your music files are never changed. Converted copies, playlists and looked-up info
  live in Otogakure's own folder.

## Features

- **Its own web page**, over HTTPS with Unraid's own certificate: albums, artists, songs, genres, playlists, search,
  the queue, shuffle and repeat, volume, and which Sonos room to play in.
- **Profiles**: each person gets their own music folder, playlists and search (for example, your music and your
  mom's kept apart). Folders no profile uses are ignored.
- **Search and filters** by title, artist, album, genre and year range.
- **Playlists**: create (also from the queue), play, shuffle, rename, delete, add to, remove from and reorder.
- **Hi-res FLAC** above what Sonos plays (24-bit/48 kHz) is converted during the music scan to 24-bit/48 kHz
  (or 44.1 kHz) FLAC and played from that copy.
- **Covers ready to show**: every song's cover (embedded, or the album folder's cover file) is kept as a JPEG of at
  most 800 px in Otogakure's data folder, made after each music scan, so the web page, the speakers and the Echo Shows
  get it straight away. Songs of one album share one file; the music files are never changed.
- **Missing years and genres** filled in from MusicBrainz. Only confident matches are used, a song's own tags always
  win, and a wrong match can be fixed on the album's page.
- **Plays the way the Sonos app does**: your music folder is added to the speakers' own music library, and songs go
  into the speakers' own queue, so the speakers read the files themselves.
- **Voice assistant and automation tools**: `GET /api/tools` lists tools (play music, search, playback, volume,
  queue, playlists, profiles) and `POST /api/tools/<name>` runs one.
- **Unraid settings page** for everything, so you can never be locked out of the web page.
- **Phosphor theme**: if the Phosphor theme for Unraid is installed, the web page uses its colours, texture and fonts.

## Requirements

| | |
|---|---|
| **Unraid** | 7.0.0 or newer (tested on 7.4.1) |
| **Sonos** | Sonos speakers on the **S2** app/system (tested with a Play:3). They read the music over SMB 2/3, which S1 speakers don't support. |
| **Network** | The Unraid server and the speakers on the same local network (the speakers are found automatically). |
| **Music** | Your music in a share on the server: MP3, FLAC, AAC/M4A, OGG, WAV, AIFF or WMA. |
| **A read-only user** | An Unraid user the speakers log in with, with **read-only** access to that share (see Setup). |
| **Ports** | 8383 (the web page) and 8384 (album art and hi-res copies for the speakers) free on the server. |
| **HTTPS (optional)** | Unraid's myunraid.net certificate (Settings, Management Access). Without it the web page is plain http. |
| **Internet (optional)** | Only for installing/updating and the MusicBrainz music info lookup. |

## Install

**Community Applications:** once Otogakure is listed there, search for **Otogakure** in the Apps tab and click Install.

**Or by URL:** in Unraid, go to Plugins, Install Plugin, paste this and click Install:

```
https://raw.githubusercontent.com/f3bandit/unraid-otogakure/main/otogakure.plg
```

## Setup

1. **Add a user for the speakers.** Users, Add User. Name it something like `sonos` and give it a password.
2. **Give it read-only access to your music share.** Shares, click the share your music is on, SMB Security
   Settings: set the user to **Read-only**. The speakers log in with it to read the music, just as they do when a
   music library is added in the Sonos app.
3. **Enter that login in Otogakure.** Settings, Utilities, **Otogakure**: type the user and its password under
   "Speakers' login" and click **Apply**. The password is handed to the speakers encrypted.
4. **Choose your music.**
   - One library for everyone: set **Music folder** (for example `/mnt/user/Music`) and click Apply.
   - Or separate **profiles**: click **Add profile**, give it a name, click **Browse** to pick that person's music
     folder, and click **Save profiles**. Do this for each person.
5. Click **Open WebUI**. Otogakure scans your music, adds the folder to the Sonos music library and is ready to play.

The web page is at `https://<your server's myunraid.net name>:8383/`. Typing your server's IP address
(`http://<server IP>:8383`) takes you there too.

### Using it

- Pick a profile in the menu on the left (if you have profiles), then browse **Albums, Artists, Songs, Genres or
  Playlists**, or search.
- Click play on an album or song, or use the buttons on each song: play next, add to the queue, add to a playlist.
- Choose the Sonos room at the bottom right. The queue button shows what's up next and can save it as a playlist.
- **Settings** (in the web page) manages profiles; **Rescan music** picks up new files right away (it also scans
  every 15 minutes).
- Wrong year or genre on an album? Open the album and click **Fix match**.

### If you're locked out

Everything can be fixed in Unraid: Settings, Utilities, Otogakure. There you can set or turn off the web page
password, change the port, change the speakers' login, edit profiles, restart Otogakure and read its log.

### Voice assistants

Otogakure answers `GET /api/tools` with a list of tools and runs one with `POST /api/tools/<name>` (a JSON body
with the tool's arguments). Make an **API token** on the Unraid settings page and send it as
`Authorization: Bearer <token>`. When there are profiles and a request doesn't say whose music, the answer is
"which profile?", so the assistant can ask.

### Echo Show (Rinnegan)

An Echo Show running Rinnegan can use Otogakure as its music player: the
Show's music page and its pull-down **Music** button then show what plays on your Sonos, with its controls, queue,
albums, artists, playlists and search. On the Echo's settings page, open **Music & Bluetooth › Otogakure ›
Connect…**, give Otogakure's address (the `https://…myunraid.net:8383` one this page opens at) and an **API token**
from the Unraid settings page. Then choose **Screen › Music player › Otogakure – <room>** and, with profiles,
**Otogakure profile**.

### For other apps

Everything the web page does goes through a JSON API on the same port. Send the **API token** as
`Authorization: Bearer <token>`.

| Request | What it does |
|---|---|
| `GET /api/status` | Rooms (Sonos speakers), profiles, track count, scan state |
| `GET /api/now?room=<room>` | What plays: state, title, artist, album, art, position and duration (s), queue position and length, volume, mute, shuffle, repeat, source, and `rev` |
| `GET /api/now?room=<room>&since=<rev>&wait=<s>` | The same, answered once anything changes (or after `wait` seconds, at most 30): `rev` changes with everything but the position moving on, so a seek changes it too |
| `POST /api/control` | `{"room", "action": "play\|pause\|next\|previous\|stop\|clear\|volume\|mute\|mode\|seek\|track\|remove", "value", "shuffle", "repeat"}` |
| `POST /api/play` | `{"room", "ids": [track ids], "mode": "now\|next\|add", "shuffle"}` |
| `GET /api/queue?room=<room>` | The room's queue |
| `GET /api/albums`, `/api/artists`, `/api/tracks?album=&artist=`, `/api/search?q=&kind=` | The library (add `profile=<name>` when there are profiles) |
| `GET /api/playlists`, `GET /api/playlist?id=`, `POST /api/playlist` `{"do": "play", "id", "room", "mode", "shuffle"}` | Playlists |
| `GET /art/<track id>` | A track's cover, as a JPEG of at most 800 px (no sign-in) |

## Where things are kept

- Settings: `/boot/config/plugins/otogakure/otogakure.cfg`
- Music index, playlists, profiles, converted hi-res copies, covers and album info: `/mnt/user/appdata/otogakure`
- Log: `/var/log/otogakure.log` (also shown on the Unraid settings page)

## Support

Report problems at [GitHub issues](https://github.com/f3bandit/unraid-otogakure/issues). Include your Unraid
version, your Sonos speaker model and the log from the Otogakure settings page.

## Credits

- The way the Sonos apps encrypt the speakers' share login was discovered and published by Stephan van Rooij's
  [sonos-net](https://github.com/svrooij/sonos-net); the shape of the music library entry the speakers accept was
  worked out and documented by the [Sonora](https://github.com/Bretteroo/Sonora) project. Credit for both is theirs.
- [mewkiz/flac](https://github.com/mewkiz/flac) (Unlicense) for FLAC decoding and encoding.
- [dhowden/tag](https://github.com/dhowden/tag) (BSD-2-Clause) for reading music tags.
- Release years and genres from [MusicBrainz](https://musicbrainz.org), looked up by your own server. MusicBrainz
  data is licensed by the MetaBrainz Foundation; see [their data licenses](https://musicbrainz.org/doc/About/Data_License).
- Sonos is a trademark of Sonos, Inc. Otogakure is not made by, endorsed by or affiliated with Sonos.

## License

MIT. Copyright (c) 2026 f3bandit.
