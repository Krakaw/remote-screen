package input

import (
	"image"
	"testing"
)

func TestDefaultPlaces(t *testing.T) {
	wide, side := image.Rect(0, 0, 5120, 1440), image.Rect(5120, -207, 7680, 1233)
	displays := []image.Rectangle{wide, side}
	screen := Screen{1920, 1080}
	for _, tc := range []struct {
		side string
		want image.Rectangle
	}{
		{Right, image.Rect(7680, -207, 10240, 1233)}, // not over the display on the right
		{Left, image.Rect(-2560, 0, 0, 1440)},
		{Above, image.Rect(0, -2880, 5120, 0)},
		{Below, image.Rect(0, 1440, 5120, 4320)},
		{Shortcut, image.Rectangle{}},
	} {
		if got := Arrange(displays, nil, []Seat{{Side: tc.side, Screen: screen}})[0]; got != tc.want {
			t.Errorf("%s = %v, want %v", tc.side, got, tc.want)
		}
	}
	two := Arrange([]image.Rectangle{wide}, nil, []Seat{{Side: Right, Screen: screen}, {Side: Right, Screen: screen}})
	if two[0].Overlaps(two[1]) || two[1].Empty() {
		t.Error("two PCs on one side share a place", two)
	}
	if got := Arrange(nil, nil, []Seat{{Side: Right, Screen: screen}})[0]; !got.Empty() {
		t.Error("placed a PC with no Mac display", got)
	}
}

func TestDropSettlesAgainstAScreen(t *testing.T) {
	mac := image.Rect(0, 0, 1000, 800)
	pc := Seat{Side: Right, Screen: Screen{800, 400}}
	for _, tc := range []struct {
		name string
		drop Place
		want Place
	}{
		{"exactly touching", Place{1000, 333, 400}, Place{1000, 333, 400}},
		{"across a gap", Place{1300, 333, 400}, Place{1000, 333, 400}},
		{"over the Mac", Place{850, 333, 400}, Place{1000, 333, 400}},
		{"above the top", Place{210, -350, 400}, Place{210, -200, 400}},
		{"past a corner", Place{1100, 1000, 400}, Place{904, 800, 400}},
	} {
		if got := pc.Drop(tc.drop, []image.Rectangle{mac}); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
	other := image.Rect(1000, 0, 1400, 200)
	got := pc.at(pc.Drop(Place{1020, 30, 400}, []image.Rectangle{mac, other}))
	if got.Overlaps(mac) || got.Overlaps(other) || got.Min != image.Pt(1000, 200) {
		t.Error("covered another PC or left a gap to the Mac", got)
	}
}

func TestSavedPlacesSurviveChanges(t *testing.T) {
	laptop, monitor := image.Rect(0, 0, 1000, 800), image.Rect(1000, 0, 2000, 800)
	screen := Screen{1000, 800}
	near := Seat{Side: Left, Screen: screen, Place: &Place{2000, 0, 1000}}
	far := Seat{Side: Left, Screen: screen, Place: &Place{3000, 50, 1000}}
	// The far PC hangs off the near one, whichever connected first.
	for _, seats := range [][]Seat{{near, far}, {far, near}} {
		for i, b := range Arrange([]image.Rectangle{laptop, monitor}, nil, seats) {
			if b != seats[i].at(*seats[i].Place) {
				t.Error("moved a PC that fits", b)
			}
		}
	}
	if got := Arrange([]image.Rectangle{laptop}, nil, []Seat{near})[0]; got != image.Rect(1000, 0, 2000, 800) {
		t.Error("unreachable after unplugging the monitor", got)
	}
	if *near.Place != (Place{2000, 0, 1000}) {
		t.Error("forgot the place beside the monitor")
	}
	if got := Arrange([]image.Rectangle{laptop, monitor}, nil, []Seat{far})[0]; got.Min.X != 2000 {
		t.Error("the far PC is stranded without the near one", got)
	}
}
