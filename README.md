> [!NOTE]
> **This is a fork of [Koito](https://github.com/gabehf/koito)**, maintained for [spin](https://spin.logicshop.press), a self-hosted listening history site. The original README follows below the line.

# koito-spin

## Why fork

Koito is a very good scrobbler and listening-stats site, but upstream has been quiet: one commit (a theme fix on 2026-11-29) since 2026-07-23 (still true on 2026-12-06), no release since v0.3.2, and pull requests waiting without review. spin needed a few changes Koito doesn't support: its own name and icons, a home page that keeps now playing current, and a full-screen now playing page. Working around those from outside (rewriting Koito's pages through a proxy) would have kept getting more complicated, so this fork makes the changes in the code instead.

## What's different from Koito v0.3.2

- **Rebrandable at build time.** `SITE_TITLE`, `SOURCE_URL` and `BRANDING` build args set the name in titles and the web app manifest, the footer and About credit ("*name* · a fork of Koito"), the source links, the icons and the 404 page image. With none set, the build is plain Koito, byte for byte. See [`branding/README.md`](branding/README.md).
- **Now playing stays current.** The home page polls now playing every 15 s and recent listens every 30 s (paused while the tab is hidden), instead of only on page load. Deleting a listen from the Last played card (home, artist, album and track pages) hides only that listen, not others with the same timestamp, and the card reloads and keeps updating afterwards.
- **`/now` page.** A full-screen now playing view for a phone or a spare screen: cover art with a record that spins while something plays, "last played" when idle, and a screen wake lock. It's linked from the sidebar and from the now playing row, and has a circled X at the top right to close it.
- **Track lengths for imports.** Imports without track lengths (Last.fm, Maloja) left plays counting as 0 minutes listened. Three fixes, each filling what the one before left:
  - Last.fm labels a MusicBrainz release track ID as the recording ID, so those lookups failed. Koito now falls back to finding the recording by release track ID, and the startup length backfill retries when MusicBrainz is busy (503).
  - Tracks with no MusicBrainz ID, or that MusicBrainz can't give a length, are looked up on Deezer by artist and title at startup. A length is only saved when both match after normalizing (case, accents, "&", remaster and year notes); about 80% of a sample of 60 such tracks matched. Set `KOITO_DISABLE_DEEZER` to turn it off along with Deezer images.
  - With a Discogs token in `KOITO_DISCOGS_TOKEN`, tracks still without a length are looked up in Discogs release tracklists, searching with the album title first so the length comes from that album. The same artist and title matching applies. On spin's data it found 344 of the 911 tracks Deezer missed. Discogs allows 60 requests a minute, so the first run over a big import takes about an hour.
