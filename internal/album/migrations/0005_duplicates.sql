-- Duplicate detection. Nothing here removes a photo by itself.

-- A day the user took off a photo is not filled in again from a better copy.
ALTER TABLE photos ADD COLUMN day_chosen boolean NOT NULL DEFAULT false;

-- The fingerprint of the copy the album holds of each uploaded photo. A photo
-- without a row has not been looked at yet. thumb is NULL for a picture that
-- cannot be decoded here, which then matches only by its file.
CREATE TABLE photo_prints (
    trip_id    text NOT NULL,
    photo_id   text NOT NULL,
    sha256     text NOT NULL DEFAULT '', -- of the original file; '' = not known
    md5        text NOT NULL DEFAULT '',
    phash      bigint NOT NULL DEFAULT 0,
    dhash      bigint NOT NULL DEFAULT 0,
    thumb      bytea,
    low_detail boolean NOT NULL DEFAULT false,
    width      integer NOT NULL DEFAULT 0, -- stored copy, upright
    height     integer NOT NULL DEFAULT 0,
    bytes      bigint NOT NULL DEFAULT 0,
    src_width  integer NOT NULL DEFAULT 0, -- original, upright
    src_height integer NOT NULL DEFAULT 0,
    src_bytes  bigint NOT NULL DEFAULT 0,
    source     text NOT NULL DEFAULT 'device' CHECK (source IN ('device', 'drive')),
    PRIMARY KEY (trip_id, photo_id),
    FOREIGN KEY (trip_id, photo_id) REFERENCES photos (trip_id, id) ON DELETE CASCADE
);
CREATE INDEX photo_prints_sha256 ON photo_prints (trip_id, sha256) WHERE sha256 <> '';
CREATE INDEX photo_prints_md5 ON photo_prints (trip_id, md5) WHERE md5 <> '';

-- Files known to stand for a photo although it no longer holds them: a copy
-- that was replaced by a better one, or removed by the user.
CREATE TABLE photo_aliases (
    trip_id  text NOT NULL,
    photo_id text NOT NULL,
    sha256   text NOT NULL DEFAULT '',
    md5      text NOT NULL DEFAULT '',
    PRIMARY KEY (trip_id, photo_id, sha256, md5),
    FOREIGN KEY (trip_id, photo_id) REFERENCES photos (trip_id, id) ON DELETE CASCADE
);
CREATE INDEX photo_aliases_sha256 ON photo_aliases (trip_id, sha256) WHERE sha256 <> '';
CREATE INDEX photo_aliases_md5 ON photo_aliases (trip_id, md5) WHERE md5 <> '';

-- Two photos that look alike, a < b. 'different' = the user keeps both, and
-- they are never suggested again.
CREATE TABLE photo_pairs (
    trip_id    text NOT NULL,
    a          text NOT NULL,
    b          text NOT NULL,
    state      text NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'different')),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (trip_id, a, b),
    CHECK (a < b),
    FOREIGN KEY (trip_id, a) REFERENCES photos (trip_id, id) ON DELETE CASCADE,
    FOREIGN KEY (trip_id, b) REFERENCES photos (trip_id, id) ON DELETE CASCADE
);
CREATE INDEX photo_pairs_b ON photo_pairs (trip_id, b);

-- What an upload or sync did not add as a new photo, so that nothing is silent.
-- The skipped file itself is not kept. No foreign key on photo_id: the record
-- outlives the photo it matched.
CREATE TABLE photo_skips (
    trip_id    text NOT NULL REFERENCES trips (id) ON DELETE CASCADE,
    id         text NOT NULL,
    photo_id   text NOT NULL,
    kind       text NOT NULL CHECK (kind IN ('exact', 'same', 'replaced')),
    source     text NOT NULL CHECK (source IN ('device', 'drive')),
    drive_id   text NOT NULL DEFAULT '',
    sha256     text NOT NULL DEFAULT '',
    name       text NOT NULL DEFAULT '',
    width      integer NOT NULL DEFAULT 0,
    height     integer NOT NULL DEFAULT 0,
    bytes      bigint NOT NULL DEFAULT 0,
    taken_at   timestamp,
    moment_id  text NOT NULL DEFAULT '', -- the moment it was being added to
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (trip_id, id)
);
CREATE INDEX photo_skips_new ON photo_skips (trip_id, created_at DESC);

-- "Add anyway" for a Drive file: fetched again and added whatever it matches.
ALTER TABLE drive_files ADD COLUMN allow_duplicate boolean NOT NULL DEFAULT false;
