-- The look of a trip's slideshows. Existing trips get the Tiles theme. The
-- accent column is separate: it colours the trip list and timeline.
ALTER TABLE trips
    ADD COLUMN theme_bg text NOT NULL DEFAULT '#10213D'
        CHECK (theme_bg IN ('#10213D', '#FBE8CF', '#DDF0EE', '#1E1030', '#FFFFFF', '#17382F')),
    ADD COLUMN theme_line text NOT NULL DEFAULT '#F6B91A'
        CHECK (theme_line IN ('#F6B91A', '#B3461D', '#0B6B78', '#FF7FA5', '#2859A8', '#1A1A1A')),
    ADD COLUMN theme_lettering text NOT NULL DEFAULT 'bold'
        CHECK (theme_lettering IN ('bold', 'story', 'clean'));
