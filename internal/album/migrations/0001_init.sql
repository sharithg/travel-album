CREATE TABLE trips (
    id             text PRIMARY KEY CHECK (id <> '' AND id <> 'new'),
    seq            bigint GENERATED ALWAYS AS IDENTITY,
    name           text NOT NULL CHECK (name <> ''),
    summary        text NOT NULL DEFAULT '',
    accent         text NOT NULL CHECK (accent ~ '^#[0-9A-Fa-f]{6}$'),
    cover_url      text NOT NULL DEFAULT '',
    cover_alt      text NOT NULL DEFAULT '',
    cover_position text NOT NULL DEFAULT '',
    date_label     text NOT NULL DEFAULT '',
    sort_date      date,
    extra_photos   integer NOT NULL DEFAULT 0 CHECK (extra_photos >= 0),
    list_dots      integer NOT NULL DEFAULT 0 CHECK (list_dots >= 0),
    map            jsonb -- fixed artwork for a drawn map; never queried
);

CREATE TABLE days (
    trip_id        text NOT NULL REFERENCES trips (id) ON DELETE CASCADE,
    date           date NOT NULL,
    city           text NOT NULL DEFAULT '',
    short_city     text NOT NULL DEFAULT '',
    summary        text NOT NULL DEFAULT '',
    cover_id       text,
    cover_alt      text NOT NULL DEFAULT '',
    cover_position text NOT NULL DEFAULT '',
    PRIMARY KEY (trip_id, date)
);

CREATE TABLE moments (
    trip_id          text NOT NULL REFERENCES trips (id) ON DELETE CASCADE,
    id               text NOT NULL CHECK (id <> ''),
    position         integer NOT NULL,
    day              date NOT NULL,
    time             text NOT NULL DEFAULT '' CHECK (time = '' OR time ~ '^([01]?[0-9]|2[0-3]):[0-5][0-9]$'),
    title            text NOT NULL CHECK (title <> ''),
    short_title      text NOT NULL DEFAULT '',
    caption          text NOT NULL DEFAULT '',
    place_name       text NOT NULL DEFAULT '',
    city             text NOT NULL DEFAULT '',
    list_name        text NOT NULL DEFAULT '',
    phone_label      text NOT NULL DEFAULT '',
    category         text NOT NULL DEFAULT '' CHECK (category IN ('', 'Food', 'Sights')),
    lat              double precision CHECK (lat BETWEEN -90 AND 90),
    lng              double precision CHECK (lng BETWEEN -180 AND 180),
    place_from_photo boolean NOT NULL DEFAULT false,
    verdict          text NOT NULL DEFAULT '' CHECK (verdict IN ('', 'again', 'once', 'skip')),
    tip              text NOT NULL DEFAULT '',
    cover_id         text,
    alt              text NOT NULL DEFAULT '',
    object_position  text NOT NULL DEFAULT '',
    extra_photos     integer NOT NULL DEFAULT 0 CHECK (extra_photos >= 0),
    -- Positions on the hand-drawn maps; all NULL when the moment has no pin.
    map_x            integer,
    map_y            integer,
    map_mini_x       integer,
    map_mini_y       integer,
    map_mini_aria    text,
    map_ref_name     text,
    map_ref_x        integer,
    map_ref_y        integer,
    map_cluster      text,
    PRIMARY KEY (trip_id, id),
    FOREIGN KEY (trip_id, day) REFERENCES days (trip_id, date) DEFERRABLE INITIALLY DEFERRED,
    CHECK (num_nulls(map_x, map_y, map_mini_x, map_mini_y, map_mini_aria, map_ref_name, map_ref_x, map_ref_y, map_cluster) IN (0, 9))
);
CREATE INDEX moments_day ON moments (trip_id, day);

CREATE TABLE photos (
    trip_id         text NOT NULL REFERENCES trips (id) ON DELETE CASCADE,
    id              text NOT NULL CHECK (id <> ''),
    position        integer NOT NULL,
    url             text NOT NULL CHECK (url <> ''),
    alt             text NOT NULL DEFAULT '',
    object_position text NOT NULL DEFAULT '',
    taken_at        timestamp, -- camera wall-clock time
    lat             double precision CHECK (lat BETWEEN -90 AND 90),
    lng             double precision CHECK (lng BETWEEN -180 AND 180),
    day             date,
    moment_id       text,
    PRIMARY KEY (trip_id, id),
    FOREIGN KEY (trip_id, day) REFERENCES days (trip_id, date) DEFERRABLE INITIALLY DEFERRED,
    FOREIGN KEY (trip_id, moment_id) REFERENCES moments (trip_id, id) DEFERRABLE INITIALLY DEFERRED,
    CHECK (moment_id IS NULL OR day IS NOT NULL)
);
CREATE INDEX photos_moment ON photos (trip_id, moment_id);
CREATE INDEX photos_day ON photos (trip_id, day);

ALTER TABLE days ADD FOREIGN KEY (trip_id, cover_id) REFERENCES photos (trip_id, id) DEFERRABLE INITIALLY DEFERRED;
ALTER TABLE moments ADD FOREIGN KEY (trip_id, cover_id) REFERENCES photos (trip_id, id) DEFERRABLE INITIALLY DEFERRED;

-- One row per data set that has been seeded, so it is never seeded again.
CREATE TABLE seeds (
    name       text PRIMARY KEY,
    applied_at timestamptz NOT NULL DEFAULT now()
);
