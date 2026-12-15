// Package api wraps the NetEase Cloud Music API used by ncmpv.
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-musicfox/netease-music/service"
	"github.com/go-musicfox/netease-music/util"

	"github.com/shawnfeng0/ncmpv/internal/config"
	"github.com/shawnfeng0/ncmpv/internal/model"
)

const musicHost = "https://music.163.com"

// ErrNeedLogin is returned when the API requires a valid login cookie.
var ErrNeedLogin = errors.New("需要登录：请按 L 扫码登录或运行 ncmpv login")

// Client talks to the NetEase API using a cookie jar.
type Client struct {
	cfg *config.Config
	jar http.CookieJar
}

// New creates a client and installs its cookie jar for the netease-music package.
func New(cfg *config.Config) (*Client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	target, _ := url.Parse(musicHost)
	for name, value := range cfg.Cookies {
		if value == "" {
			continue
		}
		jar.SetCookies(target, []*http.Cookie{{
			Name:  name,
			Value: value,
			Path:  "/",
		}})
	}
	util.SetGlobalCookieJar(jar)
	return &Client{cfg: cfg, jar: jar}, nil
}

// SaveCookies persists all cookies currently held by the jar.
func (c *Client) SaveCookies() error {
	target, _ := url.Parse(musicHost)
	cookies := map[string]string{}
	for _, ck := range c.jar.Cookies(target) {
		if ck.Value != "" {
			cookies[ck.Name] = ck.Value
		}
	}
	if len(cookies) == 0 {
		return nil
	}
	if c.cfg.Cookies == nil {
		c.cfg.Cookies = map[string]string{}
	}
	for k, v := range cookies {
		c.cfg.Cookies[k] = v
	}
	return c.cfg.Save()
}

// ImportCookieString imports a raw "MUSIC_U=...; __csrf=..." cookie string.
func (c *Client) ImportCookieString(raw string) error {
	cookies := util.ParseCookieString(raw)
	if len(cookies) == 0 {
		return errors.New("cookie 格式不正确，应形如 MUSIC_U=xxx; __csrf=yyy")
	}
	if _, ok := cookies["MUSIC_U"]; !ok {
		return errors.New("cookie 中缺少 MUSIC_U，无法登录")
	}
	target, _ := url.Parse(musicHost)
	for name, value := range cookies {
		c.jar.SetCookies(target, []*http.Cookie{{Name: name, Value: value, Path: "/"}})
	}
	util.SetGlobalCookieJar(c.jar)
	return c.SaveCookies()
}

// parse validates the HTTP status and the "code" field of a response body.
func parse(code float64, body []byte, out any) error {
	if int(code) != http.StatusOK {
		return fmt.Errorf("网易云接口 HTTP %v", code)
	}
	var env struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Msg     string `json:"msg"`
	}
	if err := json.Unmarshal(body, &env); err == nil {
		switch env.Code {
		case 0, 200:
		case 301, 302, 20001:
			return ErrNeedLogin
		case -462:
			return errors.New("请求过于频繁，请稍后再试")
		default:
			msg := env.Message
			if msg == "" {
				msg = env.Msg
			}
			if msg == "" {
				msg = "未知错误"
			}
			return fmt.Errorf("网易云接口错误 %d: %s", env.Code, msg)
		}
	}
	if out != nil {
		return json.Unmarshal(body, out)
	}
	return nil
}

// Account returns the currently logged-in user.
func (c *Client) Account() (*model.User, error) {
	svc := service.UserAccountService{}
	code, body := svc.AccountInfo()
	var resp struct {
		Profile *struct {
			UserID    int64  `json:"userId"`
			Nickname  string `json:"nickname"`
			AvatarURL string `json:"avatarUrl"`
			VipType   int    `json:"vipType"`
		} `json:"profile"`
	}
	if err := parse(code, body, &resp); err != nil {
		return nil, err
	}
	if resp.Profile == nil || resp.Profile.UserID == 0 {
		return nil, ErrNeedLogin
	}
	return &model.User{
		ID:       resp.Profile.UserID,
		Nickname: resp.Profile.Nickname,
		Avatar:   resp.Profile.AvatarURL,
		VIP:      resp.Profile.VipType != 0,
	}, nil
}