- **Loved tracks.** A heart on each track page shows whether it's loved; logged in, clicking it loves or unloves the track. A Loved page (`/loved`, linked from the sidebar) lists them, most recently loved first. Loved tracks also get a small heart in listen lists (Last Played, the listens page), top track lists and the `/now` page. A love belongs to one track, and merging tracks keeps it (the earlier love, with its source, when both are loved). The API has `GET /apis/web/v1/loved` and `PUT`/`DELETE /apis/web/v1/track/{id}/love`, and `loved_at` (0 when not loved) on tracks in track, listens, top tracks and now playing responses.
- **Loved albums.** The same heart on each album page loves or unloves the album, and loved albums get a small heart in top album lists. The Loved page has Tracks and Albums tabs (`/loved?type=albums`). Album loves sync both ways with Spotify Saved Albums (below); Last.fm and ListenBrainz have no album loves, so they don't go there. Merging albums keeps the love (the earlier one when both are loved), and so does merging away an album's last track: the love moves to the album the track went to. The API has `GET /apis/web/v1/loved/albums` and `PUT`/`DELETE /apis/web/v1/album/{id}/love`, and `loved_at` (0 when not loved) on albums in album and top albums responses.
- **Loves sync with ListenBrainz and Spotify** (both optional). Only the first user's loves sync (the admin Koito creates at first start), since the tokens are that user's:
  - **To ListenBrainz:** with a ListenBrainz user token in `KOITO_LBZ_FEEDBACK_TOKEN` (and `KOITO_LBZ_FEEDBACK_URL` for a server other than listenbrainz.org), loving or unloving a track in Koito does the same on ListenBrainz straight away, and an hourly pass sends any love that didn't make it. It finds the recording with ListenBrainz's metadata lookup, falling back to the track's MBID. Loves imported from Last.fm are left alone, since ListenBrainz gets those from Last.fm itself (often under another credit, so sending them would make duplicates).
  - **With Spotify:** with `KOITO_SPOTIFY_CLIENT_ID`, `KOITO_SPOTIFY_CLIENT_SECRET` and a `KOITO_SPOTIFY_REFRESH_TOKEN` granted with the `user-library-read` and `user-library-modify` scopes, Koito syncs with your Liked Songs every 30 minutes, starting a minute after any startup import has finished:
    - Each Liked Song that matches a played track (by artist and title, trying each credited artist) is loved, dated when you liked it; songs you haven't played yet are picked up once you do. A Liked Song with the title and one of the artists of a track that's already loved counts as that love, so a love stays on the version you loved. Unliking a song removes its love only if the love came from Spotify.
    - Loving a track in Koito adds it to Liked Songs straight away (the first Spotify search result with the same title and one of its artists), and the love then counts as from Spotify, so unliking it there unloves it here. The 30-minute sync adds any Koito love that didn't make it, trying each once per run. Loves imported from Last.fm aren't added.
    - Unloving a track in Koito removes every Liked Song with that title by one of its artists, wherever the love came from. Koito remembers the unlove: if removing the song fails, the sync doesn't love the track again from it and removes it later. Liking the song again on Spotify after the unlove loves it again.
    - **Saved Albums** sync both ways with album loves by the same rules, in the same 30-minute pass and straight away from Koito, one Spotify change at a time with the track sync. Spotify often has several editions of an album (deluxe, remastered, anniversary, expanded and explicit), so albums match by title with edition notes at the end, in brackets or after a dash, left out ("Rumours (Remastered) [Expanded Edition]" is "Rumours"; "Red (Taylor's Version)" and "(Live)" aren't edition notes), and by one of the album's artists, as for tracks.
      - A Saved Album that is an edition of a loved album counts as that love, so a love stays on the edition you loved. Otherwise it loves the played album with the exact title, else the edition-free match, and the most played when several match. Saved Albums you haven't played yet are counted as "not played yet" and skipped (Koito doesn't create albums for them), and picked up once you play them. Removing a Saved Album removes its love only if the love came from Spotify.
      - Loving an album in Koito saves it on Spotify, unless an edition of it is already saved: of the search results with a matching title and artist, the exact title first, then the standard edition over deluxe or remastered ones, then the one with the most tracks. The love then counts as from Spotify.
      - Unloving an album in Koito removes every saved edition by one of its artists, except one that is also an edition of another album you love. The unlove is remembered (`unloved_albums`): the sync doesn't love the album again from an album saved before it, and removes that album if removing it failed. Saving it again on Spotify after the unlove loves it again. Merging albums keeps the later unlove.
      - Each pass logs one line: `Loves: Spotify album sync: N Saved Albums, N found in Koito, N not played yet, N newly loved, N unloved, N Koito loves added, N removed`.
    - With only `user-library-read`, Spotify refuses the changes: Koito logs it once and only reads Liked Songs and Saved Albums until restarted. Only a refused change to the library does this; a refused search doesn't.
  - Each love records its source (`lastfm`, `web`, `spotify`; empty for loves from before spin.11).
