# geoip

GeoIP database for client addresses, like v1 `core/geoip.py`.

| Go | v1 |
|---|---|
| `Database.Open`, `Lookup` | `_geoip_reader`, `_geoip_lookup`. The file is read into memory |
| `Check` | Opens the file like `maxminddb.open_database`: marker in the last 128 KiB, all metadata fields |
| `Updater.Update` | `_geoip_download`: this month, then the month before |

| Download | |
|---|---|
| Address | `https://download.db-ip.com`, redirects stay on `https` |
| Limits | 128 MiB packed, 384 MiB unpacked, 90 s per wait, 15 minutes in total |
| Before the old file is replaced | The gzip end and checksum, the database opens, and one known address has a country. |
| Temp file | Next to the database, `O_EXCL` and `O_NOFOLLOW`, removed on every failure |
| Path | Checked again right before the write (`internal/monitorpaths`) |

Addresses only the C library reads (`134744072`, `0x8.8.8.8`, zones) have no country.

Tests: `testdata/databases.json` from `testdata/gen.py` (databases made by `testdata/mmdb.py`, v1 answers per address), `geoip_test.go` (downloads: cut, damaged, too large, not a database, planted link).