// searchType maps friendly names to the NetEase search type numbers.
func searchType(name string) (string, error) {
	switch strings.ToLower(name) {
	case "", "song", "songs":
		return "1", nil
	case "album", "albums":
		return "10", nil
	case "artist", "artists":
		return "100", nil
	case "playlist", "playlists":
		return "1000", nil
	}
	return "", fmt.Errorf("不支持的搜索类型 %q（可选 song/album/artist/playlist）", name)
}

// Search searches songs, albums, artists or playlists.
func (c *Client) Search(keyword, typ string, limit, offset int) (*model.SearchResult, error) {
	t, err := searchType(typ)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 20
	}
	svc := service.SearchService{
		S:      keyword,
		Type:   t,
		Limit:  strconv.Itoa(limit),
		Offset: strconv.Itoa(offset),
	}
	code, body := svc.Search()
	var resp struct {
		Result struct {
			Songs  []model.Song `json:"songs"`
			Albums []struct {
				ID     int64  `json:"id"`
				Name   string `json:"name"`
				PicURL string `json:"picUrl"`
				Size   int    `json:"size"`
				Artist struct {
					Name string `json:"name"`
				} `json:"artist"`
			} `json:"albums"`
			Artists   []model.Artist `json:"artists"`
			Playlists []struct {
				ID         int64  `json:"id"`
				Name       string `json:"name"`
				CoverImg   string `json:"coverImgUrl"`
				TrackCount int    `json:"trackCount"`
				Creator    struct {
					Nickname string `json:"nickname"`
				} `json:"creator"`
			} `json:"playlists"`
		} `json:"result"`
	}
	if err := parse(code, body, &resp); err != nil {
		return nil, err
	}
	res := &model.SearchResult{
		Songs:   resp.Result.Songs,
		Artists: resp.Result.Artists,
	}
	for _, a := range resp.Result.Albums {
		res.Albums = append(res.Albums, model.AlbumInfo{
			ID: a.ID, Name: a.Name, Cover: a.PicURL, Artist: a.Artist.Name,
		})
	}
	for _, p := range resp.Result.Playlists {
		res.Playlists = append(res.Playlists, model.Playlist{
			ID: p.ID, Name: p.Name, Cover: p.CoverImg,
			TrackCount: p.TrackCount, Creator: p.Creator.Nickname,
		})
	}
	return res, nil
}

// Ranks returns all official toplists.
func (c *Client) Ranks() ([]model.Rank, error) {
	svc := service.ToplistDetailService{}
	code, body := svc.ToplistDetail()
	var resp struct {
		List []model.Rank `json:"list"`
	}
	if err := parse(code, body, &resp); err != nil {
		return nil, err
	}
	return resp.List, nil
}

type privilegeInfo struct {
	ID int64 `json:"id"`
	St int   `json:"st"`
	Pl int   `json:"pl"`
	Cp int   `json:"cp"`
}

func applyPrivileges(songs []model.Song, privs []privilegeInfo) {
	if len(songs) == 0 || len(privs) == 0 {
		return
	}
	byID := make(map[int64]privilegeInfo, len(privs))
	for _, p := range privs {
		byID[p.ID] = p
	}
	for i := range songs {
		if p, ok := byID[songs[i].ID]; ok {
			songs[i].NoCopyright = p.St < 0 || (p.Pl == 0 && p.Cp == 0)
		}
	}
}

// PlaylistSongs returns all songs of a playlist (or toplist).
func (c *Client) PlaylistSongs(id int64) ([]model.Song, error) {
	svc := service.PlaylistTrackAllService{Id: strconv.FormatInt(id, 10)}
	code, body := svc.AllTracks()
	var resp struct {
		Songs    []model.Song `json:"songs"`
		Playlist struct {
			Tracks []model.Song `json:"tracks"`
		} `json:"playlist"`
		Privileges []privilegeInfo `json:"privileges"`
	}
	if err := parse(code, body, &resp); err != nil {
		return nil, err
	}
	songs := resp.Songs
	if len(songs) == 0 {
		songs = resp.Playlist.Tracks
	}
	applyPrivileges(songs, resp.Privileges)
	return songs, nil
}

