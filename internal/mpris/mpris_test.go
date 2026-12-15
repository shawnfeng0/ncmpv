package mpris

import (
	"testing"

	"github.com/godbus/dbus/v5"
	"github.com/shawnfeng0/ncmpv/internal/model"
)

func TestRepeatLoopConversion(t *testing.T) {
	cases := []struct {
		repeat string
		loop   string
	}{
		{"off", "None"},
		{"one", "Track"},
		{"all", "Playlist"},
	}
	for _, tc := range cases {
		if got := repeatToLoop(tc.repeat); got != tc.loop {
			t.Errorf("repeatToLoop(%q) = %q, want %q", tc.repeat, got, tc.loop)
		}
		if got, ok := loopToRepeat(tc.loop); !ok || got != tc.repeat {
			t.Errorf("loopToRepeat(%q) = (%q, %v), want (%q, true)", tc.loop, got, ok, tc.repeat)
		}
	}
	if _, ok := loopToRepeat("Invalid"); ok {
		t.Fatal("expected Invalid loop status to fail")
	}
}

func TestBuildMetadata(t *testing.T) {
	empty := buildMetadata(model.Status{}, 0)
	if got := empty["mpris:trackid"].Value(); got != dbus.ObjectPath("/org/mpris/MediaPlayer2/TrackList/NoTrack") {
		t.Fatalf("empty trackid = %v", got)
	}

	st := model.Status{
		Current: &model.Song{
			ID:      42,
			Name:    "晴天",
			Artists: []model.Artist{{Name: "周杰伦"}},
			Album:   model.Album{Name: "叶惠美", PicURL: "https://example.com/cover.jpg"},
		},
	}
	meta := buildMetadata(st, 269000000)
	if got := meta["xesam:title"].Value(); got != "晴天" {
		t.Fatalf("title = %v, want 晴天", got)
	}
	if got := meta["xesam:album"].Value(); got != "叶惠美" {
		t.Fatalf("album = %v, want 叶惠美", got)
	}
	if got := meta["mpris:length"].Value(); got != int64(269000000) {
		t.Fatalf("length = %v", got)
	}
}