- **Last.fm loved tracks import.** A lastfm.ghan.nl `lovedtracks` JSON export in the import folder loves the matching tracks, with their Last.fm love times. A love matches by recording MBID or by artist and title (ignoring case); when several tracks match, such as the album and compilation versions, it goes to the most played one. Loves only attach to tracks that already have listens, so import the history first (in the same batch is fine: loved tracks files go last). Tracks with no match are logged and skipped.
- **One artist across spellings.** Koito matched an incoming artist by exact alias text, so "Belle & Sebastian", "The Allman Brothers Band" or "Rubén González" created a second artist next to "Belle and Sebastian", "Allman Brothers Band" or "Ruben Gonzalez" once a source spelled it differently. When a scrobble names an artist with no MusicBrainz ID and no alias matches exactly, the lookup now ignores case, accents, `&`/`and`, a leading "The" and punctuation; if several artists match that way it takes the one with a MusicBrainz ID, then the most played. Lookups that carry a MusicBrainz ID, imports of Koito exports and MusicBrainz alias checks still match names exactly, so they can't attach an ID to the wrong artist. The keys live in an indexed column (fork migration `104_artist_alias_spelling_key`), filled for new aliases at the next lookup. The spelling it matched is saved as an alias, so the artist page lists it. Merging artists keeps the merged artist's names as aliases of the target, and its MusicBrainz ID: moved to the target if the target has none, otherwise saved as a one-artist credit pointing at the target (`artist_credit_splits`, below), along with the pointers of artists merged into it before. So a later scrobble spelled the old way, or carrying the merged artist's ID, no longer brings the merged artist back. Upstream's merge keeps neither names nor IDs, and no issue is open about it (checked 2026-12-12). Spellings that differ by more than that ("+" for "and", a different word) still need a merge. The trade-off: two different acts whose names differ only by a leading "The" ("Beat" and "The Beat") now share listens when neither scrobble carries a MusicBrainz ID. Merging an artist into itself is refused.
- **One album or track across spellings.** Koito matched an incoming album or track title only against the primary title of that artist's albums or that album's tracks, so "Power, Corruption & Lies" next to "Power corruption and lies", "Déjà Vu" next to "Deja Vu", or "My Sweet Lord (2014 Remaster)" next to "My Sweet Lord - 2014 Remaster" made a second album or track. When no title matches exactly, the lookup now also checks every alias, exactly or ignoring case, accents, `&`/`and` and punctuation (unlike artists, a leading "The" counts). Only Latin, Greek and Cyrillic accents are ignored: elsewhere a mark often makes another word ("カード" and "ガード"), for artists too. For tracks it also ignores a note that only says the recording was remastered ("- 2014 Remaster", "(Remastered 2009)"), since a remaster is the same recording, so "Ripple" and "Ripple - 2001 Remaster" on one album are one track. Every other note still tells tracks apart: "Song" and "Song (Live)", "Part 1" and "Part 2", a "Mono Version", a "2014 Mix" or a "1965 Version" stay separate tracks, and so do "Old Man" and "Old Man Blues". Titles with no letters or digits (">>") only match exactly. Albums are matched within the scrobble's first artist and tracks within the album and its artists, as before; if several match, it takes the one with a MusicBrainz ID, then the most played. Albums without a MusicBrainz ID are also found this way for a scrobble whose release ID is new. The spelling it matched is saved as an alias. Keys live in indexed columns (fork migration `105_album_track_alias_spelling_key`), filled the same way as the artists'. Merging albums or tracks now keeps the merged one's titles as aliases and its MusicBrainz ID if the target has none (and a track's length if the target has none); when the target album has one, the merged album's ID is kept in `release_merged_mbids`, so a scrobble with it finds the target instead of creating the album again; loves already moved with merges. Merging an album or track into itself is refused. Upstream has the same behavior and no issue open about it (checked 2026-12-06).
- **Collaboration credits go to each artist.** A source that sends a duet or collaboration as one artist name ("Courtney Barnett & Kurt Vile", "Grimes, Janelle Monáe", "Albert King with Stevie Ray Vaughan") made it an artist of its own, so those plays counted for neither artist. When such a name matches no artist (exactly or by spelling) and carries no MusicBrainz ID, the lookup now splits it on `&`, `and`, `,`, `/`, `;`, `+`, `x`, `with`, `vs.` or `feat.`, and if every part is an existing artist, credits each of them (the first as primary). Separators need spaces around them (a comma and a semicolon only after), so "AC/DC" stays whole, and a comma before "The" doesn't split ("Tyler, The Creator"). A name that comes with a MusicBrainz ID is never split, even when MusicBrainz can't be reached. A split is saved (by the credit's spelling), so the next scrobble with that credit goes to the same artists without looking up each part; if one of them is deleted, the credit is looked up afresh. A part may contain a separator itself ("Iron and Wine & Ben Bridwell" gives Iron & Wine and Ben Bridwell); the split with the fewest parts wins. A band whose name looks like a credit stays whole: its own name matches first once it exists ("Simon & Garfunkel", "Crosby, Stills & Nash"), and a name with a part that isn't an artist ("Death and Vanilla", "Kurt Vile & the Violators" with no artist "the Violators") is never split, so a new act is only split if artists with each of its parts' names already exist. Lists of artists sent separately (ListenBrainz `artist_names`, Spotify) work as before. An artist already stored with a credit can be split with `POST /apis/web/v1/artist/{id}/split` and `{"artists": ["A", "B"]}`: each name is one artist, never split further (an existing artist with exactly that name, else one it spells differently, else a new one), its tracks and albums go to all of them (the first as primary), listens and loves stay on the tracks, and the credit's artist is deleted. Two names that find one artist are refused, as is a name that is the artist itself; nothing is created until every name has been checked. The credit's MusicBrainz ID, name and aliases, and the MusicBrainz IDs of artists merged into it, are saved as credits of the new artists, so a later scrobble with any of them goes to those artists instead of bringing the credit's artist back. Merging an artist moves its saved credits to the target (fork migration `106_artist_credit_splits`). Upstream offers `KOITO_ARTIST_SEPARATORS_REGEX`, which splits every name on a pattern whether or not the parts exist, and closed a request for splitting aliases (#88) in favour of fixing the metadata by hand (checked 2026-12-09).
- **A compilation is one album.** Koito looked for a scrobble's album only among the albums of the track's first artist, so a compilation whose tracks have different artists ("Holidays Rule", a soundtrack, a label sampler) got one album per artist, each with the same title and cover. Koito now reads the album's own artists from the ListenBrainz payload (`release_artist_names`, else `release_artist_name`, else `albumartist`; multi-scrobbler sends them for Spotify and other sources that know them). If the album artist is "Various Artists", the album is looked for among albums marked Various Artists, by title or spelling, whoever their artists are, and a new one is marked so (its page says "By Various Artists"); no "Various Artists" artist is created. Otherwise it is looked for under each album artist already in Koito, leaving out compilations they only have a track on; the album artists become the album's primary artists, and a new album gets them first. A scrobble that names album artists never falls back to an album of the track's own artist: Low's own "Christmas" is not the "Christmas" compilation with a Low track on it. The same lookups apply to a scrobble whose MusicBrainz release ID is new to Koito, among albums without one. Copies of a compilation made before this change are therefore not adopted: merge them once (spin does it with a script). Album artists not in Koito are left out rather than created, and scrobbles without album artists (the last.fm history, most Web Scrobbler plays) match by the track's first artist as before. Two different Various Artists compilations with the same title would share an album. Upstream matches the same way and has no issue open about it (checked 2026-12-12).
- **An artist keeps its MusicBrainz ID.** When a scrobble's artist ID was unknown but its name matched an artist that already had another ID, Koito logged that an ID was already there and replaced it anyway, so the artist's own ID then found nothing and the next scrobble with it could create the artist again. The artist now keeps its ID, and the listen still goes to it, as before. The scrobble's ID is not saved as a pointer to the artist the way a merge saves the merged artist's ID: two IDs with one name may well be two acts, and a name match is too weak to tie the ID to this artist for good. An artist with no ID still takes the scrobble's. Upstream has the same code and no issue open about it (checked 2026-12-20).
- **Clickable activity grid.** Each day in the activity grid links to that day's listens (on an artist, album or track page, only that item's listens). The listens page takes a `from`/`to` range in unix seconds and shows the date as its heading; the period, year, month and week controls clear it.
- **Last Played by calendar period.** The listens page (`/listens`) shows calendar periods instead of rolling ones: Day is today (midnight to midnight), Week the ISO week (Monday to Sunday, as the API's `week` counts them), Month and Year the calendar month and year. Arrows beside the date step to the previous or next day, week, month or year (not past today), and clicking the selected tab goes back to the current one. With no period it shows the most recent listens (All); old links with a rolling `period=day|week|month|year` open the period containing today. The tab underline follows what's shown, including a year, month or week picked from the dropdowns, which only list months and weeks that exist for the chosen year (52 or 53 weeks) and aren't in the future; around New Year the year list includes the ISO week-year when December 29–31 already falls in its week 1. An empty period or a page past the end says so instead of showing a blank page, Prev stops at page 1, paging forward and back always shows the right listens (rows are keyed by track and time, since two listens can share a timestamp; upstream keys them by time alone and has no issue open about it, checked 2026-12-07), and the page arrows only appear when there's more than one page. Deleting a listen asks first, removes it from the list and reloads the page, so the next page starts where this one ends. The timezone cookie the server uses for weeks, months and years is updated when the browser's timezone changes, instead of keeping the first one it saw.
- **Top charts load with a period.** Opening a top chart with no period in the URL showed an empty list (the API returns nothing without one); it now loads the past 24 hours, as the selected tab says, and the date line says "Past 24 hours", "Past 7 days" and so on, since those charts stay rolling. A chart link with a month or week but no year shows that year in the dropdowns and the date line, as the server reads it.
- **Clearer period selector.** The selected period (day, week, month, year or all time) is underlined in the primary color and the others are dimmed, and screen readers hear which one is selected.
- **Time scale on Interest over time.** The graph on artist, album and track pages has a few muted date labels along the bottom: years when it covers more than about three years, month and year when it covers more than about three months, month and day otherwise. The edge labels sit inside the card so they aren't clipped.
- **Smaller fixes.** The update check compares against the base version, so a fork build like `v0.3.2-spin.3` isn't flagged as older than upstream's `v0.3.2`; sidebar labels no longer wrap; the 404 page image loads on nested paths such as `/chart/top/x`.
- **Security and dependency updates.** Go modules with reachable known vulnerabilities are updated, CodeQL alerts are fixed (bounded request numbers, `Secure` cookie, workflow permissions), the session cookie is `SameSite=Lax` so cross-site POSTs and fetches don't carry it, every response refuses to be framed by another site (`frame-ancestors 'none'` and `X-Frame-Options: DENY`) and sets `nosniff` and a `strict-origin-when-cross-origin` referrer policy, the image's `/etc/koito` belongs to user 10001 so Koito can run as that user (not root) and a new volume gets the right owner, client dependencies are bumped, and Dependabot watches for new ones. `tar` is held at 7.5.24 in both lockfiles (`client/yarn.lock` and `docs/yarn.lock`); the remaining `tar` alerts need `tar` 8, which `node-gyp` doesn't support yet. `tar` is only reached through `fsevents` and `node-gyp` on macOS, so neither the image nor the docs site ships it. `minimatch` is on 11 in `client/yarn.lock` (through `eslint` 10.16 and `@eslint/config-array`), past the `escape()` advisory; both only run at lint time.
- **spin's branding** lives in [`branding/spin/`](branding/spin/) and is only used when built with `BRANDING=spin`.

**Database:** seven fork migrations so far, `100_loved_tracks` (a `loved_tracks` table), `101_loved_tracks_source` (where each love came from), `102_unloved_tracks` (when each track was last unloved in Koito), `103_loved_albums` (`loved_albums`, and `unloved_albums`: when each album was last unloved in Koito, which the Saved Albums sync respects), `104_artist_alias_spelling_key` and `105_album_track_alias_spelling_key` (the spelling keys of artist, album and track aliases, and `release_merged_mbids`), and `106_artist_credit_splits` (collaboration credits and the artists they were split into, and the MusicBrainz IDs of merged artists). Data from this fork no longer goes back into upstream Koito v0.3.2 as is; going back means running their Downs first (106 down to 100), which drops the loves.

**What hasn't changed:** relaying, and configuration apart from new optional settings (`KOITO_DISCOGS_TOKEN`, the ListenBrainz and Spotify loves settings above). The API and the importers only gained additions (among them the artist split above).

## What's changing

- **Going its own way.** This fork now builds what spin needs, including database changes, without staying compatible with upstream. `main` still mirrors upstream Koito and this fork's work is on `spin`, the default branch; upstream changes are merged in when they're worth it.
- **Offering changes upstream** where they're generic (the title setting, polling, the update check, the empty top charts on first load, listen rows keyed by track and time, an artist keeping its MusicBrainz ID on a name match, the session cookie's `SameSite`, the anti-framing headers and the non-root config directory), as small, separate commits.
- **Keeping dependencies current.** Dependabot opens updates; they go through the same PR checks as everything else.
- **Database changes are allowed.** The fork's migrations live in `db/migrations_sqlite/` numbered from `100_`, so they can't take a number upstream uses next. Each has a working `-- +goose Down`. Back up before running a build that adds one.

## Using it

There's no published image; build your own:

```bash
git clone https://github.com/cooperstlogic/koito-spin && cd koito-spin
docker build --build-arg SITE_TITLE=yourname --build-arg BRANDING=yourname -t koito-yourname .
```

Run it exactly like Koito (same environment variables, port and data directory); see the original instructions below and [koito.io](https://koito.io). Branding is documented in [`branding/README.md`](branding/README.md). Leave out the build args for plain Koito with this fork's features.

Issues with this fork's changes belong here; anything else about Koito belongs [upstream](https://github.com/gabehf/koito/issues). Koito is by [Gabe Farrell](https://github.com/gabehf) under the [MIT license](LICENSE); this fork keeps that license.

---

<div align="center">
  
![Koito logo](https://github.com/user-attachments/assets/bd69a050-b40f-4da7-8ff1-4607554bfd6d)

_Koito (小糸) is a Japanese surname. It is also homophonous with the words 恋と (koi to), meaning "and/with love"._

</div>

<div align="center">
  
  [![Ko-Fi](https://img.shields.io/badge/Ko--fi-F16061?style=for-the-badge&logo=ko-fi&logoColor=white)](https://ko-fi.com/gabehf)
  
</div>

Koito is a modern, themeable ListenBrainz-compatible scrobbler for self-hosters who want control over their data and insights into their listening habits.
It supports relaying to other compatible scrobblers, so you can try it safely without replacing your current setup.

> This project is under active development and still considered "unstable", which means the main branch can be unusable at times, and some breaking changes may occur. If you don't want to replace your current scrobbler
> with Koito quite yet, you can [set up a relay](https://koito.io/guides/scrobbler/#set-up-a-relay) from Koito to another ListenBrainz-compatible
> scrobbler. This is what I've been doing for the entire development of this app and it hasn't failed me once. Or, you can always use something
> like [multi-scrobbler](https://github.com/FoxxMD/multi-scrobbler).

## Features

- ⚡ More performant than similar software
- 🖌️ Sleek UI
- 🔁 Compatible with anything that scrobbles to ListenBrainz
- 🔌 Easy relay to your existing setup
- 📂 Import support for Maloja, ListenBrainz, LastFM, and Spotify

## Demo

You can view my public instance with my listening data at https://koito.mnrva.dev

## Screenshots

![screenshot one](assets/screenshot1_2.png)
![screenshot two](assets/screenshot2.png)
![screenshot three](assets/screenshot3.png)

## Installation

See the [installation guide](https://koito.io/guides/installation/), or, if you just want to cut to the chase, use this docker compose file with a minimal configuration:

```yaml
services:
  koito:
    image: gabehf/koito:latest
    container_name: koito
    ports:
      - "4110:4110"
    volumes:
      - ./koito:/etc/koito
    restart: unless-stopped
```

## Importing Data

See the [data importing guide](https://koito.io/guides/importing/) in the docs.

Before importing, it is recommended you set up any image sources you want to have enabled. You can view the configuration options for image sources in the full list of configuration options.

## Full list of configuration options

See the [configuration reference](https://koito.io/reference/configuration/) in the docs.

## Contributing

There are currently some known issues that I am actively working on, in addition to adding new features. If you want to contribute (especially more and more robust testing) feel free to fork the repository and make a pull request with your changes.

If you have any feature ideas, open a GitHub issue to let me know. I'm sorting through ideas to decide which data visualizations and customization options to add next.

You can also donate money to me, @gabehf, the primary developer, via the "sponsor" or "ko-fi" buttons, and I will spend that money on luxurious trips and fine cuisine in foreign countries, or rent.

## Albums that fueled development + notes

More relevant here than any of my other projects...

Not just during development, you can see my complete listening data on my [live demo instance](https://koito.mnrva.dev).

#### Random notes

- I find it a little annoying when READMEs use emoji but everyone else is doing it so I felt like I had to...
- About 50% of the reason I built this was minor/not-so-minor greivances with Maloja. Could I have just contributed to Maloja? Maybe, but I like building stuff and I like Koito's UI a lot more anyways.