// Playlist returns playlist metadata and its songs.
func (c *Client) Playlist(id int64) (*model.Playlist, []model.Song, error) {
	svc := service.PlaylistDetailService{Id: strconv.FormatInt(id, 10), S: "0"}
	code, body := svc.PlaylistDetail()
	var resp struct {
		Playlist struct {
			ID         int64  `json:"id"`
			Name       string `json:"name"`
			CoverImg   string `json:"coverImgUrl"`
			TrackCount int    `json:"trackCount"`
			Creator    struct {
				Nickname string `json:"nickname"`
			} `json:"creator"`
			Tracks []model.Song `json:"tracks"`
		} `json:"playlist"`
		Privileges []privilegeInfo `json:"privileges"`
	}
	if err := parse(code, body, &resp); err != nil {
		return nil, nil, err
	}
	p := &model.Playlist{
		ID: resp.Playlist.ID, Name: resp.Playlist.Name, Cover: resp.Playlist.CoverImg,
		TrackCount: resp.Playlist.TrackCount, Creator: resp.Playlist.Creator.Nickname,
	}
	songs := resp.Playlist.Tracks
	if len(songs) == 0 && p.TrackCount > 0 {
		var err error
		songs, err = c.PlaylistSongs(id)
		if err != nil {
			return nil, nil, err
		}
	} else {
		applyPrivileges(songs, resp.Privileges)
	}
	return p, songs, nil
}

// Album returns album metadata and its songs.
func (c *Client) Album(id int64) (*model.AlbumInfo, error) {
	svc := service.AlbumService{ID: strconv.FormatInt(id, 10)}
	code, body := svc.Album()
	var resp struct {
		Album struct {
			ID     int64  `json:"id"`
			Name   string `json:"name"`
			PicURL string `json:"picUrl"`
			Artist struct {
				Name string `json:"name"`
			} `json:"artist"`
		} `json:"album"`
		Songs []model.Song `json:"songs"`
	}
	if err := parse(code, body, &resp); err != nil {
		return nil, err
	}
	return &model.AlbumInfo{
		ID: resp.Album.ID, Name: resp.Album.Name, Cover: resp.Album.PicURL,
		Artist: resp.Album.Artist.Name, Songs: resp.Songs,
	}, nil
}

// SongDetail returns metadata for the given song IDs.
func (c *Client) SongDetail(ids []int64) ([]model.Song, error) {
	if len(ids) == 0 {
		return nil, errors.New("歌曲 ID 不能为空")
	}
	strs := make([]string, len(ids))
	for i, id := range ids {
		strs[i] = strconv.FormatInt(id, 10)
	}
	svc := service.SongDetailService{Ids: strings.Join(strs, ",")}
	code, body := svc.SongDetail()
	var resp struct {
		Songs      []model.Song    `json:"songs"`
		Privileges []privilegeInfo `json:"privileges"`
	}
	if err := parse(code, body, &resp); err != nil {
		return nil, err
	}
	applyPrivileges(resp.Songs, resp.Privileges)
	return resp.Songs, nil
}

// DailySongs returns the daily recommendation list.
func (c *Client) DailySongs() ([]model.Song, error) {
	svc := service.RecommendSongsService{}
	code, body := svc.RecommendSongs()
	var resp struct {
		Data struct {
			DailySongs []model.Song `json:"dailySongs"`
		} `json:"data"`
	}
	if err := parse(code, body, &resp); err != nil {
		return nil, err
	}
	return resp.Data.DailySongs, nil
}

