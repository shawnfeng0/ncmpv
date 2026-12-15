package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/shawnfeng0/ncmpv/internal/config"
	"github.com/shawnfeng0/ncmpv/internal/model"
)

func testModel() Model {
	m := New(&config.Config{Volume: 80, Quality: "exhigh", Cookies: map[string]string{"MUSIC_U": "tok"}}, nil)
	m.ready = true
	m.width = 100
	m.height = 30
	m.view = viewRanks
	m.tabIdx = tabIndex(viewRanks)
	m.ranks.setItems([]item{{title: "a"}, {title: "b"}, {title: "c"}})
	return m
}

func TestUnloggedInDoesNotSpinForever(t *testing.T) {
	m := New(&config.Config{Volume: 80, Quality: "exhigh"}, nil)
	m.ready = true
	m.width = 100
	m.height = 30
	if m.playlistsLoading || m.accountLoading {
		t.Fatal("playlistsLoading/accountLoading should be false when not logged in")
	}
	view := m.View()
	if !strings.Contains(view, "未登录") {
		t.Fatalf("expected login prompt when unlogged in, got:\n%s", view)
	}
}

func TestFirstRunWithoutCachedUIDLoadsPlaylists(t *testing.T) {
	t.Setenv("NCMPV_CONFIG_DIR", t.TempDir())
	// Logged in with cookie, but UserID is not cached yet (0).
	cfg := &config.Config{Volume: 80, Quality: "exhigh", Cookies: map[string]string{"MUSIC_U": "tok"}}
	m := New(cfg, nil)
	if m.playlistsLoading {
		t.Fatal("playlistsLoading must be false while waiting for Account() to resolve UID")
	}
	if !m.accountLoading {
		t.Fatal("accountLoading should be true when logged in")
	}

	got, cmd := m.Update(accountMsg{user: &model.User{ID: 42, Nickname: "Alice"}})
	mm := got.(Model)
	if mm.accountLoading {
		t.Fatal("accountLoading should clear after accountMsg")
	}
	if !mm.playlistsLoading || cmd == nil {
		t.Fatalf("expected loadUserPlaylists to be dispatched on accountMsg, playlistsLoading=%v cmd=%v", mm.playlistsLoading, cmd != nil)
	}
	if cfg.UserID != 42 || cfg.Nickname != "Alice" {
		t.Fatalf("expected cached user metadata in config, got uid=%d nick=%q", cfg.UserID, cfg.Nickname)
	}
}

func TestHeaderDoesNotExceedTerminalWidth(t *testing.T) {
	m := testModel()
	m.user = &model.User{ID: 1, Nickname: "很长的测试用户名VeryLongNickname"}
	for _, w := range []int{40, 80, 100, 120} {
		m.width = w
		h := m.headerLine()
		if got := lipgloss.Width(h); got > w {
			t.Fatalf("width=%d: headerLine width = %d (overflows terminal)", w, got)
		}
	}
}

func TestListMoveAndBatchedRunes(t *testing.T) {
	m := testModel()
	got, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	mm := got.(Model)
	if mm.ranks.cursor != 1 {
		t.Fatalf("j cursor = %d, want 1", mm.ranks.cursor)
	}
	got, _ = mm.Update(tea.KeyMsg{Type: tea.KeyDown})
	mm = got.(Model)
	if mm.ranks.cursor != 2 {
		t.Fatalf("down cursor = %d, want 2", mm.ranks.cursor)
	}
	got, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	mm = got.(Model)
	if mm.ranks.cursor != 1 {
		t.Fatalf("k cursor = %d, want 1", mm.ranks.cursor)
	}

	got, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("rr")})
	mm = got.(Model)
	if mm.status.Repeat != "one" {
		t.Fatalf("rr repeat = %q, want one", mm.status.Repeat)
	}
}

