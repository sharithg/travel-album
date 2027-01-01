-- Google Drive sync. Nothing here is ever written back to Drive.

-- Synced photos have a small copy for grids; "" means use url.
ALTER TABLE photos ADD COLUMN thumb_url text NOT NULL DEFAULT '';

-- The connected Google account; there is at most one. token is the refresh
-- token, encrypted with TOKEN_KEY.
CREATE TABLE drive_account (
    id           integer PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    email        text NOT NULL DEFAULT '',
    token        bytea NOT NULL,
    problem      text NOT NULL DEFAULT '' CHECK (problem IN ('', 'reconnect', 'api_disabled')),
    problem_url  text NOT NULL DEFAULT '',
    connected_at timestamptz NOT NULL DEFAULT now()
);

-- A trip's Drive folder and the state of its latest run. A run holds the lease,
-- so one trip is synced by one process at a time.
CREATE TABLE drive_links (
    trip_id      text PRIMARY KEY REFERENCES trips (id) ON DELETE CASCADE,
    folder_id    text NOT NULL CHECK (folder_id <> ''),
    folder_name  text NOT NULL DEFAULT '',
    resource_key text NOT NULL DEFAULT '',
    linked_at    timestamptz NOT NULL DEFAULT now(),
    status       text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'done', 'error')),
    requested_at timestamptz NOT NULL DEFAULT now(),
    lease_owner  text NOT NULL DEFAULT '',
    lease_until  timestamptz,
    run_started  timestamptz,
    run_finished timestamptz,
    last_success timestamptz,
    listed       boolean NOT NULL DEFAULT false, -- the counts below are complete
    found        integer NOT NULL DEFAULT 0,
    present      integer NOT NULL DEFAULT 0,     -- found and already in the album
    added        integer NOT NULL DEFAULT 0,
    skips        jsonb NOT NULL DEFAULT '{}',    -- files not added, counted by reason
    failed       integer NOT NULL DEFAULT 0,
    error        text NOT NULL DEFAULT ''
);

-- One row per Drive file seen in a trip, kept after unlinking so that a photo is
-- never added twice. The object names are chosen before anything is stored, so
-- a run cut short overwrites them instead of leaving copies.
CREATE TABLE drive_files (
    trip_id     text NOT NULL REFERENCES trips (id) ON DELETE CASCADE,
    drive_id    text NOT NULL CHECK (drive_id <> ''),
    -- A skipped file is not fetched again.
    state       text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'done', 'skipped', 'failed')),
    skip_reason text NOT NULL DEFAULT '',
    name        text NOT NULL DEFAULT '',
    -- The original, as Drive listed it; 0 and '' = not said.
    size        bigint NOT NULL DEFAULT 0,
    width       integer NOT NULL DEFAULT 0,
    height      integer NOT NULL DEFAULT 0,
    md5         text NOT NULL DEFAULT '',
    object_base text NOT NULL,
    thumb_base  text NOT NULL,
    photo_id    text NOT NULL DEFAULT '',
    error       text NOT NULL DEFAULT '',
    attempts    integer NOT NULL DEFAULT 0,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (trip_id, drive_id)
);
