# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Changed

- `github.com/gorilla/websocket` 1.5.1 → 1.5.3 (indirect, via discordgo); it no longer pulls `golang.org/x/net`, which leaves `go.mod` with five indirect modules.
- `config.reference.json` lists `SessionActions`, `Prometheus` and `BinSync`, the three sections it was missing, and a test now decodes both reference files and checks that every option has its section (it had drifted since the sections were introduced).

### Fixed

- `Mode.String()` was off by one (G1 printed "G2") and panicked on ZZ; out-of-range modes now print `Mode(n)`.
- Diva defense interception points were never saved or read: the queries used `guild_characters.char_id` instead of `character_id`.
- Rookie/return guilds: `AddMember` used an `ON CONFLICT` target with no matching constraint, so nobody could join; the leaderless guilds were also invisible to `GetByID`/`GetByCharID`/`ListAll`. Joining while in another guild is now refused.
- `OperateGuild` sent two ACKs for the avoid-leadership actions; RP donations are capped at the character's balance instead of wrapping the unsigned counter.
- The guild Partnya list panicked for a guildless character, and offered cats still on their treasure-hunt cooldown while withholding the rested ones.
- `SetCourse` on an alias-less numeric slot (e.g. "13") panicked for an online character; such a slot is now refused as disabled.
- Sign-session `Validate` with token id 0 bound two arguments to a one-placeholder query and always failed.
- Admin audit dropped `Uint32`/`Uint8`/`Time` fields (the target user id among them) and rendered floats as `<nil>`; the target is no longer repeated in the detail.
- Screenshot upload always answered 500 for a new token (the path check required the file to exist), a missing screenshot answered 200 with an empty body instead of 404, and a relative `OutputDir` such as `./shots` could loop forever in the path check.
- `nullcomp` returned `(nil, nil)` for input shorter than its 16-byte header, so `ImportSave` accepted a truncated savedata; it is now an error.
- `GET /api/ss/bbs/{id}` matched its token pattern unanchored and without the early return, so a punctuated id (`a.b`, `abc-def`) was answered 400 while still serving `a.b.jpg` from the screenshot directory; the token is now matched whole and a refused one stops there.

### Changed

- Test coverage raised from 75.1% to 84.6% (tests only, chiefly channelserver handlers, `server/api`, `server/setup` and `signserver` repos); the CI floor moves from 74% to 82%.

- Configuration no longer depends on `github.com/spf13/viper`: `config.json` is decoded with `encoding/json` over a JSON defaults document (`defaultConfigJSON()`), which removes viper and its eight indirect modules (`afero`, `cast`, `fsnotify`, `mapstructure`, `pflag`, `gotenv`, `go-toml`, `yaml`) from the build. Behaviour is unchanged for a valid file; a key written with the wrong type is now rejected with the field named instead of being coerced.

- `golang.org/x/net` 0.64.0 → 0.65.0 (indirect, via discordgo). The audit also confirmed `github.com/lib/pq` v1.12.3 is a genuine upstream release and actively maintained (SCRAM, `pq.As`, `pq.NewConfig`), not a fork; `pq.Array`, `pq.Error` and `pq.QuoteIdentifier` are the only APIs Erupe uses.

- Routing moved from the archived `github.com/gorilla/mux` and `github.com/gorilla/handlers` to the standard library `net/http.ServeMux`, CORS, access-log and recovery middlewares written in `server/api`. `Start()` and the routing tests now build the same route table (`registerRoutes`), so a test cannot pass against a copy the server does not serve. A method mismatch now answers 405 where gorilla answered 404, and the API responds 500 instead of dropping the connection on a handler panic.

- Dependency refresh: `golang.org/x/crypto` 0.54.0 → 0.61.0 and `golang.org/x/text` 0.40.0 → 0.45.0 (with `x/net` 0.64.0 and `x/sys` 0.51.0 pulled in), the only modules that were behind. Build, `go vet`, `go test -race ./...` and `golangci-lint` are clean; no API used by Erupe changed.

- CI coverage floor raised from 50% to 74% (the suite reaches 75.2% with the test database attached). New tests cover the `erupe-cli` read-only commands, the channel server's connection capture (`startCapture`, `NewSession`), and the screenshot route served through the real router.