func TestDeletePlaylistRequiresConfirmation(t *testing.T) {
	m := testModel()
	m.user = &model.User{ID: 100, Nickname: "tester"}
	m.view = viewPlaylists
	m.tabIdx = tabIndex(viewPlaylists)
	m.playlists.setItems(playlistItems([]model.Playlist{
		{ID: 1, Name: "tester喜欢的音乐", CreatorID: 100, TrackCount: 10},
		{ID: 2, Name: "我的自建歌单", CreatorID: 100, TrackCount: 5},
		{ID: 3, Name: "别人的歌单", CreatorID: 999, TrackCount: 8},
	}))

	// Index 0 ("喜欢的音乐") is protected.
	got, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	mm := got.(Model)
	if mm.confirm != nil {
		t.Fatal("should not confirm deleting favorite playlist")
	}

	// Index 2 (another user's playlist) cannot be deleted.
	mm.playlists.cursor = 2
	got, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	mm = got.(Model)
	if mm.confirm != nil {
		t.Fatal("should not confirm deleting non-owned playlist")
	}

	// Index 1 (own playlist) prompts for confirmation.
	mm.playlists.cursor = 1
	got, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	mm = got.(Model)
	if mm.confirm == nil || mm.confirm.kind != confirmDeletePlaylist || mm.confirm.id != 2 {
		t.Fatalf("expected delete confirmation for playlist 2, got %+v", mm.confirm)
	}

	// Pressing 'n' cancels without issuing command.
	got, cmd := mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	mm = got.(Model)
	if mm.confirm != nil || cmd != nil {
		t.Fatalf("expected cancel on 'n', confirm=%+v cmd=%v", mm.confirm, cmd != nil)
	}

	// Pressing 'd' then 'y' triggers delete command.
	got, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	mm = got.(Model)
	got, cmd = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	mm = got.(Model)
	if mm.confirm != nil || cmd == nil {
		t.Fatalf("expected delete command on 'y', confirm=%+v cmd=%v", mm.confirm, cmd != nil)
	}
}

func TestDeletePlaylistTrackRequiresConfirmation(t *testing.T) {
	m := testModel()
	m.user = &model.User{ID: 100, Nickname: "tester"}
	m.view = viewSongs
	m.songsPlaylistID = 55
	m.songsPlaylistEditable = true
	m.songsRawTitle = "我的歌单"
	m.songsTitle = "我的歌单（2 首）"
	m.songs.setItems(songItems([]model.Song{
		{ID: 101, Name: "第一首"},
		{ID: 102, Name: "第二首"},
	}))

	// Pressing 'd' prompts for secondary confirmation.
	got, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	mm := got.(Model)
	if mm.confirm == nil || mm.confirm.kind != confirmDeletePlaylistTrack || mm.confirm.playlistID != 55 || mm.confirm.id != 101 {
		t.Fatalf("expected track delete confirmation, got %+v", mm.confirm)
	}

	// Pressing 'y' issues delete command.
	got, cmd := mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	mm = got.(Model)
	if mm.confirm != nil || cmd == nil {
		t.Fatalf("expected delete track cmd on 'y', confirm=%+v cmd=%v", mm.confirm, cmd != nil)
	}

	// Handling deletePlaylistTrackMsg removes song in-place and updates count.
	got, _ = mm.Update(deletePlaylistTrackMsg{playlistID: 55, songID: 101, text: "已从歌单移除「第一首」"})
	mm = got.(Model)
	if mm.songs.len() != 1 || mm.songs.items[0].song.ID != 102 {
		t.Fatalf("expected only song 102 remaining, got len=%d", mm.songs.len())
	}
	if mm.songsTitle != "我的歌单（1 首）" {
		t.Fatalf("songsTitle = %q, want 我的歌单（1 首）", mm.songsTitle)
	}

	// Non-editable list (e.g. rank) refuses deletion.
	mm.songsPlaylistEditable = false
	got, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	mm = got.(Model)
	if mm.confirm != nil {
		t.Fatal("should not confirm deleting from non-editable playlist")
	}
}

func TestNoCopyrightSongMarkedAndBlocked(t *testing.T) {
	m := testModel()
	m.view = viewSongs
	m.songs.setItems(songItems([]model.Song{
		{ID: 1, Name: "下架歌曲", Artists: []model.Artist{{Name: "某歌手"}}, Duration: 180000, NoCopyright: true},
		{ID: 2, Name: "正常歌曲", Artists: []model.Artist{{Name: "某歌手"}}, Duration: 180000, NoCopyright: false},
	}))

	if !strings.Contains(m.songs.items[0].meta, "[无版权]") {
		t.Fatalf("expected [无版权] tag in meta, got %q", m.songs.items[0].meta)
	}
	if strings.Contains(m.songs.items[1].meta, "[无版权]") {
		t.Fatalf("unexpected [无版权] tag on playable song: %q", m.songs.items[1].meta)
	}

	// Pressing Enter on a no-copyright song shows error notice instead of playing.
	got, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	mm := got.(Model)
	if cmd != nil || !mm.noticeErr || !strings.Contains(mm.notice, "暂无版权") {
		t.Fatalf("expected no-copyright error notice, cmd=%v notice=%q err=%v", cmd != nil, mm.notice, mm.noticeErr)
	}
}

