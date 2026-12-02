package scanner

import "testing"

func TestTrackTitleStripsMediaFormatMarker(t *testing.T) {
	tests := map[string]string{
		"Music/Adele - Hello.(ogg).strm":                        "Adele - Hello",
		"Music/F_I_R_飞儿乐团 - Fly Away.(ogg).strm":                "F_I_R_飞儿乐团 - Fly Away",
		"Music/Charlie Puth _ Selena Gomez - We Don.(ogg).strm": "Charlie Puth _ Selena Gomez - We Don",
		"Music/Adele - Hello.mp3":                               "Adele - Hello",
		"Music/001.mp3":                                         "001",
		"Music/某书 001.mp3":                                      "某书 001",
	}
	for input, want := range tests {
		if got := trackTitle(input); got != want {
			t.Errorf("trackTitle(%q) = %q, want %q", input, got, want)
		}
	}
}
