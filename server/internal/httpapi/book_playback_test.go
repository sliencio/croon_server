package httpapi_test

import "testing"

func TestBookPreferencesAndWholeBookMarks(t *testing.T) {
	h := newHarness(t)
	a := h.tokenFor(t, h.seedAdmin(t, "first", "pw"))
	b := h.tokenFor(t, h.seedAdmin(t, "second", "pw"))
	seedLibrary(t, h, a)
	const path = "/works/1/playback-settings"
	for _, patch := range []map[string]any{{"intro": 20, "outro": 15, "rewind": 10, "forward": 40}, {"speed": 1.75}, {"outro": 0}} {
		if r := h.doJSON(t, "PUT", path, patch, a); r.StatusCode != 204 {
			t.Fatal(r.StatusCode)
		}
	}
	if r := h.doJSON(t, "PUT", path, map[string]any{"intro": -1}, a); r.StatusCode != 400 {
		t.Fatal(r.StatusCode)
	}
	got := decode[map[string]float64](t, h.doJSON(t, "GET", path, nil, a))
	if got["speed"] != 1.75 || got["intro"] != 20 || got["outro"] != 0 || got["rewind"] != 10 || got["forward"] != 40 || len(got) != 5 {
		t.Fatal(got)
	}
	if got := decode[map[string]float64](t, h.doJSON(t, "GET", path, nil, b)); len(got) != 0 {
		t.Fatal(got)
	}
	for _, step := range []struct {
		method, token string
		want          int
	}{{"PUT", a, 2}, {"PUT", a, 2}, {"GET", b, 0}, {"DELETE", a, 0}, {"GET", a, 0}} {
		marks := decode[struct {
			TrackIDs []int64 `json:"track_ids"`
			Revision int64   `json:"revision"`
		}](t, h.doJSON(t, step.method, "/works/1/read-marks", nil, step.token))
		if len(marks.TrackIDs) != step.want || (step.method == "DELETE" && marks.Revision == 0) {
			t.Fatal(step.method, marks)
		}
	}
}
