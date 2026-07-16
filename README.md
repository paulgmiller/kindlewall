# Kindle Wall

Kindle Wall turns your completed Kindle reading history into twelve dense, balanced 1920×1080 book-cover mosaics for the standard Amazon Photos screensaver on Fire TV. It runs locally, keeps the Amazon export on your computer, and requires no Fire TV app or jailbreak.

## Quick start

Requirements: Go 1.24 or newer and an Amazon data-export ZIP containing Kindle activity.

```sh
go run -buildvcs=false ./cmd/kindlewall serve
```

Open <http://127.0.0.1:8090>, then:

1. Upload the Amazon export ZIP. Kindle Wall recognizes CSV and JSON records by their fields, combines records by ASIN/ISBN, and looks up cover art.
2. Review books inferred as completed and exclude any that should not appear.
3. Generate and download the twelve-image ZIP.
4. Create a dedicated album in Amazon Photos, remove the previous Kindle Wall images, and upload the twelve new JPEGs.
5. On Fire TV, choose that Amazon Photos album in the standard screensaver or Ambient Experience settings.

Repeat the import, render, and album-replacement steps after finishing more books. Existing completed books remain in the local library across incremental imports.

## Completion and covers

A book is considered read when Amazon marks it `read`, `complete`, `completed`, or `finished`, or when its maximum reported progress is at least 95%. Inferred books are labeled in the review screen.

Cover resolution uses, in order:

1. A cover URL already present in the Amazon export.
2. Open Library by ISBN, then title and author.
3. Google Books by ISBN, then title and author.

Downloaded covers are cached. Completed books without resolved cover art are reported and omitted from the mosaics.

## CLI

```sh
# Import and resolve cover art
go run -buildvcs=false ./cmd/kindlewall import amazon-export.zip

# Retry missing cover lookups
go run -buildvcs=false ./cmd/kindlewall resolve

# Write 12 JPEGs and a sibling ZIP
go run -buildvcs=false ./cmd/kindlewall render --output ./dist/kindle-wall
```

Data defaults to `$XDG_DATA_HOME/kindlewall` or `~/.local/share/kindlewall`. Override it with `--data-dir` or `KINDLEWALL_DATA_DIR`.

## Privacy

The uploaded archive is read directly and is not copied into the data directory. Normalized book fields and cached cover images are stored locally in SQLite. Cover lookup sends identifiers or title/author searches to Open Library and Google Books; no reading-progress data is sent.

The server binds to `127.0.0.1` by default. Do not expose it to an untrusted network.