// UserPlaylists returns playlists belonging to user uid, paginating up to 500 entries.
func (c *Client) UserPlaylists(uid int64) ([]model.Playlist, error) {
	const pageSize = 100
	const maxItems = 500
	var out []model.Playlist
	for offset := 0; offset < maxItems; offset += pageSize {
		svc := service.UserPlaylistService{
			Uid:    strconv.FormatInt(uid, 10),
			Limit:  strconv.Itoa(pageSize),
			Offset: strconv.Itoa(offset),
		}
		code, body := svc.UserPlaylist()
		var resp struct {
			More     bool `json:"more"`
			Playlist []struct {
				ID          int64  `json:"id"`
				Name        string `json:"name"`
				CoverImgUrl string `json:"coverImgUrl"`
				TrackCount  int    `json:"trackCount"`
				Creator     struct {
					UserID   int64  `json:"userId"`
					Nickname string `json:"nickname"`
				} `json:"creator"`
			} `json:"playlist"`
		}
		if err := parse(code, body, &resp); err != nil {
			return nil, err
		}
		for _, p := range resp.Playlist {
			out = append(out, model.Playlist{
				ID:         p.ID,
				Name:       p.Name,
				Cover:      p.CoverImgUrl,
				TrackCount: p.TrackCount,
				Creator:    p.Creator.Nickname,
				CreatorID:  p.Creator.UserID,
			})
		}
		if !resp.More || len(resp.Playlist) < pageSize {
			break
		}
	}
	return out, nil
}

// LikedIDs returns the set of song IDs liked by user uid.
func (c *Client) LikedIDs(uid int64) (map[int64]bool, error) {
	svc := service.LikeListService{
		UID: strconv.FormatInt(uid, 10),
	}
	code, body := svc.LikeList()
	var resp struct {
		IDs []int64 `json:"ids"`
	}
	if err := parse(code, body, &resp); err != nil {
		return nil, err
	}
	out := make(map[int64]bool, len(resp.IDs))
	for _, id := range resp.IDs {
		out[id] = true
	}
	return out, nil
}

// LikeSong marks a song as liked or unliked.
func (c *Client) LikeSong(id int64, like bool) error {
	svc := service.LikeService{
		ID: strconv.FormatInt(id, 10),
		L:  strconv.FormatBool(like),
	}
	code, body := svc.Like()
	return parse(code, body, nil)
}

// DeletePlaylist deletes a user playlist by ID.
func (c *Client) DeletePlaylist(id int64) error {
	svc := service.PlaylistDeleteService{
		ID: strconv.FormatInt(id, 10),
	}
	code, body := svc.PlaylistDelete()
	return parse(code, body, nil)
}

// DeletePlaylistTrack removes songs from a playlist.
func (c *Client) DeletePlaylistTrack(playlistID int64, songIDs []int64) error {
	sIDs := make([]string, len(songIDs))
	for i, id := range songIDs {
		sIDs[i] = strconv.FormatInt(id, 10)
	}
	svc := service.PlaylistTrackDeleteService{
		Id:      strconv.FormatInt(playlistID, 10),
		SongIds: sIDs,
	}
	code, body := svc.DeleteTracks()
	return parse(code, body, nil)
}

// PersonalFM returns recommendations from Personal FM.
func (c *Client) PersonalFM() ([]model.Song, error) {
	svc := service.PersonalFmService{}
	code, body := svc.PersonalFm()
	var resp struct {
		Data []model.Song `json:"data"`
	}
	if err := parse(code, body, &resp); err != nil {
		return nil, err
	}
	return resp.Data, nil
}

type SongURL struct {
	URL   string
	Level string
	Trial bool
}

// SongURL resolves a playable URL for a single track. NetEase's v1 endpoint
// automatically downgrades to the highest available level, so we only retry
// with "standard" if the server returned HTTP/code 200 with an empty URL.
func (c *Client) SongURL(id int64, quality string) (SongURL, error) {
	if !config.ValidQuality(quality) {
		quality = "exhigh"
	}
	urls, codes, err := c.songURLsRaw([]int64{id}, quality)
	if err != nil {
		return SongURL{}, err
	}
	if u, ok := urls[id]; ok {
		return u, nil
	}
	// Only fall back to standard if NetEase didn't explicitly reject the track
	// (e.g. code -110 copyright / 404 unavailable).
	if code := codes[id]; (code == 0 || code == 200) && quality != "standard" {
		if fbURLs, _, fbErr := c.songURLsRaw([]int64{id}, "standard"); fbErr == nil {
			if u, ok := fbURLs[id]; ok {
				return u, nil
			}
		}
	}
	if !c.cfg.HasLogin() {
		return SongURL{}, errors.New("无法获取播放地址：该歌曲可能需要 VIP，请先登录")
	}
	return SongURL{}, errors.New("无法获取播放地址：该歌曲可能因版权或 VIP 限制不可播放")
}

