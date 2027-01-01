-- Who wrote a moment's title: 'auto' the app, 'user' a person. '' is a title
-- from before this was recorded, until the app has looked at it.
ALTER TABLE moments ADD COLUMN title_source text NOT NULL DEFAULT ''
	CHECK (title_source IN ('', 'auto', 'user'));
