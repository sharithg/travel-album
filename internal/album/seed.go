package album

import "fmt"

const photoDir = "/static/photos/"

// Seed returns the trips drawn in the design. The design states photo totals far
// above the 11 images it supplies, so the difference is held in ExtraPhotos.
func Seed() []Trip {
	portugal := Trip{
		ID: "portugal", Name: "Portugal", Accent: Accents[0], Theme: DefaultTheme,
		Summary: "Five days from Lisbon to Porto, mostly by tram, train and following our noses.",
		Cover:   Image{URL: photoDir + "tram.jpg", Alt: "Yellow tram in Lisbon", Position: "50% 62%"},
		Map: &TripMap{
			OpenerRoute: "M58.500 298L39 291L58.500 298Q84 190 99 55",
			OpenerAria:  "Map of the route from Lisbon to Sintra and north to Porto",
			Cities: []MapCity{
				{Name: "Lisbon", X: 58.5, Y: 298, R: 5, LabelX: 68, LabelY: 286, Anchor: "start"},
				{Name: "Sintra", X: 39, Y: 291, R: 4, LabelX: 30, LabelY: 285, Anchor: "end", LightLabel: true},
				{Name: "Porto", X: 99, Y: 55, R: 5, LabelX: 110, LabelY: 58, Anchor: "start"},
			},
			SlideRoute:  "M58 298L39 291L58 298L99 55",
			SlideAria:   "Map of the Portuguese coast with this stop marked",
			PlacesRoute: "M48 146L40 138L48 146Q190 120 328 88",
			Clusters: []Cluster{
				{Name: "Porto", X: 328, Y: 88, LabelX: 328, LabelY: 126, Anchor: "middle"},
				{Name: "Lisbon and Sintra", X: 58, Y: 148, LabelX: 84, LabelY: 170, Anchor: "start"},
			},
		},
	}
	const south, north = "Lisbon and Sintra", "Porto"
	pin := func(x, y int, city, cluster string) *MapPoint {
		return &MapPoint{X: x, Y: y, MiniX: x, MiniY: y, MiniAria: "Map showing " + city, Cluster: cluster}
	}
	// Coordinates are from OpenStreetMap; the train's is Coimbra-B station, on
	// the line. Migration 0003 gives existing databases the same values.
	position := map[string][2]float64{
		"tram-28":       {38.71706, -9.13022},
		"first-sunset":  {38.71908, -9.13291},
		"custard-tarts": {38.71076, -9.14406},
		"alfama":        {38.71177, -9.12838},
		"pena-palace":   {38.78757, -9.39056},
		"cabo-da-roca":  {38.78090, -9.49942},
		"train-north":   {40.22470, -8.44084},
		"the-bridge":    {41.14012, -8.60954},
		"last-lunch":    {41.18068, -8.68220},
	}
	type m struct {
		day             int
		photo, position string
		Moment
	}
	moments := []m{
		{0, "tram", "", Moment{ID: "tram-28", Time: "15:10", Title: "Tram 28 up to Graça", ShortTitle: "Tram 28",
			Caption: "Straight off the plane and onto the tram. We stood the whole way and nobody minded.",
			Place:   Place{Name: "Largo da Graça", City: "Lisbon", Category: CategorySights},
			Alt:     "Yellow tram 28 climbing a narrow street", ExtraPhotos: 7, Map: pin(58, 298, "Lisbon", south)}},
		{0, "sunset", "52% 50%", Moment{ID: "first-sunset", Time: "20:25", Title: "First sunset over the rooftops", ShortTitle: "Sunset",
			Caption: "Someone was playing guitar. We stayed until the streetlights came on.",
			Place: Place{Name: "Miradouro da Senhora do Monte", City: "Lisbon", Category: CategorySights,
				ListName: "Senhora do Monte viewpoint", PhoneLabel: "Senhora do Monte, Lisbon"},
			Verdict: VerdictAgain, Tip: "Arrive 40 minutes early for a spot on the wall.",
			Alt: "Two people watching the sun set over Lisbon", ExtraPhotos: 5, Map: pin(58, 298, "Lisbon", south)}},
		{1, "tarts", "", Moment{ID: "custard-tarts", Time: "09:20", Title: "Two custard tarts before breakfast", ShortTitle: "Custard tarts",
			Caption: "Still warm, with cinnamon on top. Then we went back in for two more.",
			Place: Place{Name: "Manteigaria, Chiado", City: "Lisbon", Category: CategoryFood,
				ListName: "Manteigaria", PhoneLabel: "Manteigaria, Lisbon"},
			Verdict: VerdictAgain, Tip: "Stand at the counter and watch them being made.",
			Alt: "Two custard tarts on a plate beside a coffee", ExtraPhotos: 4, Map: pin(58, 298, "Lisbon", south)}},
		{1, "alfama-door", "", Moment{ID: "alfama", Time: "11:45", Title: "Lost in Alfama, on purpose", ShortTitle: "Alfama",
			Caption: "We picked streets by their tiles. This green door won.",
			Place:   Place{Name: "Alfama", City: "Lisbon", Category: CategorySights},
			Alt:     "Green door in a wall of blue and white tiles", ExtraPhotos: 6, Map: pin(58, 298, "Lisbon", south)}},
		{2, "pena-palace", "", Moment{ID: "pena-palace", Time: "10:05", Title: "Pena Palace in the fog", ShortTitle: "Pena Palace",
			Caption: "We could not see it until we were right underneath. Then the colours came through.",
			Place:   Place{Name: "Pena Palace", City: "Sintra", Category: CategorySights},
			Verdict: VerdictOnce, Tip: "Take the first entry slot and bring a jacket.",
			Alt: "Red and yellow palace rising out of fog", ExtraPhotos: 8,
			Map: &MapPoint{X: 39, Y: 291, MiniX: 39, MiniY: 288, MiniAria: "Map showing Sintra, west of Lisbon",
				RefName: "Lisbon", RefX: 62, RefY: 292, Cluster: south}}},
		{2, "cabo-da-roca", "82% 50%", Moment{ID: "cabo-da-roca", Time: "16:40", Title: "The edge of Europe", ShortTitle: "Cabo da Roca",
			Caption: "So windy we had to shout. The most westerly point of the mainland.",
			Place:   Place{Name: "Cabo da Roca", City: "Near Sintra", Category: CategorySights, PhoneLabel: "Cabo da Roca"},
			Alt:     "Two people beside a lighthouse on a high cliff", ExtraPhotos: 6, Map: pin(33, 291, "Cabo da Roca", south)}},
		{3, "train", "", Moment{ID: "train-north", Time: "10:30", Title: "Slow train north", ShortTitle: "Train north",
			Caption: "Coffee, a window seat and nothing to do for three hours.",
			Place:   Place{Name: "Lisbon to Porto", City: "On the train", Category: CategorySights, PhoneLabel: "Lisbon to Porto"},
			Alt:     "Fields seen through a train window, coffee on the table", ExtraPhotos: 2, Map: pin(80, 165, "the train line north", north)}},
		{3, "bridge", "", Moment{ID: "the-bridge", Time: "18:50", Title: "Crossing the top of the bridge", ShortTitle: "The bridge",
			Caption: "We walked over on the high deck, with the metro passing right beside us.",
			Place:   Place{Name: "Dom Luís I Bridge", City: "Porto", Category: CategorySights},
			Verdict: VerdictAgain, Tip: "Cross at golden hour, then walk back along the river.",
			Alt: "Iron arch bridge over a river with a wooden boat", ExtraPhotos: 5, Map: pin(99, 55, "Porto", north)}},
		{4, "sardines", "", Moment{ID: "last-lunch", Time: "13:15", Title: "Sardines for the last lunch", ShortTitle: "Last lunch",
			Caption: "Grilled on the pavement outside. Best meal of the trip, no debate.",
			Place: Place{Name: "Matosinhos", City: "Porto", Category: CategoryFood,
				ListName: "Sardines in Matosinhos"},
			Verdict: VerdictAgain, Tip: "Follow the smoke and order the house wine.",
			Alt: "Three grilled sardines on a plate with lemon", ExtraPhotos: 6, Map: pin(97, 52, "Porto", north)}},
	}
	portugal.Days = []Day{
		{Date: "2026-05-12", City: "Lisbon", Summary: "Lisbon, tram and sunset", CoverID: "p-tram-28", CoverAlt: "Yellow tram in Lisbon"},
		{Date: "2026-05-13", City: "Lisbon", Summary: "Tarts and tiles in Alfama", CoverID: "p-alfama", CoverAlt: "Green door in a tiled wall", CoverPosition: "50% 80%"},
		{Date: "2026-05-14", City: "Sintra", Summary: "Sintra and the cliffs", CoverID: "p-pena-palace", CoverAlt: "Palace in the fog"},
		{Date: "2026-05-15", City: "Porto", ShortCity: "To Porto", Summary: "Train north to Porto", CoverID: "p-the-bridge", CoverAlt: "Iron bridge in Porto", CoverPosition: "50% 30%"},
		{Date: "2026-05-16", City: "Porto", Summary: "One last long lunch", CoverID: "p-last-lunch", CoverAlt: "Grilled sardines"},
	}
	for _, s := range moments {
		mo := s.Moment
		mo.Day = portugal.Days[s.day].Date
		mo.CoverID = "p-" + mo.ID
		mo.ObjectPosition = s.position
		mo.PlaceFromPhoto = true
		at := position[mo.ID]
		mo.Place.Lat, mo.Place.Lng = &at[0], &at[1]
		portugal.Moments = append(portugal.Moments, mo)
		portugal.Photos = append(portugal.Photos, Photo{ID: mo.CoverID, URL: photoDir + s.photo + ".jpg", Alt: mo.Alt, Day: mo.Day, MomentID: mo.ID})
	}
	// The import screen's six photos without a date.
	for i, p := range []struct{ file, alt, pos string }{
		{"cabo-da-roca", "Lighthouse", "90% 20%"}, {"tram", "Tram", ""}, {"tarts", "Coffee and tarts", "90% 0"},
		{"bridge", "Bridge", ""}, {"sunset", "Sunset", ""}, {"train", "Train window", ""},
	} {
		portugal.Photos = append(portugal.Photos, Photo{ID: fmt.Sprintf("p-undated-%d", i+1), URL: photoDir + p.file + ".jpg", Alt: p.alt, ObjectPosition: p.pos})
	}

	other := func(id, name, date, sortDate, accent, file, alt string, total, dots int) Trip {
		cover := Image{URL: photoDir + file + ".jpg", Alt: alt}
		return Trip{ID: id, Name: name, DateLabel: date, SortDate: sortDate, Accent: accent, Theme: DefaultTheme, Cover: cover,
			Photos:      []Photo{{ID: "p-" + id, URL: cover.URL, Alt: alt}},
			ExtraPhotos: total - 1, ListDots: dots}
	}
	return []Trip{
		portugal,
		other("lake-bled", "Lake Bled", "September 2025", "2025-09-01", Accents[1], "lake-bled", "Church on an island in a mountain lake", 41, 4),
		other("merzouga-dunes", "Merzouga dunes", "February 2025", "2025-02-01", Accents[2], "merzouga", "Camels crossing orange dunes", 87, 3),
	}
}
