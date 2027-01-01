package album

import "testing"

func TestLocate(t *testing.T) {
	days := []string{"2026-05-12", "2026-05-13", "2026-05-14"}
	const one, two = "2026-05-12", "2026-05-13"
	for _, c := range []struct {
		name                             string
		want                             Where
		momentDay, photoDay, photoMoment string
		at                               Where
		named                            bool
	}{
		{"nothing", Where{}, "", "", "", Where{Day: one}, false},
		{"rubbish", Where{"nope", "x", "y"}, "", "", "", Where{Day: one}, false},
		{"day", Where{Day: two}, "", "", "", Where{Day: two}, true},
		{"moment gives the day", Where{Moment: "m"}, two, "", "", Where{two, "m", ""}, true},
		{"day beats a moment elsewhere", Where{Day: one, Moment: "m"}, two, "", "", Where{Day: one}, true},
		{"photo gives day and moment", Where{Photo: "p"}, "", two, "m", Where{two, "m", "p"}, true},
		{"photo of another moment", Where{Moment: "m", Photo: "p"}, two, two, "n", Where{two, "m", ""}, true},
		{"loose photo", Where{Photo: "p"}, "", two, "", Where{two, "", "p"}, true},
		{"undated photo", Where{Photo: "p"}, "", "", "", Where{Day: one}, false},
		{"photo on another day", Where{Day: one, Photo: "p"}, "", two, "m", Where{Day: one}, true},
	} {
		if at, named := Locate(days, c.want, c.momentDay, c.photoDay, c.photoMoment); at != c.at || named != c.named {
			t.Errorf("%s: %+v %v, want %+v %v", c.name, at, named, c.at, c.named)
		}
	}
	if at, named := Locate(nil, Where{Day: one}, "", "", ""); at != (Where{}) || named {
		t.Error("a trip without days has no position", at, named)
	}
}
