package hls

import "testing"

func TestParseFormat(t *testing.T) {
	cases := []struct {
		raw   string
		want  Format
		valid bool
	}{
		{"", FormatAAC, true},
		{"aac", FormatAAC, true},
		{"AAC", FormatAAC, true},
		{" mp3 ", FormatMP3, true},
		{"MP3", FormatMP3, true},
		{"ogg", "", false},
		{"flac", "", false},
		{"mp4", "", false},
	}
	for _, tc := range cases {
		got, ok := ParseFormat(tc.raw)
		if ok != tc.valid || got != tc.want {
			t.Errorf("ParseFormat(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.want, tc.valid)
		}
	}
}

func TestFormatContentType(t *testing.T) {
	if got := FormatAAC.ContentType(); got != "audio/mp4" {
		t.Errorf("aac content type = %q", got)
	}
	if got := FormatMP3.ContentType(); got != "audio/mpeg" {
		t.Errorf("mp3 content type = %q", got)
	}
	if FormatAAC.ext() != "m4a" || FormatMP3.ext() != "mp3" {
		t.Errorf("ext mismatch: %q %q", FormatAAC.ext(), FormatMP3.ext())
	}
}
