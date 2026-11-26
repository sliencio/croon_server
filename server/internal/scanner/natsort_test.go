package scanner

import "testing"

func TestNaturalLess(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"01.mp3", "02.mp3", true},
		{"02.mp3", "10.mp3", true},
		{"10.mp3", "2.mp3", false},
		{"2.mp3", "10.mp3", true},
		{"第1章.mp3", "第2章.mp3", true},
		{"第2章.mp3", "第10章.mp3", true},
		{"track-001.flac", "track-0002.flac", true},
		{"a.mp3", "a.mp3", false},
	}

	for _, c := range cases {
		if got := naturalLess(c.a, c.b); got != c.want {
			t.Errorf("naturalLess(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestNaturalSortOrdersChapters(t *testing.T) {
	names := []string{"第10章.mp3", "第2章.mp3", "第1章.mp3"}
	// 冒泡一下，够用
	for i := 0; i < len(names); i++ {
		for j := i + 1; j < len(names); j++ {
			if naturalLess(names[j], names[i]) {
				names[i], names[j] = names[j], names[i]
			}
		}
	}
	want := []string{"第1章.mp3", "第2章.mp3", "第10章.mp3"}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("sorted = %v, want %v", names, want)
		}
	}
}
