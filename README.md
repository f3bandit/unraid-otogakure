# Otogakure

Your own music, on your Sonos speakers, from your Unraid server. Otogakure is a music player with its own web
page (like Plex has), and it plays the music on your NAS straight to the Sonos speakers: no Sonos app, no cloud,
no account, and it keeps working when the internet is down.

It plays the way the Sonos app does: your music folder is added to the speakers' own music library and the songs
go into the speakers' own queue, so the speakers read the files themselves over SMB.

## Features

- **Web page** on its own port, over HTTPS with Unraid's own certificate (renewals are picked up on their own).
  Albums, artists, songs, genres, playlists, search, the queue, shuffle and repeat, volume, and the room to play in.
- **Profiles**: each person gets their own music folder, playlists and search (for example your music and your
  mom's). Folders no profile uses are ignored.
- **Search and filters**: by title, artist, album, genre and year range.
- **Playlists**: create (also from the queue), play, shuffle, rename, delete, add to, remove from and reorder.
- **Hi-res FLAC** above what Sonos plays (24-bit/48 kHz) is converted during the music scan to 24-bit/48 kHz
  (or 44.1 kHz) FLAC and played from that copy. Your files are never changed.
- **Missing years and genres** are looked up on [MusicBrainz](https://musicbrainz.org) for albums whose files
  don't have them, kept in Otogakure's own data (the files are never changed). Only confident matches are used,
  and a wrong one can be fixed on the album's page.
- **Voice assistant tools**: `GET /api/tools` lists tools (play music, search, playback, volume, queue,
  playlists, profiles) and `POST /api/tools/<name>` runs one, so a voice assistant or LLM can control the music.
  Music only ever plays on Sonos speakers.
- **Phosphor theme**: when the Phosphor theme for Unraid is installed, the web page uses its accent colour,
  texture and fonts.
- **Unraid settings page** (Settings, Utilities, Otogakure) for everything, so you can never be locked out:
  status, Open WebUI, profiles with a folder picker, the speakers' login, the web page password, the API token
  and the log.

## Install

In Unraid, Plugins, Install Plugin, paste:

```
https://raw.githubusercontent.com/f3bandit/unraid-otogakure/main/otogakure.plg
```

## Setup

1. **A login for the speakers.** In Users, add a user (for example `sonos`) and give it **read-only** access to
   the share your music is on. The speakers use it to read the music, the same as when a music library is added
   in the Sonos app.
2. In **Settings, Utilities, Otogakure**, enter that user and its password, and click Apply.
3. Add **profiles** (a name and a music folder each), or set the music folder if everyone shares one library.
4. Click **Open WebUI**.

The web page is at `https://<your server's myunraid.net name>:8383/`. Typing the server's IP address with
`http://` or `https://` takes you to the right address.

## Notes

- Ports: the web page on 8383 (https), and the next port (8384, plain http) for the speakers to fetch album art
  and the converted hi-res songs.
- Settings live in `/boot/config/plugins/otogakure/otogakure.cfg`; the music index, playlists, profiles,
  converted songs and album info in `/mnt/user/appdata/otogakure`.
- Formats: MP3, FLAC, AAC/M4A, OGG, WAV, AIFF and WMA.

## Credits

- The way the Sonos apps encrypt the speakers' share login was discovered and published by Stephan van Rooij's
  [sonos-net](https://github.com/svrooij/sonos-net); the shape of the music library entry the speakers accept was
  worked out and documented by the [Sonora](https://github.com/Bretteroo/Sonora) project. Credit for both is
  theirs.
- [mewkiz/flac](https://github.com/mewkiz/flac) (Unlicense) for FLAC decoding and encoding.
- [dhowden/tag](https://github.com/dhowden/tag) (BSD-2-Clause) for reading music tags.
- Release years and genres from [MusicBrainz](https://musicbrainz.org), looked up by your own server. MusicBrainz
  data is licensed by the MetaBrainz Foundation; see [their data licenses](https://musicbrainz.org/doc/About/Data_License).
- Sonos is a trademark of Sonos, Inc. Otogakure is not made by or affiliated with Sonos.

## License

MIT. Copyright (C) 2026 f3bandit.
