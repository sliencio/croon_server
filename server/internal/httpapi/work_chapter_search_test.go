package httpapi_test

import (
	"context"
	"net/http"
	"testing"

	"croon/server/internal/catalog"
)

func TestWorkTrackListFindsExactChapterAcrossOrdinalGaps(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	source, err := h.cat.CreateSource(ctx, catalog.SourceSpec{
		Title: "Audiobooks", Kind: "local", RootPath: t.TempDir(), ContentType: catalog.ContentAudiobook,
	})
	if err != nil {
		t.Fatal(err)
	}
	workID, err := h.cat.UpsertWorkTyped(ctx, source.ID, "Test book", "Test book", source.ContentType)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.cat.SyncTracks(ctx, workID, []catalog.Track{
		{Ordinal: 1, Title: "First", FilePath: "one.mp3"},
		{Ordinal: 2987, Title: "Distant episode", FilePath: "distant.mp3"},
	}); err != nil {
		t.Fatal(err)
	}
	path := "/works/" + itoa(workID) + "/tracks"
	type page struct {
		Tracks []struct{ Ordinal int }
		Total  int
	}
	found := decode[page](t, h.doJSON(t, "GET", path+"?chapter=2987&limit=1&offset=2986", nil, token))
	if len(found.Tracks) != 1 || found.Total != 1 || found.Tracks[0].Ordinal != 2987 {
		t.Fatalf("exact chapter lookup returned %+v", found)
	}
	missing := decode[page](t, h.doJSON(t, "GET", path+"?chapter=2988", nil, token))
	if len(missing.Tracks) != 0 || missing.Total != 0 {
		t.Fatalf("missing chapter lookup returned %+v", missing)
	}
	if bad := h.doJSON(t, "GET", path+"?chapter=0", nil, token); bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid chapter returned %d", bad.StatusCode)
	}
}
