-- Coordinates for the seeded Portugal moments. Only moments that still have no
-- position and still name the seeded place are filled. A new database has no
-- rows yet; its seed data carries the same values.
UPDATE moments AS m
SET lat = s.lat, lng = s.lng
FROM (VALUES
    ('tram-28',       'Largo da Graça',               'Lisbon',       38.71706, -9.13022),
    ('first-sunset',  'Miradouro da Senhora do Monte', 'Lisbon',      38.71908, -9.13291),
    ('custard-tarts', 'Manteigaria, Chiado',          'Lisbon',       38.71076, -9.14406),
    ('alfama',        'Alfama',                       'Lisbon',       38.71177, -9.12838),
    ('pena-palace',   'Pena Palace',                  'Sintra',       38.78757, -9.39056),
    ('cabo-da-roca',  'Cabo da Roca',                 'Near Sintra',  38.78090, -9.49942),
    ('train-north',   'Lisbon to Porto',              'On the train', 40.22470, -8.44084),
    ('the-bridge',    'Dom Luís I Bridge',            'Porto',        41.14012, -8.60954),
    ('last-lunch',    'Matosinhos',                   'Porto',        41.18068, -8.68220)
) AS s (id, place_name, city, lat, lng)
WHERE m.trip_id = 'portugal' AND m.id = s.id
  AND m.place_name = s.place_name AND m.city = s.city
  AND m.lat IS NULL AND m.lng IS NULL;
