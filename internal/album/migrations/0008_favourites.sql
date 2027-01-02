-- Photos the user marked as favourites. Only a person sets or clears the mark.
ALTER TABLE photos ADD COLUMN favourite boolean NOT NULL DEFAULT false;
CREATE INDEX photos_favourite ON photos (trip_id, day) WHERE favourite;

-- How sharp the copy the album holds is (match.Sharpness). 0 = nothing to judge
-- it by; NULL = not measured yet.
ALTER TABLE photo_prints ADD COLUMN sharpness real;
