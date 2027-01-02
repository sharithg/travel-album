# Travel album

A travel photo album: import photos, sort them into days, build a timeline, and
show it on a phone or a TV. Server-rendered Go with Postgres
([pgx](https://github.com/jackc/pgx)) and S3-compatible object storage
([minio-go](https://github.com/minio/minio-go)) for the images.

There is no login: anyone who can reach the address can edit the album. By
default it listens on localhost only.

## Requirements

- Go 1.26 or later
- Docker with Compose, which also runs MinIO (local object storage)
- The Postgres container `flashcards-postgres-1` (port 5432), **already
  running**. This app has no Postgres of its own. The container belongs to
  another project; the app uses its own role and database there, both called
  `travel_album`.

## Quick start

    make setup   # once per machine: creates the role, database and .env
    make dev     # start MinIO, then run with rebuild on changes

Then open http://127.0.0.1:8080. Press Ctrl+C to stop the app; MinIO keeps
running until `make stop`.

The MinIO console is at http://127.0.0.1:9001. Sign in with `MINIO_ROOT_USER`
and `MINIO_ROOT_PASSWORD` from `.env`.

**Already set up before object storage?** Run `make setup` once to add the new
settings, then `make import` to copy your old `data/uploads/` files across.

To run the app in Docker instead: `make up`, then `make stop`.

`make setup` gives the database role no superuser, createdb or createrole
rights and writes generated passwords to `.env`. It is safe to run again: it
only adds missing settings, and stops if a role or database of that name exists
that it did not create. `PG_CONTAINER` and `PG_PORT` select another server. To
do it by hand, create the role and database, then copy `.env.example` to `.env`
and fill it in.

## Make targets

| Target       | What it does                                              |
|--------------|-----------------------------------------------------------|
| `make`       | List the targets (same as `make help`)                    |
| `make setup` | Create the role and database, write or complete `.env`    |
| `make dev`   | **For development.** Run on this machine, rebuild on changes |
| `make run`   | Run on this machine once, without watching                |
| `make import` | Copy old files in `data/uploads/` to object storage      |
| `make up`    | Build and start the app in Docker                         |
| `make stop`  | Stop the Docker app and MinIO                             |
| `make logs`  | Follow the Docker app's logs                              |
| `make build` | Build the binary to `./album`                             |
| `make fmt`   | Format the Go code                                        |
| `make check` | Check formatting, vet, and test with database and storage |

`make dev`, `make run`, `make import` and `make check` start MinIO first.

`make dev` and `make run` take app flags in `ARGS`, for example to use another
port:

    make dev ARGS="-addr 127.0.0.1:8081"

`make dev` watches `.go`, `.html`, `.css`, `.js` and `.sql` files, `go.mod` and
`go.sum`. If a build fails, the previous version keeps running. If the app exits,
it waits for the next change. A new or edited migration is picked up like any
other change, so it can reach your database as soon as you save it.

## Timeline and slideshows

Photos are grouped into moments by day, pauses and distance. A trip without a
timeline waits for **Build the timeline** after an upload from this device; once
it has one, new uploads join it. Drive syncs always build it.

The slideshow is one page for phones, computers and TVs. It shows each photo
whole and runs from moment to moment and day to day. **Show** and **Play day**
ask what to play, and so does the settings button in the slideshow:

- **Highlights** gives each day one photo for every 8, up to 5.
- **Story** takes from every moment: all of up to 3 photos, then more for a
  bigger moment, up to 12.
- **Complete album** is every photo of the days, as taken. Undated photos are
  not on the timeline, so not in the show.

Highlights and Story take favourites first, then each moment's cover, and spread
the rest over its time, preferring larger pictures and ones that look different.
They pass over photos that look alike, and ones much blurrier than a neighbour,
the cover too (`internal/pick`). Story takes up to 24 favourites of a moment;
Highlights still covers every day, with at most 5 a day. Two favourites that look
alike are both shown. A picture with nothing to see, such as one taken with the
lens covered, is shown only when its moment has nothing else, unless it is a
favourite. They leave nothing out of the album. Play the
selected moment, the selected day or the entire trip, which goes by way of the
opener, at 3, 5 or 8 seconds a photo; it stops at the end of what was chosen.
The browser remembers the mode and speed. Cinema mode leaves only the photo.
Left and right step through photos, with Shift through moments; Space plays and
pauses. Up and down move to the controls, where the arrows and Enter reach
everything, so a TV remote is enough.

Its address holds the position (`day`, `m` and `p`) and how it plays (`mode`,
`scope` and `speed`), and closing it returns to the album there. The old `/trips/{trip}/play` address redirects to it. Escape
goes to the album, or out of cinema mode.

The opener and the slideshow have buttons to **My trips** and back to the
timeline.

## Favourites and sharpness

Mark a favourite with the heart on the slideshow photo (or the **F** key), or in
the gallery with **Choose favourites**, where choosing a photo marks or unmarks
it. Outside that, tapping a photo only opens it. **Day favourites** and **All
favourites** in the gallery list them, 48 to a page. When a better copy replaces
a photo, or you keep one of a pair, the mark stays on the one kept.

Each photo's sharpness is measured as it comes in, from a grey copy 480px long
(`internal/match/sharp.go`). Photos from before are measured from their small
copies in the background after a start, about 8 a second; a stopped run carries
on at the next start. The number only compares neighbouring photos of a moment.
It has been tried on generated pictures, not yet on real ones.

## Moment titles and place names

The app names a moment after where its photos were taken: "Morning in
Marrakech", then "Later that morning in Marrakech" if the day has a second, or
"From Marrakech to Ouarzazate" for one that travelled 25 km or more. Without a
position it is "Tuesday morning". The town is also recorded on a moment that has
no place or city. Positions never leave the machine: the names are looked up in a
list built into the program (`internal/geo`).

A title you write is never changed. Moments made before titles named places are
renamed once, after the app starts, and only where the title is exactly what the
app had made; every other title is kept as yours. Where no
place is known, an old "Photos at 15:00" becomes "Tuesday afternoon". The moment editor offers **Use
suggested title** when the place gives a different one.

A lookup weighs distance against population, so that a photo in a city gets the
city and one in a village gets the village. More than 8 km beyond a place's
built-up area (guessed from its population), there is no name.

### The place list

Place names are from [GeoNames](https://www.geonames.org), licensed
[CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). The list is a subset:
its `cities500` dump (populated places with more than 500 people, or the seat of a
district) without neighbourhoods or historical sites, reduced to name, country,
position and rounded population. Names are GeoNames' main name, except where
`internal/geo/gen` corrects one to common English use ("Marrakech", "Fez",
"Seville"). It also corrects positions known to be wrong and adds, by hand,
villages too small for the dump (Merzouga).

To remake `internal/geo/places.bin.gz`, download into a new, empty directory from
<https://download.geonames.org/export/dump/> the files `cities500.zip` (14 MB) and
`countryInfo.txt`, then run, from the repository:

    go run ./internal/geo/gen -places DIR/cities500.zip -countries DIR/countryInfo.txt

For more villages and preferred English names, use `-places DIR/allCountries.zip`
and `-names DIR/alternateNamesV2.zip` (about 600 MB): it keeps places of 500
people or more, district seats and villages known by 10 names or more. The zips
are read in place; there is no need to unpack them. Then run
`go test ./internal/geo`, and update the names it expects if they changed.

## Maps

The slideshow has a small map in a corner that follows the current moment. It
can be folded away.
Choosing it opens a full-screen map of every stop with a location. Positions
come from photo GPS data, or from **Change place** on the edit screen.

The map is [MapLibre GL JS](https://maplibre.org) (vendored, in
`internal/web/static/vendor/maplibre/`) with tiles from
[OpenFreeMap](https://openfreemap.org), an outside service. It **needs
internet**. OpenFreeMap receives your IP address, the usual browser headers
(including the app's own address, such as `http://127.0.0.1:8080`) and requests
for the map areas you view. It is sent no photos, names or trip addresses.
Without it, or without WebGL, the slideshow still works, without the map.

## Google Drive sync

Link a trip to one Drive folder and the album copies its photos, subfolders
included. It is optional: without the settings below everything else works, and
the Drive screens say what is missing. It has been tested only against a fake
Google, **not yet against real Google Drive**.

### Set it up

1. In the [Google Cloud console](https://console.cloud.google.com), pick or
   create a project and
   [enable the Google Drive API](https://console.cloud.google.com/apis/library/drive.googleapis.com).
2. Set up the OAuth consent screen (**Google Auth Platform**). While the app's
   publishing status is **Testing**, add your Google account as a test user.
   Google then **ends the connection after 7 days** and you have to reconnect.
3. Create an OAuth client of type **Web application**. Add this authorized
   redirect URI, exactly:
   `http://localhost:8080/api/v1/auth/google/callback`
4. Put `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` and `GOOGLE_REDIRECT_URL`
   (the address above) in `.env`. `make setup` adds the `TOKEN_KEY` they need.
5. Restart the app (`make dev` reads `.env` only when it starts).
6. Open the app, choose **Google Drive** under the trip list, then **Connect**.

Connecting starts from the redirect URL's host, so a browser on `127.0.0.1` is
moved to `localhost` first. Connect on the machine running the app.

### Using it

Choose a folder when creating a trip, or from a trip's **Add photos** button or
**Drive** tab: browse My Drive, Shared with me and shared drives, search by
name, or paste a folder link. The app then syncs about every 15 minutes while it
runs, or when you choose **Sync now**. A sync that was stopped carries on after
a restart.

- Dated photos go onto the timeline by themselves, during a long sync and at its
  end. Photos and moments already there are not moved. Undated ones wait on the
  import screen.
- Access is **read-only**. Nothing in Drive is changed.
- A photo deleted in Drive stays in the album. Unlinking a folder or
  disconnecting keeps the photos already copied.
- Videos and other files are skipped. A file that fails is listed and tried
  again at the next sync.
- Dates and places come from what Drive read from the camera. A photo without a
  camera date has no date; the upload date is never used instead.
- iPhone HEIC photos rely on the JPEG preview Drive makes of them. Until Drive
  has one, the file is listed as failed.

### What is stored

- In object storage: a screen-size copy of each photo (up to 2560px on the long
  side) and a small one (480px). Originals are not kept.
- In Postgres: the photo details; the linked folder; for each Drive file its ID,
  name, size, dimensions, checksum and outcome; the connected account's email;
  and its refresh token, encrypted with `TOKEN_KEY`. If you lose or change that
  key, connect again.

## Configuration

| Flag                  | Default          | Meaning                           |
|-----------------------|------------------|-----------------------------------|
| `-addr`               | `127.0.0.1:8080` | Listen address                    |
| `-database`           | `$DATABASE_URL`  | Postgres connection URL           |
| `-import-uploads DIR` |                  | Copy old upload files to object storage, then exit |

`-import-uploads` is safe to run again. It never deletes or changes the
originals and never overwrites a stored object. `make import` runs it on
`data/uploads/`.

Settings come from the environment; the make targets load `.env`.

| Variable              | Meaning                                              |
|-----------------------|------------------------------------------------------|
| `DATABASE_URL`        | Database for the app on this machine (`localhost`)   |
| `DOCKER_DATABASE_URL` | Database for the app container (`host.docker.internal`) |
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `GOOGLE_REDIRECT_URL` | Google Drive sync (optional, see above) |
| `TOKEN_KEY`           | 32 random bytes in base64, needed only with Google settings (`openssl rand -base64 32`) |
| `APP_PORT`            | Port Compose publishes the app on (8080)             |
| `S3_ENDPOINT`         | Storage server. Empty means AWS S3                   |
| `S3_REGION`           | Region. Required for AWS (`AWS_REGION` also works); otherwise `us-east-1` |
| `S3_BUCKET`           | Bucket name (required)                               |
| `S3_PREFIX`           | Optional folder inside the bucket                    |
| `S3_ACCESS_KEY_ID`, `S3_SECRET_ACCESS_KEY` | Set both or neither. Neither uses the AWS credential chain |
| `S3_USE_TLS`          | Default `true`; a scheme in `S3_ENDPOINT` takes precedence |
| `S3_PATH_STYLE`       | Default `true` with `S3_ENDPOINT`, `false` for AWS   |
| `MINIO_ROOT_USER`, `MINIO_ROOT_PASSWORD` | MinIO's admin login (password of 8+ characters) |
| `MINIO_PORT`          | MinIO's port on 127.0.0.1 (9000)                     |
| `MINIO_CONSOLE_PORT`  | MinIO console port on 127.0.0.1 (9001)               |
| `TEST_DATABASE_URL`   | Database for tests                                   |
| `TEST_S3_ENDPOINT`, `TEST_S3_ACCESS_KEY_ID`, `TEST_S3_SECRET_ACCESS_KEY` | Storage for tests |

If you change `MINIO_PORT`, change the port in `S3_ENDPOINT` and
`TEST_S3_ENDPOINT` to match.

Inside a container `localhost` is the container itself. So the app on this
machine uses `http://localhost:9000` for MinIO, while Compose points the
container at `http://minio:9000`. Likewise, Compose passes
`DOCKER_DATABASE_URL` to the container as its `DATABASE_URL`.

For `make dev`, a `DATABASE_URL` already set in your shell wins over `.env`.

## Data

- Trips, themes and photo details are in Postgres.
- Image files are in object storage: the `minio-data` volume locally, S3 when
  deployed. The bucket is private and the app serves the images.
- Running on this machine and in Docker now **share both** the database and the
  images.
- `docker compose down -v` **deletes the local images**.
- Removing the Docker volume that holds `flashcards-postgres-1`'s data **deletes
  your trips**, even if you do it from the other project.
- `data/uploads/` and the old Docker `uploads` volume are no longer used, except
  as sources to import from. To import from the volume, first copy its files to
  a directory.

Migrations in `internal/album/migrations/` run at startup. Sample trips are
inserted once, into a new database, and never again.

Uploads (JPEG, PNG, WebP, GIF or HEIC, 25 MB each) are stored as sent, so any
location metadata in them is kept. HEIC is the exception: it is stored as a JPEG
of up to 2560px without metadata, and the original is not kept. A 480px copy is stored beside larger JPEG, PNG and GIF
images for lists and grids.

**Add photos** on a trip's timeline or import screen uploads more from this
device. Without JavaScript one request takes up to 200 photos and 200 MB; with
it, larger selections are sent in batches and failed files can be retried.

## Duplicates

Within one trip, every way in (new trip, moment edit, **Add photos**, Drive sync)
checks for pictures the trip already has. Matching runs inside the app; nothing
is sent to an outside service.

- **The same file** is skipped.
- **The same picture resized or recompressed** (a WhatsApp copy, say): only the
  better copy is kept. A better one replaces the image and keeps the photo's
  place, day, moment and cover role; a poorer one is skipped, and may lend a
  missing date or location. A day you chose is never changed.
- **Look-alikes** (bursts, crops, edits, flat or dark pictures, anything with two
  different capture times) are both kept and listed for you to decide.

What was skipped or replaced is listed on the trip's Duplicates page, with **Add
anyway**. A skipped upload is not kept, so choose the file again there; a Drive
file is fetched again. In the moment editor, a picture that is in the trip but in
no moment is moved into the one you are editing; one in another moment stays.

Photos from before this are fingerprinted in the background after a start. They
are only ever suggested, never removed.

Limits:

- Heavily cropped, rotated or edited copies may not be caught.
- A very small change between two frames (under about 2% of the width) can pass
  as the same picture when a capture time is missing, as in WhatsApp copies. The
  second is then listed as skipped.
- WebP cannot be decoded here, so only an identical file matches.

The thresholds are in `internal/match/`. To measure them on your own photos:
`MATCH_PHOTOS=<folder of JPEGs> go test -run Calibrate -v ./internal/match`.

At startup the app waits up to a minute for the database, and likewise for
object storage. With `S3_ENDPOINT` set it creates a missing bucket; on AWS it
does not.

### The MinIO image

Upstream MinIO no longer publishes images, so `compose.yaml` pins Chainguard's
build of its maintained MinIO fork by digest. It does not update itself: change
the digest to take fixes. This setup is for local development only.

## Production (AWS S3)

This has **not been tested against real AWS**. `compose.yaml` is for local use
and always points the app at MinIO.

1. Create the bucket yourself, with all four **Block Public Access** settings
   on. The app serves the images, so nothing needs to be public.
2. Set `DATABASE_URL`, `S3_BUCKET` and `S3_REGION`. Leave `S3_ENDPOINT` unset.
3. Prefer an IAM role over static keys: leave `S3_ACCESS_KEY_ID` and
   `S3_SECRET_ACCESS_KEY` unset.
4. Give the role only this, replacing `BUCKET`. With `S3_PREFIX`, use
   `BUCKET/PREFIX/*` in the second statement.

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": "s3:ListBucket",
      "Resource": "arn:aws:s3:::BUCKET"
    },
    {
      "Effect": "Allow",
      "Action": ["s3:GetObject", "s3:PutObject", "s3:DeleteObject"],
      "Resource": "arn:aws:s3:::BUCKET/*"
    }
  ]
}
```

If the bucket uses a customer-managed KMS key, the role needs KMS permissions
too.

**The app has no login.** Do not expose it publicly without one in front of it.

## Tests

    make check

`make check` starts MinIO and requires both `TEST_DATABASE_URL` and
`TEST_S3_ENDPOINT`. With a bare `go test ./...` and those unset, the database and
storage tests skip. Database tests each use a temporary schema, never `public`;
storage tests use a temporary bucket. Both are removed afterwards.

## Layout

| Path                | Contents                                        |
|---------------------|-------------------------------------------------|
| `cmd/album/`        | Entry point and flags                           |
| `internal/album/`   | Domain types, store, migrations, seed data, photo metadata |
| `internal/web/`     | Routes, handlers, views, templates and static files |
| `internal/intake/`  | The one way a photo gets in, from a form or from Drive; small copies and the backfill |
| `internal/geo/`     | Place names for positions, offline; `gen/` makes the list |
| `internal/match/`   | Decides whether two pictures are the same; pure functions |
| `internal/pick/`    | Chooses the photos of Highlights and Story; pure functions |
| `internal/drive/`   | Google sign-in, Drive API, sync; `drivetest/` is a fake Google |
| `internal/blob/`    | Object storage and the upload import            |
| `internal/testdb/`  | A throwaway schema for each test                |
| `scripts/`          | Database setup and the `make dev` watcher       |
| `data/`             | The dev binary and old uploads (git-ignored)    |

Templates and static files are embedded in the binary, so changing them needs a
rebuild.

## Pages

| URL                                  | Page                            |
|--------------------------------------|---------------------------------|
| `/`                                  | My trips                        |
| `/trips/new`                         | New trip                        |
| `/trips/{trip}`                      | Timeline                        |
| `/trips/{trip}/import`               | Check sorted photos             |
| `/trips/{trip}/places`               | Saved places                    |
| `/trips/{trip}/moments/new`          | Add a moment                    |
| `/trips/{trip}/moments/{moment}/edit`| Edit a moment                   |
| `/trips/{trip}/theme`                | Slideshow theme                 |
| `/trips/{trip}/open`                 | Trip opener                     |
| `/trips/{trip}/show`                 | Slideshow                       |
| `/trips/{trip}/playback`             | Play slideshow: mode, scope, speed |
| `/trips/{trip}/play`                 | Redirects to the slideshow      |
| `/trips/{trip}/add`                  | Add photos                      |
| `/trips/{trip}/gallery`              | Photos by moment; favourites    |
| `/trips/{trip}/duplicates`           | Look-alikes and skipped files   |
| `/trips/{trip}/import/photos`        | One day's photos, in pages      |
| `/trips/{trip}/drive`                | A trip's Drive folder and sync  |
| `/drive`                             | Google Drive connection         |
| `/drive/folders`                     | Choose a folder                 |
| `/healthz`                           | 200 when database and object storage answer |
