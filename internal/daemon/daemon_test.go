package daemon

import (
	"encoding/json"
	"testing"

	"github.com/shawnfeng0/ncmpv/internal/config"
	"github.com/shawnfeng0/ncmpv/internal/model"
)

func rawArgs(t *testing.T, v any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestVolumeDeltaAndClamp(t *testing.T) {
	t.Setenv("NCMPV_STATE_DIR", t.TempDir())
	d := &Daemon{cfg: &config.Config{Volume: 80}}
	d.state.Volume = 80

	resp := d.handleVolumeLocked(rawArgs(t, map[string]int{"delta": 5}))
	if !resp.OK || d.state.Volume != 85 {
		t.Fatalf("delta +5 = %d, ok=%v, err=%s", d.state.Volume, resp.OK, resp.Error)
	}
	resp = d.handleVolumeLocked(rawArgs(t, map[string]int{"delta": -200}))
	if !resp.OK || d.state.Volume != 0 {
		t.Fatalf("delta -200 = %d, ok=%v, err=%s", d.state.Volume, resp.OK, resp.Error)
	}
	resp = d.handleVolumeLocked(rawArgs(t, map[string]int{"delta": 200}))
	if !resp.OK || d.state.Volume != 100 {
		t.Fatalf("delta +200 = %d, ok=%v, err=%s", d.state.Volume, resp.OK, resp.Error)
	}
	resp = d.handleVolumeLocked(rawArgs(t, map[string]int{"level": 70}))
	if !resp.OK || d.state.Volume != 70 {
		t.Fatalf("level 70 = %d, ok=%v, err=%s", d.state.Volume, resp.OK, resp.Error)
	}
}

func TestRepeatCycleAndMode(t *testing.T) {
	t.Setenv("NCMPV_STATE_DIR", t.TempDir())
	d := &Daemon{cfg: &config.Config{}}
	d.state.Repeat = "off"

	resp := d.handleRepeatLocked(rawArgs(t, map[string]int{"cycle": 1}))
	if !resp.OK || d.state.Repeat != "all" {
		t.Fatalf("cycle 1 = %q, ok=%v, err=%s", d.state.Repeat, resp.OK, resp.Error)
	}
	resp = d.handleRepeatLocked(rawArgs(t, map[string]int{"cycle": 1}))
	if !resp.OK || d.state.Repeat != "one" {
		t.Fatalf("cycle 2 = %q, ok=%v, err=%s", d.state.Repeat, resp.OK, resp.Error)
	}
	resp = d.handleRepeatLocked(rawArgs(t, map[string]int{"cycle": 1}))
	if !resp.OK || d.state.Repeat != "off" {
		t.Fatalf("cycle 3 = %q, ok=%v, err=%s", d.state.Repeat, resp.OK, resp.Error)
	}
	resp = d.handleRepeatLocked(rawArgs(t, map[string]string{"mode": "one"}))
	if !resp.OK || d.state.Repeat != "one" {
		t.Fatalf("mode one = %q, ok=%v, err=%s", d.state.Repeat, resp.OK, resp.Error)
	}
	resp = d.handleRepeatLocked(rawArgs(t, map[string]string{"mode": "bogus"}))
	if resp.OK {
		t.Fatal("invalid repeat mode accepted")
	}
}

func TestQueueEnqueueRemoveClear(t *testing.T) {
	t.Setenv("NCMPV_STATE_DIR", t.TempDir())
	d := &Daemon{cfg: &config.Config{}}

	songs := []model.Song{
		{ID: 1, Name: "s1"},
		{ID: 2, Name: "s2"},
		{ID: 3, Name: "s3"},
	}
	resp := d.handleEnqueueLocked(rawArgs(t, map[string]any{"songs": songs, "next": false}))
	if !resp.OK || len(d.state.Queue) != 3 {
		t.Fatalf("enqueue = %v len=%d", resp, len(d.state.Queue))
	}

	d.state.Index = 1
	resp = d.handleRemoveLocked(rawArgs(t, map[string]int{"index": 0}))
	if !resp.OK || len(d.state.Queue) != 2 || d.state.Index != 0 {
		t.Fatalf("remove 0: len=%d idx=%d err=%s", len(d.state.Queue), d.state.Index, resp.Error)
	}

	resp = d.handleClearLocked()
	if !resp.OK || len(d.state.Queue) != 0 || d.state.Playing {
		t.Fatalf("clear: len=%d playing=%v", len(d.state.Queue), d.state.Playing)
	}
}

func TestShuffleKeepsSelectedSongFirst(t *testing.T) {
	t.Setenv("NCMPV_STATE_DIR", t.TempDir())
	t.Setenv("NCMPV_CONFIG_DIR", t.TempDir())
	d := &Daemon{cfg: &config.Config{}}
	d.state.Shuffle = true

	songs := make([]model.Song, 10)
	for i := range songs {
		songs[i] = model.Song{ID: int64(i + 1), Name: "s", Fee: 1}
	}

	// All tracks have Fee=1 and no login so playAtOrAfterLocked returns quickly
	// without network/mpv, after arranging d.state.Queue.
	_ = d.handlePlayQueueLocked(rawArgs(t, map[string]any{
		"songs": songs,
		"index": 6,
	}))
	if len(d.state.Queue) != 10 || d.state.Queue[0].ID != 7 {
		t.Fatalf("selected song ID 7 should be first after shuffle, got ID %d", d.state.Queue[0].ID)
	}
}
