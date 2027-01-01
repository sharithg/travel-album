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

Uploads (JPEG, PNG, WebP or GIF, 25 MB each) are stored as sent, so any location
metadata in them is kept.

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
| `/trips/{trip}/show`                 | Slideshow for a TV              |
| `/trips/{trip}/play`                 | Slideshow for a phone           |
| `/healthz`                           | 200 when database and object storage answer |