func TestMouseListTabsAndControls(t *testing.T) {
	m := testModel()
	m.ranks.setItems([]item{
		{title: "r1", rank: &model.Rank{ID: 1, Name: "r1"}},
		{title: "r2", rank: &model.Rank{ID: 2, Name: "r2"}},
		{title: "r3", rank: &model.Rank{ID: 3, Name: "r3"}},
		{title: "r4", rank: &model.Rank{ID: 4, Name: "r4"}},
		{title: "r5", rank: &model.Rank{ID: 5, Name: "r5"}},
	})

	// Single click selects row 2 (y=4 -> index 1).
	got, _ := m.Update(tea.MouseMsg{X: 10, Y: 4, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	mm := got.(Model)
	if mm.ranks.cursor != 1 {
		t.Fatalf("click y=4 cursor = %d, want 1", mm.ranks.cursor)
	}

	// Double click opens rank.
	got, cmd := mm.Update(tea.MouseMsg{X: 10, Y: 4, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	mm = got.(Model)
	if mm.view != viewSongs || cmd == nil {
		t.Fatalf("double click view=%v cmd=%v, want viewSongs + cmd", mm.view, cmd != nil)
	}

	// Clicking title row (y=2) goes back to viewRanks.
	got, _ = mm.Update(tea.MouseMsg{X: 2, Y: 2, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	mm = got.(Model)
	if mm.view != viewRanks {
		t.Fatalf("back click view = %v, want viewRanks", mm.view)
	}

	// Wheel down scrolls cursor by 3.
	got, _ = mm.Update(tea.MouseMsg{X: 10, Y: 5, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown})
	mm = got.(Model)
	if mm.ranks.cursor != 4 {
		t.Fatalf("wheel down cursor = %d, want 4", mm.ranks.cursor)
	}

	// Click "帮助" tab on row 1.
	x := 0
	for i := 0; i < len(tabs)-1; i++ {
		x += lipgloss.Width(styleTab.Render(tabs[i].name)) + 1
	}
	got, _ = mm.Update(tea.MouseMsg{X: x + 1, Y: 1, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	mm = got.(Model)
	if mm.view != viewHelp {
		t.Fatalf("tab click view = %v, want viewHelp", mm.view)
	}

	// Progress bar click seeks; player wheel adjusts volume.
	mm.status.Duration = 100
	barStart, barW := mm.progressBarBounds()
	got, _ = mm.Update(tea.MouseMsg{X: barStart + barW/2, Y: mm.height - 3, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	mm = got.(Model)
	if mm.status.Position <= 40 || mm.status.Position >= 60 {
		t.Fatalf("seek position = %v, want ~50", mm.status.Position)
	}

	got, _ = mm.Update(tea.MouseMsg{X: 10, Y: mm.height - 3, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelUp})
	mm = got.(Model)
	if mm.status.Volume != 85 {
		t.Fatalf("player wheel up volume = %d, want 85", mm.status.Volume)
	}
}

func TestParseCollectionTarget(t *testing.T) {
	tests := []struct {
		in   string
		id   int64
		kind string
	}{
		{"https://music.163.com/#/playlist?id=3778678", 3778678, "playlist"},
		{"https://music.163.com/album?id=32311", 32311, "album"},
		{"https://music.163.com/#/playlist/3778678", 3778678, "playlist"},
		{"album:12345", 12345, "album"},
		{"3778678", 3778678, "auto"},
		{"not an id", 0, "auto"},
	}
	for _, tt := range tests {
		id, kind := parseCollectionTarget(tt.in)
		if id != tt.id || kind != tt.kind {
			t.Errorf("parseCollectionTarget(%q) = (%d, %q), want (%d, %q)", tt.in, id, kind, tt.id, tt.kind)
		}
	}
}
