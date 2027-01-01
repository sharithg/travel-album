-- The original's format, as its size and bytes describe the original too: the
-- stored file may have been converted.
ALTER TABLE photo_prints ADD COLUMN src_format text NOT NULL DEFAULT '';

-- So far an upload is stored as it arrived, so its name says its format.
UPDATE photo_prints r SET src_format = CASE substring(p.url FROM '\.([a-z]+)$')
        WHEN 'jpg' THEN 'jpeg' WHEN 'png' THEN 'png' WHEN 'gif' THEN 'gif' WHEN 'webp' THEN 'webp' ELSE '' END
    FROM photos p
    WHERE p.trip_id = r.trip_id AND p.id = r.photo_id AND r.source = 'device';