// SongURLs resolves playable URLs for a batch of song IDs in a single request.
func (c *Client) SongURLs(ids []int64, quality string) (map[int64]SongURL, error) {
	if len(ids) == 0 {
		return map[int64]SongURL{}, nil
	}
	if !config.ValidQuality(quality) {
		quality = "exhigh"
	}
	urls, _, err := c.songURLsRaw(ids, quality)
	return urls, err
}

func (c *Client) songURLsRaw(ids []int64, quality string) (map[int64]SongURL, map[int64]int, error) {
	strs := make([]string, len(ids))
	for i, id := range ids {
		strs[i] = strconv.FormatInt(id, 10)
	}
	// Passing the "os=pc" cookie is required by NetEase's v1 endpoint for
	// Black Vinyl VIP (fee == 1) tracks; without it, VIP songs fail with -110.
	data := map[string]string{
		"ids":        "[" + strings.Join(strs, ",") + "]",
		"level":      quality,
		"encodeType": "flac",
	}
	code, body, _ := util.CreateRequest("POST", "https://music.163.com/weapi/song/enhance/player/url/v1", data, &util.Options{
		Crypto:  "weapi",
		Cookies: []*http.Cookie{{Name: "os", Value: "pc"}},
	})
	var resp struct {
		Data []struct {
			ID            int64           `json:"id"`
			URL           string          `json:"url"`
			Level         string          `json:"level"`
			Code          int             `json:"code"`
			FreeTrialInfo json.RawMessage `json:"freeTrialInfo"`
		} `json:"data"`
	}
	if err := parse(code, body, &resp); err != nil {
		return nil, nil, err
	}
	urls := make(map[int64]SongURL, len(resp.Data))
	codes := make(map[int64]int, len(resp.Data))
	for _, item := range resp.Data {
		codes[item.ID] = item.Code
		if item.URL == "" {
			continue
		}
		trial := len(item.FreeTrialInfo) > 0 && string(item.FreeTrialInfo) != "null"
		lvl := item.Level
		if lvl == "" {
			lvl = quality
		}
		urls[item.ID] = SongURL{URL: item.URL, Level: lvl, Trial: trial}
	}
	return urls, codes, nil
}

// Lyrics returns the original and translated lyrics of a song.
func (c *Client) Lyrics(id int64) (*model.Lyrics, error) {
	svc := service.LyricService{ID: strconv.FormatInt(id, 10)}
	code, body := svc.Lyric()
	var resp struct {
		LRC struct {
			Lyric string `json:"lyric"`
		} `json:"lrc"`
		TLRC struct {
			Lyric string `json:"lyric"`
		} `json:"tlyric"`
	}
	if err := parse(code, body, &resp); err != nil {
		return nil, err
	}
	return &model.Lyrics{Original: resp.LRC.Lyric, Translated: resp.TLRC.Lyric}, nil
}

// QRLogin is a pending QR-code login session.
type QRLogin struct {
	URL string
	svc *service.LoginQRService
}

// NewQRLogin creates a QR login session and returns the URL to encode.
func (c *Client) NewQRLogin() (*QRLogin, error) {
	svc := &service.LoginQRService{}
	code, body, qrURL, err := svc.GetKey()
	if err != nil {
		return nil, err
	}
	if err := parse(code, body, nil); err != nil {
		return nil, err
	}
	if qrURL == "" {
		return nil, errors.New("无法生成登录二维码")
	}
	return &QRLogin{URL: qrURL, svc: svc}, nil
}

// Check polls the QR login status. Codes: 800 expired, 801 waiting,
// 802 scanned but not confirmed, 803 success.
func (q *QRLogin) Check() (int, error) {
	code, body, err := q.svc.CheckQR()
	if err != nil {
		return 0, err
	}
	if int(code) != http.StatusOK && int(code) != 800 && int(code) != 801 && int(code) != 802 && int(code) != 803 {
		return 0, fmt.Errorf("网易云登录接口 HTTP %v", code)
	}
	var resp struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return 0, err
	}
	return resp.Code, nil
}