- Durable per-character savedata snapshots (#77): `savedata_snapshots` keeps complete timestamped copies (compressed save and its checksum, the character fields the save writes, and the house columns), taken on a save that changed the data once `SavedataBackups.Interval` has passed — real time, not the game-world clock, which jumps with events. Retention keeps the newest `MaxPerChar` and drops anything past `MaxAgeDays`; the newest is always kept. Browsable, downloadable and restorable with `GET|POST /v2/admin/characters/{id}/snapshots*` and `erupe-cli snapshots`, with `admin:users` scope and audit. A restore captures the state it replaces first, so it is reversible, and is refused while the character is logged in (its client would overwrite it). No file-injection path: a hand-written `.bin` needs the right nullcomp compression and hash, which is how characters get lost.

## [9.8.0] - 2026-12-12

### Added

- Self-service character transfer: `GET /v2/characters/{id}/export` now returns a versioned export the player can download themselves (enabled by `SavedataExport.Enabled`, gated by `SavedataExport.MaxExportsPerHr`, refused for unfinished characters, a failing save checksum, or a pending import), and `POST /v2/characters/{id}/import-token` lets the player issue their own one-time import token (`SavedataExport.TokenTTL`, `MaxTokensPerHr`) instead of asking an operator for `saveutil grant-import`.
- `ImportSave` now verifies the exported `savedata_hash` against the decompressed blob and rejects a mismatch with 400, so neither a corrupt nor a tampered save can be imported.
- Localizable database content (#37): text columns in content files accept a language map (`{"jp": "…", "fr": "…"}`) as well as a plain string. It is stored as JSON in the existing text column and resolved per session with the same fallback as quest JSON, so existing rows and files keep working. First surfaces: gacha shop names and gacha roll names, gift-box distribution names/descriptions (including the description packet), campaign titles/rewards and categories, and tournament names, cup names/descriptions and sub-event names. The admin API (`/v2/admin/distributions`) also accepts a language map for `eventName`/`description`, stores it the same way, and answers with the text resolved to the server language; a value that would not fit the packet's length prefix is rejected with 400.
- Operator API keys (#53 phase 2): `POST /v2/admin/api-keys` issues a scoped key for its own account, `GET` lists the caller's keys and `DELETE /v2/admin/api-keys/{id}` revokes one (effective immediately; another owner's id answers 404). The plaintext token, prefixed `erupe_`, is returned once and stored only as a SHA-256 hash; scopes (`admin:users`, `admin:events`, `admin:raviente`, `admin:content`, `read:players`) restrict a key to its routes, and an admin scope still requires `users.op`, so demoting an account disables its keys. Session tokens from `/v2/login` are unchanged. A key-shaped credential missing its repository fails closed instead of falling back to the session table.
- Persistent audit trail (#53 phase 3): `s.audit` now also writes to the `admin_audit` table, with the acting account, the API key used, the action, a target and the client address. `GET /v2/admin/audit` reads it back, newest first, filtered by `limit` and `actor`. Revoking a key keeps its history (the key reference is nulled, the row is kept).

- Server-written mail is localized (#37): the guild acceptance/rejection/kick and withdrawal notices are sent in the recipient's language, with English and Japanese forms and an explicit **English** fallback — `LocalizedString.Resolve` tries `jp` before `en`, which would serve a French player a Japanese sentence. The guild name is formatted after resolution, so a language never gets half a sentence. Machines without a stored Japanese font may see the Japanese form as the default `jp` server language rather than ascii; the English form is used for every language that is not `jp`.
- System mail you write yourself, in each recipient's language: `POST /v2/admin/mail` takes `subject`/`body` as plain strings or language maps (`{"en": "…", "jp": "…"}`) and resolves them per recipient at send time, to character IDs, an account's characters or everyone. Capped at 5,000 recipients, selection resolved before anything is written, partial failures reported with what was sent. The subject slot is 15 CP932 bytes on the mail list, so a longer one is refused instead of silently cut.
- `PATCH /v2/admin/users/{id}` accepts `language` (the same preference the in-game language command writes; empty clears it), so an operator can fix a player's language without waiting for them to log in. `erupe-cli` gains `mail` and `lang`.
- `common/i18n` holds the language type shared by the channel server and the API, and the language codes a player can choose are now one list for both the language map keys and the in-game command.

- Shop and event-quest editing through the operator API (#16, closing #53's remaining items): `GET|POST /v2/admin/shops/{type}/{id}` and `PATCH|DELETE /v2/admin/shops/{type}/{id}/{item}` edit one `shop_items` row at a time, with the row id given (never generated, since purchase counters key on it), immutable once created, taken ids answering 409, and a tab above the client's 256-row cap reported as `truncated` rather than silently cut. `GET /v2/admin/event-quests`, `PATCH /v2/admin/event-quests/{id}` and `POST /v2/admin/event-quests/reset` change one row's schedule or restart the rotation for the whole table in one call. All are under `admin:content`, next to `content/reload` — the same job one row at a time — and audited. `erupe-cli` gains `shop list|add|set|delete` and `eventquest list|set|reset`.
- `LoginNotices` edits apply without a restart: a PATCH to `/v2/admin/config` writes the option through to the running config under the lock that guards it, so the next sign-in and the next launcher payload serve the new notices. The config editor marks such options `hotReload` and never reports them pending; every other option still waits for a restart, and a file edited by hand behind the API's back still reports pending. This is the last item of #16.

### Fixed

- Disconnects with "There was an error receiving data. Please relog. (10054)" when walking into a busy stage: `QueueSend` blocked the handler when a session's 20-packet send queue filled, so a crowd walk-in stalled the handler fanning out objects, every other session's queue filled in turn, and the connection ended. Relaying packets (state, position, object adds) are now dropped at once when the queue is full; ACKs, chat and mail wait up to 2 s before the session is ended deliberately. `sendLoop` also ends the session on a write error instead of retrying, and a session warns when too many of its requests stay unacknowledged (early sign the client stopped reading).
- Scenario JSON now round-trips losslessly (#40): 145,376 of 145,376 retail scenarios survive `.bin` → JSON → `.bin` (was 9,166). The parser keeps empty entries and the declared header count, preserves the chunk1 NPC dialog script after the `0xFF` sentinel, stores strings that are not valid CP932 as `raw_strings` instead of dropping them, recognises JKR-compressed chunk0 files (previously misread as inline), and preserves the size field, a trailing zero chunk2 size, and the rare missing sentinel. The new optional JSON fields (`tail`, `raw_strings`, `count`, `size`, `no_sentinel`, `chunk0.jkr`) only appear when a file needs them. `retailBaseline` for scenarios is raised to 145,376.
- `docs/openapi.yaml` is back to version `2.0.0`, from `2.4.0`. The four minor bumps were made one per PR, but every change since 2.0.0 was additive — new paths, new optional fields, new schemas — which no client can observe, and nothing in the repository or the CI reads the field. The version is now bumped only for a breaking change, and only when a release is cut, so it identifies a published contract rather than a point in the development history.
- `erupe-cli` reaches parity with the admin API: `key list|create|revoke`, `users`, `op`, `rights`, `ban`, `unban`, `notice list|add|delete`, `distribution list|get|add|delete`, `event list|start|stop`, `content reload`, `config show`, `audit` and `version`. Flags may follow positional arguments (`erupe-cli op 4 on --server URL`), which the flag package alone would ignore.
- Session actions in the operator API (#53 phase 3): `POST /v2/admin/players/{charID}/kick` disconnects a player (not a ban), `POST /v2/admin/channels/{port}/reload` re-sends a stage to everyone in it, `POST /v2/admin/users/{id}/courses` toggles a subscription course by name through the `mhfcourse` mapping, `PUT /v2/admin/characters/{id}/keyquest` overrides the key quest and `POST /v2/admin/players/{charID}/teleport` moves a player to another stage. The two destructive ones need the `admin:users` scope **and** `SessionActions.AllowKeyQuest`/`AllowTeleport`, both off by default; `SessionActions.Enabled` turns the whole family off. Every action is audited with actor, key and target.
- `erupe-cli` gains `kick`, `reload-stage`, `course`, `keyquest` and `teleport`.
- Live updates, metrics and Discord administration (#53 phase 4). `GET /v2/admin/stream` is a server-sent events feed of `ready`/`snapshot` frames (players and Raviente together), authenticated with the normal bearer header so it is read with `fetch()` streaming; no `?token=` query parameter. `GET /metrics` exports Prometheus text format (build info, uptime, database ping, players, channels, Great Slaying state, operator API latency and status counts) behind `Prometheus.Enabled`, off by default. The Discord bot gains `/status`, `/players`, `/ravi-start`, `/ravi-stop`, `/event-start` and `/event-stop` backed by the operator HTTP API with a dedicated scoped key (`Discord.AdminAPIKey`) and Discord role checks (`Discord.AdminRoleIDs`). `docs/multi-instance.md` records why one process per database is the supported deployment and what a remote registry would need.
- `docs/openapi.yaml` covers API keys, the audit trail, the metrics endpoint and the event stream, and documents the two bearer credentials.

### Fixed

- The wire encoding is now named CP932 everywhere instead of Shift-JIS (#55): `stringsupport.UTF8ToSJIS`/`SJISToUTF8`/`SJISToUTF8Lossy` are `UTF8ToCP932`/`CP932ToUTF8`/`CP932ToUTF8Lossy`, and every comment, doc and error message says CP932 (Windows-31J). Behaviour is unchanged — `japanese.ShiftJIS` from x/text always was CP932 — but the old name invited a "fix" to a strict Shift-JIS table, which cannot encode `①`, `ⅰ`, `髙` or `～` and would have dropped them from Japanese names. Renaming exported Go symbols is a breaking API change for forks; only `erupe-ce/common/stringsupport` callers are affected.
- `BuildRengokuBinary` (JSON Hunting Road config) left the per-slot spawn candidate count array zeroed, so any server using `rengoku_data.json` served a binary that instantly crashed real clients on Hunting Road entry (#30, previously Mezeporta/Erupe#206). The flat `spawn_tables` schema also couldn't represent retail's multi-candidate spawn slots: it is replaced by `spawn_pools` (`RoadConfig.SpawnPools [][]SpawnTableConfig`), where each floor's `spawn_table_index` selects a pool the client rolls between via `spawn_weighting`; existing `spawn_tables` files keep working and are read as one-candidate pools. `writeSpawnSection` now writes real per-slot counts (always >= 1), `validateRengokuConfig` rejects empty pools, and `parseRengokuBinary` rejects zero-count slots instead of only checking pointer bounds. The JSON fallback also serves `ECD(JKR3(raw))` like retail, since the client always decompresses; the raw binary was being served uncompressed, which made the road unusable once the crash was fixed.

## [9.7.0] - 2026-12-05

### Added

- Config editor at `/admin`: operators edit `config.json` from the browser, every option described and validated, the previous file kept as `.bak`; `GET`/`PATCH /v2/admin/config`. Closes #10.
- Startup warning for `config.json` keys Erupe ignores (misspelt options, or in the wrong section).
- Quest JSON carries every section the client reads (#40), recovered from the Wii U client's quest loader: the quest flow script, flow messages, monster respawn points, fishing spots and fish catch tables, player start positions, the full quest area (3 groups of map sections), and the header and main-property fields that were dropped (`header_ext`, `main_ext`, and the `unk_*` fields of spawns, stages, rewards, area mappings, gathering points and facilities). On the full retail set, 54,964 of 54,977 quests now round-trip `.bin` → JSON → `.bin` with the same data for the client; the rest hold unreachable leftovers. Layout in `docs/quest-file-format.md`.
- Operator API for live game state: `GET /v2/admin/players`, `GET /v2/admin/raviente`, `PUT|POST /v2/admin/raviente/start` and `DELETE|POST /v2/admin/raviente/stop`. A `GameControl` bridge lets the API reach the in-memory channel servers without depending on channel internals.
- New `erupe-cli` operator client: `login`, `status`, `players`, and `ravi status|start|stop`, talking to the HTTP API only. It is included in the Linux and Windows release archives next to `erupe-ce` and `binsync`.

### Fixed

- Channel sessions no longer outlive their connection: a client that disconnected without logging out (closing the game, a network drop) left its send loop polling every `LoopDelay` ms forever, keeping the session in memory. The send loop now waits for packets instead of polling and stops when the session ends. With `LoopDelay` 0, as in the tests, those loops spun at full speed, which made the `channelserver` tests take over two minutes on CI's 4 cores (now about 20 s). Also fixes a data race between assigning a new session's object ID and a logout removing another session.
- Quest loading slow since 9.5.0 on installs that keep their data in `bin/` (#38): the data directory was re-resolved on every quest, scenario and save load, each time reading the whole `bin/quests` listing (about 55,000 files, ~15 ms per call), so a quest board page after a restart could time out. The directory is now resolved once at config load, and the check stops at the first file. Workaround on older versions: set `"BinPath": "./bin"`.
- Quests compiled from JSON now have the structure the client expects: a 0xC0-byte header (the main quest properties overlapped header fields 0x86–0xBF), separate counts for area mappings, facilities, gathering points and transitions (0x7D–0x7F were written as 0), terminated large monster and map section lists, and valid pointers for the quest area, messages, respawn points and fishing spots (null, or pointing into the supply box, before). Roman numerals Ⅰ–Ⅹ are written with the CP932 codes retail text uses.
- `!ravi start` reported "No one has joined the Great Slaying" even with players signed up: the Raviente semaphore lookup required the legacy `...3` suffix, but ZZ clients create `...k5`. It now matches any `hs_l0` semaphore and picks the one with the most clients; the damage multiplier no longer divides by zero and uses fractional division.
- Shift-JIS server text now transliterates accented Latin characters to ASCII (`é`→`e`, `œ`→`oe`, `«`→`"`) instead of dropping them, so French/Spanish/German chat, mail, quest and scenario strings stay readable. Characters with no ASCII equivalent (emoji, ...) are still dropped.
- Release notes gave a `docker pull` command for a tag that doesn't exist (`ghcr.io/Houmgaor/Erupe:v9.6.2`); they now name the first tag the release pushed (`ghcr.io/houmgaor/erupe:9.6.2`).

### Changed

- Minimum Go version: 1.25 → 1.27 (Go 1.25 is end-of-life). The Docker builder and CI workflows use 1.27 as well.
- `questconv export --verify` compares what the client reads from the original and recompiled quest (`ClientQuestView`, independent of section placement) and reports original data no section reads; it compares scenarios chunk by chunk after JKR decompression, so a recompressed chunk no longer counts as a mismatch, and reports recompile errors (`verify_compile_error`) apart from content mismatches. New opt-in `TestRetailRoundTrip` (`ERUPE_RETAIL_BIN=<dir>`) measures the `.bin` → JSON → `.bin` round trip on real data against a recorded baseline: 54,964 of 54,977 quests and 9,166 of 145,376 scenarios survive (#40).

## [9.6.2] - 2026-10-21

### Added

- Windows release builds carry the Erupe version in the `.exe` file properties (#45); `/version` and `/v2/server/info` now report it too, and the startup log takes it from the build instead of a hardcoded string.

### Fixed

- Diva Defense interception reward list (felyne attendant, "Check & Claim Rewards") used a `u32` count and 12-byte entries; the client expects a header byte, `u16` counts, 11-byte entries and a ranking section, so it read past the response and corrupted the character's save (HR reset, garbled name) (#46).

## [9.6.1] - 2026-09-27

### Deprecated

- `DisableSoftCrash` (misleading name) is ignored, as it has been since 9.4.0 despite that release's notes; Erupe now warns about it at startup. Use `DisableShutdownCountdown`.
### Removed

- Releases no longer attach `SCHEMA.sql`: it was only the `0001` baseline, without the later migrations, and the schema is embedded in the binary and applied automatically.

### Fixed

- Migrations apply again on a database created as WIN1252 (#25): `0026` had katakana in a comment, which PostgreSQL rejects before running the statement, so the server would not start. Migration files are now plain ASCII, a test keeps them that way (the same failure came from an arrow in `0002` in #198), and startup warns when the database encoding is not UTF8, since Japanese seeds and game text cannot be stored there either.
- Data race on the channel's session map: login and logout read its size for the player count without the lock, which could corrupt the count under concurrent logins and made `TestConcurrent_MultipleSessionsSaving` flaky under `-race`.

## [9.6.0] - 2026-09-27

### Added

- Content files: an operator can keep game content (shop rows, exchange and prize lists, event quests, campaigns…) as `game-data/content/<table>/*.json` and Erupe synchronises the tables to them on every start and on `POST /v2/admin/content/reload` — no restart, no SQL. The format is the seed format, so copying `server/migrations/seed/shop_items/road.json` into the content directory is the starting point; a file declares a `key` (rows are updated in place, keeping their `id` and the purchase counters that reference it) and optionally a `scope` (rows it owns; unlisted ones are deleted). Each file is one transaction; a bad file is reported with its name and the server keeps running on what the database holds. Off unless the directory exists; `ContentPath` in the config overrides the location. Second step of #16.
- JSON seed format alongside `server/migrations/seed/*.sql` (from Mezeporta/Erupe#205): plain tabular seeds are now `seed/<table>/*.json` — one directory per table, one object per row, a `comment` documenting every column — loaded by `server/migrations/seed_json.go`; `GachaDemo`, `DistributionDemo` and `TournamentDefaults` stay SQL. Verified row for row against the SQL they replace on a scratch database. The shipped files declare their natural `key` so they double as content-file templates.
- Configurable RP accrual intervals (#12): `GameplayOptions.RPAccrualNormalSeconds` / `RPAccrualCafeSeconds` (defaults 1800 / 900 seconds of play per RP, carried remainder kept); RP is capped at `MaximumRP` without overflow.

### Fixed

- House theme no longer disappears (#21, #92): a renovated house with no theme record got `0xFFFF` parts and rendered invisible, and a theme change sent after a purchase in the same visit wiped the owned themes. The interior record is now merged instead of overwritten, with the default theme for an empty or stale record.
- `seed/shop_items/road.json` carries the `0026` revert of item 9958 (Superior Ticket: cost 20, quantity 1, `road_fatalis` 999) — the JSON conversion predated it — and no longer lists five limited-tab rows twice (`item_id` 10750, 13508, 14705, 15027, 15028), which showed each item twice in game. Migration `0028` removes those copies from existing databases, keeping purchase counters.

## [9.5.0] - 2026-09-19

### Added
- Operator REST API under `/v2/admin` (same bearer token as players, plus `users.op`): account search/detail, op and rights changes, password reset, ban/unban, login notices, gift-box distributions with items, and event cycles (start/restart/stop Festa, Diva, VS, MezFes). Every mutation is logged with the operator's ID. Notices live in a new `notices` table (migration `0027`) and are appended to the static `LoginNotices` at sign-in and in the login payload, so an announcement no longer needs a config edit and a restart. Documented in `docs/openapi.yaml` and the wiki. First step of #16.
- Erupe can now host the game-file tree clients sync from (`API.PatchTree: {Enabled, Root}`, package `server/patchtree`): serves `/mhf_file.php?key|chk` and `/mhfdat/…` from the API port with the exact shapes `mhl.dll` and mhf-outpost issue, regenerates the CRC32 manifest on startup when any file is newer than it, and advertises `http://<Host>:<API.Port>` as `API.PatchServer` unless one is set. `cmd/patchtree` generates the same manifest for trees hosted elsewhere.
- `docs/patch-server/`: manifest generator (`genMhfKey.py`) and nginx example for hosting the game-file tree; README "Client Setup" now points to the wiki page *Client Distribution* (mhf-outpost vs original launcher, `API.PatchServer`, `PatchServerManifest`/`PatchServerFile`).
- Remote quest/scenario/road data sync (`server/binsync`, `cmd/binsync`, setup wizard "Sync Now"): downloads JSON data from a self-hosted HTTPS manifest, verifying each file's SHA-256 and its content via Erupe's own `CompileQuestJSON`/`CompileScenarioJSON`/`BuildRengokuBinary` before installing it, so a bad or corrupted fetch never overwrites known-good local data. Replaces the old single static catbox.moe archive link as the primary distribution path (kept as a manual fallback). See `docs/binsync-format.md`.
- `cmd/questconv`: producer-side tooling for whoever curates the remote data set — bulk-converts retail `.bin` quest/scenario files to `.json` via the existing `ParseQuestBinary`/`ParseScenarioBinary`, with an optional `--verify` round-trip check, and generates the `manifest.json` `binsync` consumes.
- `config.ResolveBinPath`/`Config.ResolvedBinPath()`: the quest/scenario/road data directory is now self-documenting (`game-data/` by default) instead of `bin/`, which predates JSON support and no longer describes what's stored there. An existing populated `bin/` directory is detected and kept automatically — no config.json changes needed on upgrade.
- `handleMsgMhfGetUdGuildMapInfo`/`handleMsgMhfGenerateUdGuildMap` (guild interception map generation and retrieval for Diva Defense) — both were unconditional-fail stubs. Adds the procedural map generator and repository layer (`GuildRepo.GetInterceptionMaps`/`SaveInterceptionMaps`, backed by the `guilds.interception_maps` column provisioned by migration `0017_diva.sql`) on top of the packet layer authored by wish on the community `feature/diva` branch — preserved as tag `feature-diva-tip` / branch `archive/feature-diva`. Diva Defense design and contributions by wish, stratic-dev, Samboge, Re-Nest, and Houmgaor.

### Fixed

- Reverted `0024_fix_road_shop_item_9958.sql` (new migration `0026_revert_road_shop_item_9958.sql`, plus the matching seed row). Item 9958 is スペリアチケット (Superior Ticket), not a bulk consumable: its nonzero `road_fatalis` is the Fatalis-kill gate the client renders, not a stray value, so rewriting the row to `cost=1/quantity=999/road_fatalis=0` turned a gated single ticket into an ungated 999x bulk purchase. The revert is guarded on the row still matching what 0024 wrote, so a deployment that has since retuned the item keeps its own values.
- `ShopRepository.GetShopItems` now returns rows `ORDER BY cost ASC, id ASC` instead of an unordered scan. Because `handleMsgMhfEnumerateShop` truncates oversized item shops at `maxItemShopRows`, PostgreSQL heap order was deciding which rows reached the client — so a row could silently disappear from a shop after any `UPDATE` or `VACUUM` moved it past the cut. Sorting by cost keeps cheap consumables in the surviving prefix and makes the result stable across restarts.
- `cmd/protbot`: `MSG_MHF_ENUMERATE_QUEST` opcode was `0x009F`, one below its real value `0x00A0` (160th entry of `network.PacketID`), so the quest-list scenario sent the wrong packet.
- `handleMsgMhfSetUdTacticsFollower` had an empty body that sent no ACK at all (guaranteed client softlock for that packet), and its packet's `Parse()` unconditionally returned an error so the handler was never even reached. Implemented `Parse()` (AckHandle + 4 unknown uint16 fields) and a simple-succeed ACK.

## [9.4.2] - 2026-08-20

### Changed

- Default `LoginNotices` banner in `config.reference.json` now points players at `Houmgaor/Erupe` instead of the archived `Mezeporta/Erupe`. This string is shown in-game on login, so operators who copied the reference config were advertising a read-only repository.
- Repository links in `README.md` (CI/release badges, clone URL, release downloads, Erupe Wiki) now point to `Houmgaor/Erupe`, the maintained repository since `Mezeporta/Erupe` was archived. The upstream wiki was mirrored to this fork first, since a wiki does not transfer with a fork.
- The Mezeporta Square Discord links in `README.md`, `CONTRIBUTING.md`, and `SECURITY.md` now state that the community supports Erupe only up to 9.3.0-beta and does not endorse later changes; vulnerability reports for this fork are routed to Mogapedia's Discord.

### Fixed

- The house theme (the applied-remodel bitfield) can no longer be silently dropped on save (`handleMsgMhfUpdateInterior`, `HouseRepository.UpdateInterior`). `house_furniture` holds the only server-side copy of that bitfield — it is the leading u32 of the 20-byte interior record, which `lbb_remodel_check` tests as `field & (1 << (n-1))` — so any partial write loses the theme on the next `LoadHouse`. The handler now stores the record only when it is exactly `interiorRecordSize`, instead of accepting anything up to 64 bytes, and the repository reports the `UPDATE` matching no row rather than returning success. A successful store is logged with the decoded bitfield, so a theme that fails to persist is diagnosable without a packet capture. Record layout confirmed against the symbolicated Wii U build: `snj_db_get_housedata` expects `snj_db_analyze_interior() + 0xDB` = 239 bytes for a house visit, split 200 (tier+data) / 19 / 20 (interior), matching Destination=3 byte for byte.
- Entering your own house is possible again for a character who has never decorated one (`handleMsgMhfLoadHouse`, Destination=9). `house_furniture` is NULL until the client sends `MSG_MHF_UPDATE_INTERIOR`, which it only does from *inside* the house, so the failed ACK added in bc52649f to stop the #192 crash also made the house permanently unreachable — the client showed 「データの取得に失敗しました」 ("Failed to retrieve data") and stayed put. Erupe now answers with the empty-interior record the client itself uses (remodel bitfield 0, then eight `0xFFFF` slots): 0 is a valid furniture index, which is why the old 20-zero-byte placeholder crashed, whereas `0xFFFF` is the client's own "empty slot" sentinel. Layout read off the symbolicated Wii U build (`snj_db_analyze_interior`, `snj_db_set_houseinterior`, `Lb_load_interior`); confirmed live against the real ZZ client, which now loads stage `sl2Ms173p0a0u211111` and stays connected.
- Legacy API routes `/login`, `/register`, and `/character/{create,delete,export}` are now POST-only (matching their `/v2` equivalents), so bare `GET` probes from internet scanners get a 405 instead of reaching the handler and failing body decode. Those decode failures are also downgraded from `Error` (which attached a full stacktrace) to `Debug`, since a malformed request body is a client error, not a server fault — this was the sole source of the recurring `ERROR JSON decode error {"error": "EOF"}` log spam.
- Channel-server recv-loop disconnects (`sys_session.go`) no longer log at `WARN` for routine cases: pre-auth probes (`charID == 0`, e.g. port scanners on the channel port) drop to `Debug` and authenticated-player network resets to `Info`, keeping genuine errors visible.

### Removed

- CodeQL badge from `README.md`. Code scanning is not configured on this repository and the upstream configuration was GitHub default setup, which does not transfer with a fork, so the badge could only ever render "no status".
- `stable/v9.2.x` branch and its `SECURITY.md` supported-version entry — the branch had been untouched since 2026-02-08 and 9.2.x is well past the current 9.4.x release line.

## [9.4.1] - 2026-07-15

### Changed

- Default `LoginNotices` banner (`config.reference.json`) now reads "9.4.1" instead of the stale "SU9.3".
- Default `LoginNotices` banner bullet points: "Report bugs on Discord" → "Get help on Discord", "Fork the code on GitHub" → "Find the code on Mezeporta/Erupe (GitHub)", dropped "Test everything", added a "Maintained with love by the Mogapedia and Mezeporta communities" closing line, and reworded the intro from "Erupe is experimental software" to "Erupe is a community implementation for the Frontier server".

### Added

- `DebugOptions.QuestTools`'s `MSG_SYS_CAST_BINARY` quest-payload logging now also dumps the full raw hex (plus sender char ID) alongside the existing best-effort XYZ decode, so the real struct layout can be read directly instead of guessed. Used this to confirm the payload bundles one position record per party slot (player + AI companions), each tagged with an incrementing slot ID — the existing fixed-offset decode was only ever reading slot 1.

### Removed

- Orphaned `schemas/bundled-schema/` directory, superseded by `server/migrations/seed/` and drifted out of sync with it; also its dead volume mount in `docker/docker-compose.test.yml`.
- Orphaned root-level `savedata/` placeholder directory (unused by any code path); also its `cp` step in `release.yml` and its `.gitignore` rule.
- Stale `www/` references (`.gitignore`, `Dockerfile` comment, CI artifact upload) left over from the removed LauncherServer, plus the never-present `config.json` from the same CI artifact list.

### Fixed

- `DebugOptions.QuestTools`'s `Coord` debug line blindly read a fixed offset (20) of the `MSG_SYS_CAST_BINARY` quest payload regardless of what was actually there, silently aliasing a different entity's own position field whenever the payload wasn't a plain party-slot message. Now locates party slot 1's record explicitly by its own ID tag before decoding XYZ from it.
- `DebugOptions.DivaOverride` had no registered default, so it fell back to Go's zero value (`0`) — which the diva handler treats as "force an empty/inactive schedule", not neutral. Diva Defense appeared completely absent to players on any server that didn't explicitly set it to `-1`. Default is now `-1`, matching `FestaOverride`.
- `common/decryption.UnpackSimple` only implemented JPK type 3 (LZ) decompression; type 4 (HFI: Huffman+LZ) payloads were returned unchanged, so `rengoku_data.bin` files built with HFI compression failed structural validation at startup (`rengoku: invalid magic 4a 4b 52 1a` — the untouched JKR container header) even though the raw file was still served correctly to clients. Added an HFI decoder so the startup summary (floor/spawn-table/monster counts) now parses correctly for both compression types.
- `ParseQuestBinary`/`CompileQuestJSON` treated a reward table's item-list pointer as relative to the reward section, but every retail quest binary stores it as an absolute file offset — `parseRewardTables` overshot past EOF on every single retail `.bin` (`reward item list truncated`), making JSON conversion of retail quests impossible. Parser and builder now agree on absolute offsets, matching `questfile.bin.hexpat`.
- `ParseQuestBinary` read large monster spawns directly from `largeMonsterPtr` as a variable-length, 0xFF-terminated list. Retail actually stores a fixed 16-byte pointer block there (8 bytes header + absolute pointers to a 5-slot ID array and a 5-slot 60-byte spawn array, per `questfile.bin.hexpat`'s `largeMonsterPointers`). Reading the wrong region either truncated outright or silently produced nonsense spawn data (e.g. `spawn_amount` in the billions) on almost every retail quest that "succeeded". Parser and builder (capped at 5 slots, matching retail) now agree on the real layout.
- `ParseQuestBinary` aborted the entire quest parse if any of the 8 optional quest-text pointers (title/description/success-fail conditions/etc.) was unreadable. A handful of retail quests (arena-style quests with no day/night variant, e.g. `64551`/`64552`) leave some of those slots holding non-pointer leftover data instead of a clean `0`. Such a slot is now treated as "no text" instead of failing the whole quest, the same way a literal null pointer already is.

## [9.4.0] - 2026-07-13

### Added

- Reverse-engineered user binary data types from `mhfo-hd.dll` via Ghidra: type 1 = character name (max 17B SJIS), type 2 = player profile with self-introduction (208B), type 3 = equipment/appearance snapshot (384B). Added structured parsing with size validation warnings to `handleMsgSysSetUserBinary`.
- French (`fr`) and Spanish (`es`) server language translations. Set `"Language": "fr"` or `"Language": "es"` in `config.json` to activate.
- `TestLangCompleteness` uses reflection to verify that every string field in `i18n` is populated for all registered languages — catches missing translations at CI time rather than silently serving empty strings in-game.
- Server-generated strings (commands, mail templates, Raviente announcements, Diva bead names, guild names) are now split into one file per language (`lang_en.go`, `lang_jp.go`, etc.). Adding a new language requires only a single self-contained file and a one-line registration in `getLangStrings` ([#185](https://github.com/Mezeporta/Erupe/issues/185)).
- Hunting Tournament system: all six tournament handlers are now fully implemented and DB-backed. `MsgMhfEnterTournamentQuest` (0x00D2) wire format was derived from `mhfo-hd.dll` binary analysis. Schedule, cups, sub-events, player registrations, and run submissions are stored in five new tables. `EnumerateRanking` returns the active tournament schedule with phase-state computation; `EnumerateOrder` returns per-event leaderboards ranked by submission time. `TournamentDefaults.sql` seeds cup and sub-event data from live tournament #150. One field (`Unk2` / event_id mapping) remains unconfirmed pending a packet capture ([#184](https://github.com/Mezeporta/Erupe/issues/184)). Database migration `0021_tournament` (`tournaments`, `tournament_cups`, `tournament_sub_events`, `tournament_entries`, `tournament_results`).
- Return/Rookie Guild system: new players are automatically placed in a temporary rookie guild (`return_type=1`) and returning players in a comeback guild (`return_type=2`) via `MSG_MHF_ENTRY_ROOKIE_GUILD`. Players graduate (leave) via `OperateGuildGraduateRookie`/`OperateGuildGraduateReturn`. Guild info response now reports `isReturnGuild` correctly. Database migration `0020_return_guilds` adds `return_type` to the `guilds` table.
- `saveutil` admin CLI (`cmd/saveutil/`): `import`, `export`, `grant-import`, and `revoke-import` commands for transferring character save data between server instances without touching the database manually.
- `POST /v2/characters/{id}/import` API endpoint: player-facing save import gated behind a one-time admin-granted token (generated by `saveutil grant-import`). Token expires after a configurable TTL (default 24 h).
- Database migration `0019_save_transfer`: adds `savedata_import_token` and `savedata_import_token_expiry` columns to the `characters` table.
- Guild scout invitations now use a dedicated `guild_invites` table (migration `0018_guild_invites`), giving each invitation a real serial PK; the scout list response now returns accurate invite IDs and timestamps, and `CancelGuildScout` uses the correct PK instead of the character ID.
- Event Tent (campaign) system: code redemption, stamp tracking, reward claiming, and quest gating for special event quests, backed by 8 new database tables and seeded with community-researched live-game campaign data ([#182](https://github.com/Mezeporta/Erupe/pull/182), by stratick).
- Database migration `0016_campaign` (campaigns, campaign_categories, campaign_category_links, campaign_rewards, campaign_rewards_claimed, campaign_state, campaign_codes, campaign_quest).
- JSON Hunting Road config: `bin/rengoku_data.json` is now supported as a human-readable alternative to the opaque `rengoku_data.bin` — the server assembles and ECD-encrypts the binary at startup, with `.bin` used as a fallback ([#173](https://github.com/Mezeporta/Erupe/issues/173)).
- JSON scenario files: `.json` files in `bin/scenarios/` are now supported alongside `.bin` — the server tries `.bin` first, then compiles `.json` on demand. Supports sub-header chunks (flags 0x01/0x02, strings UTF-8 → Shift-JIS, opaque metadata preserved as base64), inline episode listings (flag 0x08), and raw JKR blob chunks (flags 0x10/0x20) ([#172](https://github.com/Mezeporta/Erupe/issues/172)). A `ParseScenarioBinary` function allows existing `.bin` files to be exported to JSON. Fixed off-by-one in JPK decompressor that caused the last literal byte to be dropped.
- JKR type-3 (LZ77) compressor added (`common/decryption.PackSimple`), the inverse of `UnpackSimple`, ported from ReFrontier `JPKEncodeLz.cs` ([#172](https://github.com/Mezeporta/Erupe/issues/172)).
- JSON quest files: `.json` files in `bin/quests/` are now supported alongside `.bin` — the server tries `.bin` first (full backward compatibility), then compiles `.json` on the fly to the MHF binary wire format ([#160](https://github.com/Mezeporta/Erupe/issues/160)). Covers all binary sections: quest text (UTF-8 → Shift-JIS), all 12 objective types, monster spawns (large + minion), reward tables, supply box, loaded stages, rank requirements, variant flags, forced equipment, map sections, area transitions, coordinate mappings, map info, gathering points, gathering tables, and area facilities. A `ParseQuestBinary` reverse function allows existing `.bin` files to be inspected and exported to JSON.
- Diva Defense (UD) system: full implementation of prayer bead selection, point accumulation, interception mechanics, and reward tracking. Adds 4 new tables (`diva_beads`, `diva_beads_assignment`, `diva_beads_points`, `diva_prizes`) and columns for guild/character interception state. Seeded with 26 prize milestones for personal and guild reward tracks. Packet handlers corrected against mhfo-hd.dll RE findings: `GetKijuInfo` (546 bytes/entry with color_id and bead_type), `GetUdMyPoint` (8×18-byte entries, no count prefix), `GetUdTotalPointInfo` (u64[64] thresholds + u8[64] types + u64 total), `GetUdSelectedColorInfo` (9 bytes), present/reward list formats, `GetRewardSong` (22-byte layout), and `AddRewardSongCount` parse (was NOT IMPLEMENTED stub). EN/JP bead names for all 18 bead types. Original system design by wish, with contributions from stratic-dev, Samboge, Re-Nest, and Houmgaor (feature/diva branch). Supplemental RE documentation by ezemania2.
- Database migration `0017_diva` (bead pool, assignments, points log, prizes, interception columns).
- `cmd/positiontap`: a passive TCP MITM tool for the channel-server crypto stream that logs parsed `MSG_SYS_POSITION_OBJECT`/`MSG_SYS_CAST_BINARY` position data to JSONL without modifying packets, for cross-checking position intent against client memory during RE work.
- Real DB-backed Caravan/Ryoudama points and personal ranking (`CaravanRepository`, migration `0025_caravan`): `handleMsgMhfGetRyoudama` now returns actual per-character points and a real personal ranking list instead of hardcoded zero/empty data. Opcodes and request-builder addresses confirmed via `mhfo-hd.dll` RE; response wire format for `CaravanMyScore`/`CaravanRanking`/`CaravanMyRank` remains unconfirmed and those three intentionally still return an empty ACK rather than guess a possibly-crashing payload. Point-awarding is not yet wired to quest completion — caravan quests may load from a separate, unimplemented quest source (`ryoudan\quest.bin`), so no `quest_type` trigger could be confirmed.
- Parse and write zenny, gzenny and caravan points (CP) in the ZZ character save blob (offsets 0xB0, 0x1FF64, 0x212E4 — sourced from Chakratos/mhf-save-manager, validated against a live HR999 save). Exposed as `CharacterSaveData.Zenny/GZenny/CP` alongside the existing `current_equip` pointer. Write path is byte-idempotent (verified against a live blob). Pre-ZZ modes remain unmapped to avoid corrupting unverified layouts.
- Chinese (`zh`) language strings for chat commands, guild mails, cafe/timer broadcasts and prayer beads. Note: Shift-JIS wire encoding only covers characters shared with Japanese — simplified-only glyphs may fail to encode.
- Server-side multi-language support ([#188](https://github.com/Mezeporta/Erupe/issues/188)): each player picks their own language with `!lang <en|jp|fr|es|zh>`, persisted per user (migration `0022_user_language`) and loaded on login. Chat replies, guild invite mails, and cafe/timer broadcasts are served in that language via `Session.I18n()`. Quest and scenario JSON text fields now accept either a plain string (unchanged) or a `{"jp":"...","en":"...","fr":"..."}` map; the compiler resolves per session and the quest cache is keyed by `(questID, lang)`. Existing single-language JSONs and `.bin` round-trips remain byte-identical. Shift-JIS wire encoding still applies (ASCII/kana/CJK only). Raviente world-wide broadcasts stay on the server default since they have no single session.
- `GET /v2/server/info` REST endpoint for launcher compatibility checks: returns the server's configured `clientMode` (raw, e.g. `G10.1`) and a `manifestId` normalized to match `mhf-outpost` manifest IDs (lowercase, dots stripped, e.g. `g101`), so launcher tools can warn users before connecting with a mismatched client version. No auth required.

### Changed

- Shutdown now proceeds in three phases: listeners close immediately on signal, then a passive drain waits up to `ShutdownDrainSeconds` (default 30) for sessions to disconnect naturally, then remaining connections are force-closed. This prevents players from starting new quests after the countdown begins ([#179](https://github.com/Mezeporta/Erupe/issues/179)).
- Renamed config field `DisableSoftCrash` → `DisableShutdownCountdown` for clarity. The old key is still accepted via a Viper alias so existing `config.json` files keep working without modification ([#179](https://github.com/Mezeporta/Erupe/issues/179)).

### Fixed

- Fixed backup recovery panic: `recoverFromBackups` now rejects decompressed backup data smaller than the minimum save layout size, preventing a slice-bounds panic when nullcomp passes through garbage bytes as "already decompressed" data ([#182](https://github.com/Mezeporta/Erupe/pull/182)).
- Dashboard channel ports now reflect the actual configured `Entrance.Entries[].Channels[].Port` instead of a hardcoded `54000 + server_id`.
- Fixed save-time panic and character rollback on Forward.5 / Forward.4 / Season 6.0 clients: bookshelf was introduced after Forward.5 (verified against the F5 client binary), so the configured pointers overshoot the smaller save blob. The bookshelf read is now bounds-checked and skipped when absent; persistence via house packets is unaffected.
- `makeEventQuest` unconditionally cleared the Interception bit (Quest Variant 3, bit 6) on every quest sent to the client, blocking all Diva Defense interception quests even though the server has real support for them (`handlers_tactics.go`). The flag is now only cleared for quests whose `quest_type` isn't 46/47/48 (`isDivaDefenseQuestType`), verified against every ripped 58xxx quest_id in `EventQuests.sql`. A follow-up fix widened `handlers_tactics.go`'s own `udTacticsQuestMin/Max` bounds from 58079-58083 (one event batch) to 58043-58128 (all 65 rows) — the initial fix only covered a fifth of the real interception quests.
- Road shop (Hunter's Road) item 9958 was seeded with `cost=20, quantity=1` and a stray value in the unrelated `road_fatalis` column instead of the intended bulk pricing of 999 for 1 Road Point. Fixed in the seed data and via migration `0024_fix_road_shop_item_9958`, which also corrects the value already present on deployed databases.
- `0002_catch_up_patches.sql` had two `→` (U+2192) characters in comments, which aren't representable in the WIN1252 codepage and made the embedded migration fail outright (`invalid byte sequence for encoding "WIN1252"`) on any Postgres cluster not initialized as UTF-8. Replaced both with plain ASCII `->` ([#198](https://github.com/Mezeporta/Erupe/issues/198)).
- `handleMsgMhfEnumerateQuest` wrote back `pkt.Offset` unchanged as the next-page offset instead of `pkt.Offset + returnedCount`. Once `event_quests` needed a second page (574 rows, page boundary at offset 512), the ZZ client kept re-requesting the same offset forever, hanging on a black screen at login ([#194](https://github.com/Mezeporta/Erupe/issues/194)).
- All quest counters (Caravan, Winners, normal) crashed the ZZ client when a tournament row had non-positive timestamps: `EnumerateRanking` emitted `state=3` with zero start/end times, which the client refuses to parse. `tournamentState` and the `EnumerateRanking`/`InfoTournament`/`EntryTournament` handlers now treat any tournament with a non-positive timestamp the same as no active tournament. `TournamentRepository.GetActive` filters such rows at the source, and migration `0023_tournament_timestamp_checks` deletes any pre-existing bad rows and adds CHECK constraints so they cannot reappear ([#193](https://github.com/Mezeporta/Erupe/issues/193)).
- Loading your own house crashed the ZZ client when `house_furniture` was still `NULL` (any never-decorated character): `handleMsgMhfLoadHouse` filled in a 20-zero-byte placeholder the client can't parse. `Destination=9` now returns a failed ACK instead of that placeholder ([#192](https://github.com/Mezeporta/Erupe/issues/192)).
- Entering the forge softlocked the client when a `ShopType=10` (item shop) tab had too many rows: the client's tab renderer crashes well below the 512-row `Limit` it advertises (~420 rows reproduced it). `handleMsgMhfEnumerateShop` now caps `ShopType=10` rows to a conservative, unbisected 256 regardless of the requested limit; other shop types are unaffected ([#190](https://github.com/Mezeporta/Erupe/issues/190)).
- `handleMsgMhfPostRyoudama` sent no ACK at all (empty stub), a likely softlock for any client awaiting the response. Now parses `AckHandle` and always acknowledges; the request payload's remaining fields are still unconfirmed, so no client-submitted values are trusted.
- Three of the 70 empty handlers tracked in [#181](https://github.com/Mezeporta/Erupe/issues/181) implemented from live-traffic evidence and existing sibling code, rather than guessed: `handleMsgSysHideClient` now stores the client's hide/show request on the session and `MsgSysEnumerateClient`'s "All" enumeration skips hidden sessions (confirmed via a live capture: the real client sends this opcode after closing a lobby item box); `handleMsgSysDeleteObject` removes the sender's own synced stage object and re-broadcasts the deletion, mirroring the identical remove-then-broadcast pattern the server already runs on stage-leave (`removeSessionFromStage`); `handleMsgMhfGetUdTacticsLog` now sends an empty-result ACK instead of no reply at all — it carries an `AckHandle` so the prior silence was a client softlock, not just a missing feature, and the real log entry format is still unknown so an empty result was used rather than a fabricated layout (same convention as `handleMsgMhfGetUdTacticsRemainingPoint`). A further ~8 stubs in the same audit (`MsgSysAck`, `MsgSysUpdateRight`, `MsgSysCleanupObject`, `MsgSysNotifyUserBinary`, `MsgSysNotifyRegister`, `MsgSysStageDestruct`, `MsgSysCastedBinary`, `MsgSysDeleteUser`/`MsgSysInsertUser`) were investigated and found to already be fully handled via existing server-initiated send paths — their inbound handler is unreachable in real play, so the stub there is inert rather than a gap. The remaining ~59 stubs have no known wire format at all (`Parse`/`Build` both return `"NOT IMPLEMENTED"`) and need a live capture before they can be implemented safely.
- `MsgSysRotateObject`, `MsgSysGetObjectOwner`, and `MsgSysGetObjectBinary` ([#181](https://github.com/Mezeporta/Erupe/issues/181)) implemented by decompiling the PC client's own dispatch handlers for these opcodes (`mhfo-hd.dll`, addresses catalogued in `docs/network_protocol.md`'s PC Client Dispatch Table), since none of the three ever appeared in a live capture despite a full play session. `handleMsgSysRotateObject` mirrors `handleMsgSysPositionObject` (update the sender's synced object, re-broadcast to the stage); `handleMsgSysGetObjectOwner` resolves the real owning `CharID` from the stage's object map; `handleMsgSysGetObjectBinary` acks a zero-length result, matching the client's own graceful fallback when its local lookup misses (Erupe doesn't persist per-object binary payloads yet). Also confirmed `MsgSysAddObject`/`MsgSysDelObject`/`MsgSysDispObject`/`MsgSysHideObject` (opcodes 0x08-0x0B) are dead code: the client's dispatch table routes them to its shared no-op default handler, so the real client never sends or processes them.
- `GuildRepository.CreateHunt` crashed CI after the `lib/pq` bump: v1.10.9 silently encoded a nil `[]byte` bound to a `bytea` parameter as an empty value, but v1.12.3 correctly encodes it as SQL `NULL` (`conn.go`'s `sendBinaryParameters` gained an explicit nil-slice check), which the `guild_hunts.hunt_data bytea NOT NULL` column then rejects. `CreateHunt` now normalizes a nil `huntData` to an empty slice before the insert, matching the same nil-vs-empty-bytea handling already established for `LoadColumnWithDefault` (see the 9.3.2 gacha-item fix). Production callers (`handlers_guild_tresure.go`) always pass real hunt data and were never affected; only the direct-nil test call sites in `repo_guild_test.go` hit this.

### Security

- Bumped `golang.org/x/crypto` v0.51.0 → v0.54.0, closing 13 Dependabot-flagged advisories in the (unused-by-us) `x/crypto/ssh` subpackage — none reachable from our code per `govulncheck`, but the dependency itself is now current. `golang.org/x/net`, `golang.org/x/sys`, and `golang.org/x/text` bumped alongside for consistency.
- Updated other direct dependencies to their latest compatible versions: `discordgo` v0.27.1 → v0.29.0, `sqlx` v1.3.5 → v1.4.0, `lib/pq` v1.10.9 → v1.12.3, `viper` v1.17.0 → v1.21.0, `zap` v1.26.0 → v1.28.0. Full build, `go vet`, `golangci-lint`, and `go test -race ./...` all pass unchanged after the bump.

## [9.3.2] - 2026-04-06

### Added

- `protbot` gains `--action boost` and `--action gacha` scenarios for non-destructive live-server regression testing of #187 and #175 fixes. `gacha --roll` opts in to actually rolling a paid gacha.

### Fixed

- Fixed empty-bytea crash in `MSG_MHF_RECEIVE_GACHA_ITEM` ([#175](https://github.com/Mezeporta/Erupe/issues/175)): `LoadColumnWithDefault` now treats an empty bytea (`'\x'`, length 0) the same as NULL. The postgres driver returns a non-nil empty slice for empty bytea, which previously reached the client as a zero-byte ACK payload. The ZZ client reads the first byte as the item count and iterates without bounds-checking the buffer length, so any `characters.gacha_items = '\x'::bytea` row crashed the gacha menu with garbage-count buffer overruns. RTTI-confirmed against `FUN_114fb410` (`CSync_man::putReceive_gacha_item`) and its caller `FUN_11531e90` — see `docs/re_notes/recv_gacha_item_crash.md` in the mhfrontier docs.
- Logged and skipped `gacha_items` rows that fail to `StructScan` in `GachaRepository.GetItemsForEntry`/`GetGuaranteedItems`, with a warn pointing at `item_type > 255` or `item_id/quantity > 65535` as the likely cause. Previously these rows were silently dropped, making misconfigured gacha tables impossible to diagnose without a DB dump.
- Fixed `handleMsgMhfGetBoostTimeLimit` sending a stray second ACK (`doAckSimpleSucceed`) on the same ack handle after its real `doAckBufSucceed`. Harmless in practice but a latent protocol bug.
- Fixed `GetBoostTimeLimit` wrapping pre-1970 `boost_time` values through a naked `uint32(int64)` cast, which produced huge future-looking timestamps the client interpreted as permanently active. Added a past-time guard harmonised with `GetBoostRight`, and a healing migration `0011_fix_stale_boost_time` that NULLs out any `boost_time` column older than 1970 or more than 10 years in the future — residue of the pre-#187 bug observed on live servers (year-1906 rows).
- Added migration `0010_fix_zero_rasta_id` to heal characters whose `rasta_id` was clobbered to `0` by the pre-fix `SaveMercenary` bug ([#163](https://github.com/Mezeporta/Erupe/issues/163)). Sets `rasta_id = NULL` for affected rows so silent save failures auto-resolve on upgrade.
- Fixed quest tune-value filter silently dropping user-configured multipliers set to `0.0`: previously setting e.g. `ZennyMultiplier: 0.0` would strip the entry from the table and fall back to the client's default (100%), producing the opposite of the intended "no zenny" configuration. The `Value > 0` filter in `handleMsgMhfEnumerateQuest` has been removed so zero values are now sent verbatim. Affects HRP/SRP/GRP/GSRP/Zenny/GZenny/Material/GMaterial/GCP/GUrgent multipliers and their NC variants.
- Fixed float32 truncation in quest multiplier conversion: `uint16(0.20 * 100)` yielded `19` instead of `20` because `float32(0.20) ≈ 0.19999998`. Replaced with a `multiplierToTuneValue` helper that rounds via `math.Round`. Applied to all 18 multiplier call sites.
- Fixed `DisableLoginBoost` and `DisableBoostTime` config flags not fully honored ([#187](https://github.com/Mezeporta/Erupe/issues/187)): `GetBoostTimeLimit`/`GetBoostRight` now respect `DisableBoostTime` and `UseKeepLoginBoost` now respects `DisableLoginBoost`. Also fixes a zero-`time.Time` wraparound in `GetBoostTimeLimit` that made the "Boost Time" overlay appear on fresh characters.
- Fixed playtime regression across sessions: `updateSaveDataWithStruct` now writes the accumulated playtime back into the binary save blob, preventing each reconnect from loading a stale in-game counter and rolling back progress.
- Fixed player softlock when buying items at the forge: `MSG_CA_EXCHANGE_ITEM` `Parse()` was returning `NOT IMPLEMENTED`, causing the dispatch loop to drop the packet without sending an ACK. Now parses the `AckHandle` and responds with `doAckBufFail` so the client's error branch exits cleanly.
- Fixed player softlock on N-points (Hunting Road) interactions: same root cause for `MSG_MHF_USE_UD_SHOP_COIN` — `Parse()` now reads the `AckHandle` and responds with `doAckBufFail`.

## [9.3.1] - 2026-03-23

### Added

- `DisableSaveIntegrityCheck` config flag: when `true`, the SHA-256 savedata integrity check is skipped on load.
Intended for cross-server save transfers where the stored hash in the database does not match the imported save blob.
Defaults to `false`.
Affected characters can alternatively be unblocked per-character with `UPDATE characters SET savedata_hash = NULL WHERE id = <id>`.

## [9.3.0] - 2026-03-19

### Fixed

- Fixed G-rank Workshop and Master Felyne (Cog) softlock: `MSG_MHF_GET_EXTRA_INFO` and `MSG_MHF_GET_COG_INFO` now parse correctly and return a fail ACK instead of dropping the packet silently ([#180](https://github.com/Mezeporta/Erupe/issues/180))
- A second SIGINT/Ctrl+C during the shutdown countdown now force-stops the server immediately
- Fixed `ecdMagic` constant byte order causing encryption failures on some platforms ([#174](https://github.com/Mezeporta/Erupe/issues/174))
- Fixed guild nil panics: variable shadowing causing nil panic in scout list ([#171](https://github.com/Mezeporta/Erupe/issues/171))
- Fixed guild nil panics: added nil guards in cancel and answer scout handlers ([#171](https://github.com/Mezeporta/Erupe/issues/171))
- Fixed guild nil panics: added nil guards for alliance guild lookups ([#171](https://github.com/Mezeporta/Erupe/issues/171))
- Fixed `rasta_id=0` overwriting NULL in mercenary save, preventing game state saving ([#163](https://github.com/Mezeporta/Erupe/issues/163))
- Fixed false race condition in `PacketDuringLogout` test
- Fixed bookshelf save data pointers for non-ZZ client versions (G1–G10, F4–F5, S6.0)
- Fixed Forward.5 festa crashes: skip trials referencing monsters added after em106 (Odibatorasu) and filter out item 7011 which does not exist before G1 ([#156](https://github.com/Mezeporta/Erupe/pull/156))

### Changed

- Cached `rengoku_data.bin` at startup for improved channel server performance

### Added

- Achievement rank-up notifications: the client now shows rank-up popups when achievements level up, using per-character tracking of last-displayed levels ([#165](https://github.com/Mezeporta/Erupe/issues/165))
- Database migration `0008_achievement_displayed_levels` (tracks last-displayed achievement levels)
- Diva Defense point accumulation: `MsgMhfAddUdPoint` now stores per-character quest and bonus points in a dedicated `diva_points` table, RE'd from the ZZ client DLL ([#168](https://github.com/Mezeporta/Erupe/issues/168))
- Database migration `0009_diva_points` (per-character per-event point tracking)
- Savedata corruption defense (tier 1): bounded decompression in nullcomp prevents OOM from crafted payloads, bounds-checked delta patching prevents buffer overflows, compressed payload size limits (512KB) and decompressed size limits (1MB) reject oversized saves, rotating savedata backups (3 slots, 30-minute interval) provide recovery points
- Savedata corruption defense (tier 2): SHA-256 checksum on decompressed savedata verified on every load, atomic DB transactions wrapping character data + house data + hash + backup in a single commit, per-character save mutex preventing concurrent save races
- Database migration `0007_savedata_integrity` (rotating backup table + integrity checksum column)
- Tests for `logoutPlayer`, `saveAllCharacterData`, and transit message handlers
- Alliance `scanAllianceWithGuilds` test for missing guild (nil return from GetByID)
- Handler dispatch table test verifying all expected packet IDs are mapped
- Scenario binary format documentation (`docs/scenario-format.md`)

### Infrastructure

- Updated `go.mod` dependencies
- Added `IF NOT EXISTS` guard to alliance recruiting column migration

## [9.3.0-rc1] - 2026-02-28

900 commits, 860 files changed, ~100,000 lines of new code. The largest Erupe release ever.

### Added

#### Architecture
- Repository pattern: 21 interfaces in `repo_interfaces.go` replace all inline SQL in handlers (`CharacterRepo`, `GuildRepo`, `UserRepo`, `SessionRepo`, `AchievementRepo`, `CafeRepo`, `DistributionRepo`, `DivaRepo`, `EventRepo`, `FestaRepo`, `GachaRepo`, `GoocooRepo`, `HouseRepo`, `MailRepo`, `MercenaryRepo`, `MiscRepo`, `RengokuRepo`, `ScenarioRepo`, `ShopRepo`, `StampRepo`, `TowerRepo`)
- Service layer: 6 services encapsulating multi-step business logic (`GuildService`, `MailService`, `GachaService`, `AchievementService`, `TowerService`, `FestaService`)
- `ChannelRegistry` interface for cross-channel operations (worldcast, session lookup, mail, disconnect) — channels decoupled for independent operation
- Sign server converted to repository pattern with 3 interfaces (`SignUserRepo`, `SignCharacterRepo`, `SignSessionRepo`)

#### Database & Schema
- Embedded auto-migrating database schema system (`server/migrations/`): the server binary now contains all SQL and runs migrations automatically on startup — no more `pg_restore`, manual patch ordering, or external `schemas/` directory
- Catch-up migration (`0002_catch_up_patches.sql`) for databases with partially-applied patch schemas — idempotent no-op on fresh or fully-patched databases, fills gaps for partial installations
- Setup wizard: web-based first-run configuration at `http://localhost:8080` when `config.json` is missing — guides through database connection, schema initialization, and server settings
- Seed data embedded and applied automatically on fresh installs (shops, events, gacha, scenarios, etc.)
- Database connection pool configuration

#### Game Systems
- Quest enumeration completely rewritten with quest caching system
- Event quest cycling with database-driven rotation and season/time override
- Quest stamp card system with retro stamp rewards
- Raviente v3 rework: ID system, semaphore handling, party broadcasting, customizable latency and max players
- Warehouse v2 rewrite with proper serialization across game versions
- Distribution system completely rewritten with proper typing and version support
- Conquest/Earth status: multiple war targets, rewritten handlers, status override options
- Festa bonus categories, trial voting, version-gated info (S6.0, Z2)
- Monthly guild item claim tracking per character per type (standard/HLC/EXC)
- Scenario counter implementation with database-driven defaults
- Campaign structs ported with backwards compatibility
- Trend weapons implementation
- Clan Changing Room support
- Operator accounts and ban system
- NG word filter (ASCII and SJIS)
- Custom command prefixes with help command

#### Client Version Support
- Season 6.0: savedata compatibility, encryption fix, semaphore fix, terminal log fix
- Forward.4–F.5: ClientMode support added
- G1–G2: save pointers enabled, gacha shop fix, compatibility fixes
- G3–G9.1: save pointers verified, DecoMyset response fixes
- < G10: InfoGuild response fix, semaphore backwards compatibility
- PS3: PS3SGN support, PSN account linking, trophy course
- PS Vita: VITASGN support, PSN linking
- Wii U: WIIUSGN support
- 40 client versions supported (S1.0 through ZZ) via `ClientMode` config option

#### API
- `/v2/` route prefix with HTTP method enforcement alongside legacy routes
- `GET /v2/server/status` endpoint returning MezFes schedule, featured weapon, and festa/diva event status
- `DELETE /v2/characters/{id}` route
- `GET /version` endpoint returning server name and client mode
- `GET /health` endpoint with Docker healthchecks
- Auth middleware extracting `Authorization: Bearer <token>` header for v2 routes; legacy body-token auth preserved
- Standardized JSON error responses (`{"error":"...","message":"..."}`) across all endpoints
- `returning` field on characters (true if last login > 90 days ago) and `courses` field on auth data
- `APIEventRepo` interface and read-only implementation for feature weapons and events
- OpenAPI spec at `docs/openapi.yaml`

#### Developer Tooling
- Protocol bot (`cmd/protbot/`): headless MHF client implementing the complete sign → entrance → channel flow for automated testing and protocol debugging
- Packet capture & replay system (`network/pcap/`): transparent recording, filtering, metadata, and standalone replay tool
- Mock repository implementations for all 21 interfaces — handler unit tests without PostgreSQL
- 120+ new test files, coverage pushed from ~7% to 65%+
- CI: GitHub Actions with race detector, coverage threshold (≥50%), `golangci-lint` v2, automated release builds (Linux/Windows)
- CI: Docker CD workflow pushing images to GHCR

#### Logging & Observability
- Standardized `zap` structured logging across all packages (replaced `fmt.Printf`, `log.*`)
- Comprehensive production logging for save operations (warehouse, Koryo points, savedata, Hunter Navi, plate equipment)
- Disconnect type tracking (graceful, connection_lost, error) with detailed logging
- Session lifecycle logging with duration and metrics tracking
- Plate data (transmog) safety net in logout flow

### Changed

- Minimum Go version: 1.21 → 1.25
- Monolithic `handlers.go` split into ~30 domain-specific files; guild handlers split from 1 file to 10
- Handler registration: replaced `init()` with explicit `buildHandlerTable()` construction
- Eliminated `ErupeConfig` global variable — config passed explicitly throughout
- Schema management consolidated: replaced 4 independent code paths (Docker shell script, setup wizard, test helpers, manual psql) with single embedded migration runner
- Docker simplified: removed schema volume mounts and init script — the server binary handles everything
- `config.json` removed from repo; `config.example.json` minimized, `config.reference.json` added with all options
- Stage map replaced with `sync.Map`-backed `StageMap` implementation
- Refactored logout flow to save all data before cleanup (prevents data loss race conditions)
- Unified save operation into single `saveAllCharacterData()` function with proper error handling
- SignV2 server removed — merged into unified API server
- `ByteFrame` read-overflow panic replaced with sticky error pattern (`bf.Err()`)
- `panic()` calls replaced with structured error handling throughout
- 15+ `Unk*` packet fields renamed to meaningful names across the protocol
- `errcheck` lint compliance across entire codebase

### Fixed

#### Gameplay
- Fixed lobby search returning all reserved players instead of only quest-bound players — `QuestReserved` now counts only clients in "Qs" stages, matching retail ([#167](https://github.com/Mezeporta/Erupe/issues/167))
- Fixed bookshelf save data pointer being off by 14810 bytes for G1–Z2, F4–F5, and S6 game versions ([#164](https://github.com/Mezeporta/Erupe/issues/164))
- Fixed guild alliance application toggle being hardcoded to always-open ([#166](https://github.com/Mezeporta/Erupe/issues/166))
- Fixed gacha shop not working on G1–GG clients due to protocol differences — thanks @Sin365 (#150)
- Fixed save data corruption check rejecting valid saves due to name encoding mismatches (SJIS/UTF-8)
- Fixed incomplete saves during logout — character savedata now persisted even during ungraceful disconnects
- Fixed stale transmog/armor appearance shown to other players — user binary cache invalidated on save
- Fixed login boost creating hanging connections
- Fixed MezFes tickets not resetting weekly
- Fixed event quests not selectable
- Fixed inflated festa rewards
- Fixed RP inconsistent between clients
- Fixed limited friends & clanmates display
- Fixed house theme corruption on save (#92)
- Fixed Sky Corridor race condition preventing skill data wipe (#85)
- Fixed `CafeDuration` and `AcquireCafeItem` cost for G1–G5.2 clients
- Fixed quest mark labelling
- Fixed HunterNavi savedata clipping (last 2 bytes)

#### Stability
- Fixed deadlock in zone change causing 60-second timeout
- Fixed 3 critical race conditions in `handlers_stage.go`
- Fixed data race in `token.RNG` global used concurrently across goroutines
- Fixed JPK decompression data race
- Fixed session lifecycle races in shutdown path
- Fixed concurrent quest cache map write
- Fixed guild RP rollover race
- Fixed crash on clans with 0 members
- Fixed crash when sending empty packets in `QueueSend`/`QueueSendNonBlocking`
- Fixed `LoadDecoMyset` crash with 40+ decoration presets on older versions
- Fixed `WaitStageBinary` handler hanging indefinitely
- Fixed double-save bug in logout flow
- Fixed save operation ordering — data saved before session cleanup instead of after

#### Protocol
- Fixed missing ACK responses across handlers — prevents client softlocks
- Fixed missing stage transfer packet for empty zones
- Fixed client crash when quest or scenario files are missing — sends failure ACK instead of nil data
- Fixed server crash when Discord relay receives unsupported Shift-JIS characters (emoji, Lenny faces, cuneiform, etc.)

### Removed

- Compatibility with Go 1.21
- Old `schemas/` and `bundled-schema/` directories (replaced by embedded migrations)
- `distribution.data` column (unused, prevented seed data from matching Go code expectations) (#169)
- SignV2 server (merged into unified API server)
- Unused `timeserver` module

### Security

- Bumped `golang.org/x/net` from 0.18.0 to 0.38.0
- Bumped `golang.org/x/crypto` from 0.15.0 to 0.35.0
- Path traversal fix in screenshot API endpoint
- CodeQL scanning added to CI
- Binary blob size guards on save handlers
- Database connection arguments escaped

## [9.2.0] - 2023-04-01

### Added in 9.2.0

- Gacha system with box gacha and stepup gacha support
- Multiple login notices support
- Daily quest allowance configuration
- Gameplay options system
- Support for stepping stone gacha rewards
- Guild semaphore locking mechanism
- Feature weapon schema and generation system
- Gacha reward tracking and fulfillment
- Koban my mission exchange for gacha

### Changed in 9.2.0

- Reworked logging code and syntax
- Reworked broadcast functions
- Reworked netcafe course activation
- Reworked command responses for JP chat
- Refactored guild message board code
- Separated out gacha function code
- Rearranged gacha functions
- Updated golang dependencies
- Made various handlers non-fatal errors
- Moved various packet handlers
- Moved caravan event handlers
- Enhanced feature weapon RNG

### Fixed in 9.2.0

- Mail item workaround removed (replaced with proper implementation)
- Possible infinite loop in gacha rolls
- Feature weapon RNG and generation
- Feature weapon times and return expiry
- Netcafe timestamp handling
- Guild meal enumeration and timer
- Guild message board enumerating too many posts
- Gacha koban my mission exchange
- Gacha rolling and reward handling
- Gacha enumeration recommendation tag
- Login boost creating hanging connections
- Shop-db schema issues
- Scout enumeration data
- Missing primary key in schema
- Time fixes and initialization
- Concurrent stage map write issue
- Nil savedata errors on logout
- Patch schema inconsistencies
- Edge cases in rights integer handling
- Missing period in broadcast strings

### Removed in 9.2.0

- Unused database tables
- Obsolete LauncherServer code
- Unused code from gacha functionality
- Mail item workaround (replaced with proper implementation)

### Security in 9.2.0

- Escaped database connection arguments

## [9.1.1] - 2022-11-10

### Changed in 9.1.1

- Temporarily reverted versioning system
- Fixed netcafe time reset behavior

## [9.1.0] - 2022-11-04

### Added in 9.1.0

- Multi-language support system
- Support for JP strings in broadcasts
- Guild scout language support
- Screenshot sharing support
- New sign server implementation
- Multi-language string mappings
- Language-based chat command responses

### Changed in 9.1.0

- Rearranged configuration options
- Converted token to library
- Renamed sign server
- Mapped language to server instead of session

### Fixed in 9.1.0

- Various packet responses

## [9.1.0-rc3] - 2022-11-02

### Fixed in 9.1.0-rc3

- Prevented invalid bitfield issues

## [9.1.0-rc2] - 2022-10-28

### Changed in 9.1.0-rc2

- Set default featured weapons to 1

## [9.1.0-rc1] - 2022-10-24

### Removed in 9.1.0-rc1

- Migrations directory

## [9.0.1] - 2022-08-04

### Changed in 9.0.1

- Updated login notice

## [9.0.0] - 2022-08-03

### Fixed in 9.0.0

- Fixed readlocked channels issue
- Prevent rp logs being nil
- Prevent applicants from receiving message board notifications

### Added in 9.0.0

- Implement guild semaphore locking
- Support for more courses
- Option to flag corruption attempted saves as deleted
- Point limitations for currency

---

## Pre-9.0.0 Development (2022-02-25 to 2022-08-03)

The period before version 9.0.0 represents the early community development phase, starting with the Community Edition reupload and continuing through multiple feature additions leading up to the first semantic versioning release.

### [Pre-release] - 2022-06-01 to 2022-08-03

Major feature implementations leading to 9.0.0:

#### Added (June-August 2022)

- **Friend System**: Friend list functionality with cross-character enumeration
- **Blacklist System**: Player blocking functionality
- **My Series System**: Basic My Series functionality with shared data and bookshelf support
- **Guild Treasure Hunts**: Complete guild treasure hunting system with cooldowns
- **House System**:
  - House interior updates and furniture loading
  - House entry handling improvements
  - Visit other players' houses with correct furniture display
- **Festa System**:
  - Initial Festa build and decoding
  - Canned Festa prizes implementation
  - Festa finale acquisition handling
  - Festa info and packet handling improvements
- **Achievement System**: Hunting career achievements concept implementation
- **Object System**:
  - Object indexing (v3, v3.1)
  - Semaphore indexes
  - Object index limits and reuse prevention
- **Transit Message**: Correct parsing of transit messages for minigames
- **World Chat**: Enabled world chat functionality
- **Rights System**: Rights command and permission updates on login
- **Customizable Login Notice**: Support for custom login notices

#### Changed (June-August 2022)

- **Stage System**: Major stage rework and improvements
- **Raviente System**: Cleanup, fixes, and announcement improvements
- **Discord Integration**: Mediated Discord handling improvements
- **Server Logging**: Improved server logging throughout
- **Configuration**: Edited default configs
- **Repository**: Extensive repository cleanup
- **Build System**: Implemented build actions and artifact generation

#### Fixed (June-August 2022)

- Critical semaphore bug fixes
- Raviente-related fixes and cleanup
- Read-locked channels issue
- Stubbed title enumeration
- Object index reuse prevention
- Crash when not in guild on logout
- Invalid schema issues
- Stage enumeration crash prevention
- Gook (book) enumeration and cleanup
- Guild SQL fixes
- Various packet parsing improvements
- Semaphore checking changes
- User insertion not broadcasting

### [Pre-release] - 2022-05-01 to 2022-06-01

Guild system enhancements and social features:

#### Added (May-June 2022)

- **Guild Features**:
  - Guild alliance support with complete implementation
  - Guild member (Pugi) management and renaming
  - Guild post SJIS (Japanese) character encoding support
  - Guild message board functionality
  - Guild meal system
  - Diva Hall adventure cat support
  - Guild adventure cat implementation
  - Alliance members included in guild member enumeration
- **Character System**:
  - Mail locking mechanism
  - Favorite quest save/load functionality
  - Title/achievement enumeration parsing
  - Character data handler rewrite
- **Game Features**:
  - Item distribution handling system
  - Road Shop weekly rotation
  - Scenario counter implementation
  - Diva adventure dispatch parsing
  - House interior query support
  - Entrance and sign server response improvements
- **Launcher**:
  - Discord bot integration with configurable channels and dev roles
  - Launcher error handling improvements
  - Launcher finalization with modal, news, menu, safety links
  - Auto character addition
  - Variable centered text support
  - Last login timestamp updates

#### Changed (May-June 2022)

- Stage and semaphore overhaul with improved casting handling
- Simplified guild handler code
- String support improvements with PascalString helpers
- Byte frame converted to local package
- Local package conversions (byteframe, pascalstring)

#### Fixed (May-June 2022)

- SJIS guild post support
- Nil guild failsafes
- SQL queries with missing counter functionality
- Enumerate airoulist parsing
- Mail item description crashes
- Ambiguous mail query
- Last character updates
- Compatibility issues
- Various packet files

### [Pre-release] - 2022-02-25 to 2022-05-01

Initial Community Edition and foundational work:

#### Added (February-May 2022)

- **Core Systems**:
  - Japanese Shift-JIS character name support
  - Character creation with automatic addition
  - Raviente system patches
  - Diva reward handling
  - Conquest quest support
  - Quest clear timer
  - Garden cat/shared account box implementation
- **Guild Features**:
  - Guild hall available on creation
  - Unlocked all street titles
  - Guild schema corrections
- **Launcher**:
  - Complete launcher implementation
  - Modal dialogs
  - News system
  - Menu and safety links
  - Button functionality
  - Caching system

#### Changed (February-May 2022)

- Save compression updates
- Migration folder moved to root
- Improved launcher code structure

#### Fixed (February-May 2022)

- Mercenary/cat handler fixes
- Error code 10054 (savedata directory creation)
- Conflicts resolution
- Various syntax corrections

---

## Historical Context

This changelog documents all known changes from the Community Edition reupload (February 25, 2022) onwards. The period before this (Einherjar Team era, ~2020-2022) has no public git history.

Earlier development by Cappuccino/Ellie42 (March 2020) focused on basic server infrastructure, multiplayer systems, and core functionality. See [HISTORY.md](HISTORY.md) for detailed development history.

The project began following semantic versioning with v9.0.0 (August 3, 2022) and maintains tagged releases for stable versions. Development continues on the main branch with features merged from feature branches.
