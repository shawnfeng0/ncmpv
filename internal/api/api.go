// Package api implements a native Go client for the NetEase Cloud Music weapi.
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
	"time"

	"github.com/shawnfeng0/ncmpv/internal/config"
	"github.com/shawnfeng0/ncmpv/internal/model"
)

const musicHost = "https://music.163.com"

// ErrNeedLogin is returned when the API requires a valid login cookie.
var ErrNeedLogin = errors.New("需要登录：请按 L 扫码登录或运行 ncmpv login")

// Client talks to the NetEase weapi using an isolated HTTP client and cookie jar.
type Client struct {
	cfg  *config.Config
	jar  http.CookieJar
	http *http.Client
}

// New creates a client initialized with cookies from cfg.
func New(cfg *config.Config) (*Client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	target, _ := url.Parse(musicHost)
	cookies := []*http.Cookie{
		// os=pc ensures NetEase's v1 stream URL endpoint honors VIP privileges.
		{Name: "os", Value: "pc", Path: "/"},
		{Name: "appver", Value: "3.0.18.203152", Path: "/"},
	}
	for name, value := range cfg.Cookies {
		if value == "" {
			continue
		}
		cookies = append(cookies, &http.Cookie{
			Name:  name,
			Value: value,
			Path:  "/",
		})
	}
	jar.SetCookies(target, cookies)
	return &Client{
		cfg: cfg,
		jar: jar,
		http: &http.Client{
			Jar:     jar,
			Timeout: 20 * time.Second,
		},
	}, nil
}

// SaveCookies persists all cookies currently held by the jar.
func (c *Client) SaveCookies() error {
	target, _ := url.Parse(musicHost)
	cookies := map[string]string{}
	for _, ck := range c.jar.Cookies(target) {
		if ck.Value == "" || ck.Name == "os" || ck.Name == "appver" {
			continue
		}
		cookies[ck.Name] = ck.Value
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
	cookies := parseCookieString(raw)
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
	return c.SaveCookies()
}

// parse validates the HTTP status and the "code" field of a response body.
func parse(code int, body []byte, out any) error {
	if code != http.StatusOK {
		return fmt.Errorf("网易云接口 HTTP %d", code)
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
	code, body, err := c.postWeapi("/weapi/nuser/account/get", nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Account *struct {
			VipType int `json:"vipType"`
		} `json:"account"`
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
	vip := resp.Profile.VipType != 0
	if resp.Account != nil && resp.Account.VipType != 0 {
		vip = true
	}
	return &model.User{
		ID:       resp.Profile.UserID,
		Nickname: resp.Profile.Nickname,
		Avatar:   resp.Profile.AvatarURL,
		VIP:      vip,
	}, nil
}

func searchType(name string) (int, error) {
	switch strings.ToLower(name) {
	case "", "song", "songs":
		return 1, nil
	case "album", "albums":
		return 10, nil
	case "artist", "artists":
		return 100, nil
	case "playlist", "playlists":
		return 1000, nil
	}
	return 0, fmt.Errorf("不支持的搜索类型 %q（可选 song/album/artist/playlist）", name)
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
	code, body, err := c.postWeapi("/weapi/cloudsearch/get/web", map[string]any{
		"s":      keyword,
		"type":   t,
		"limit":  limit,
		"offset": offset,
		"total":  true,
	})
	if err != nil {
		return nil, err
	}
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
	code, body, err := c.postWeapi("/weapi/toplist/detail", nil)
	if err != nil {
		return nil, err
	}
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

// PlaylistSongs returns all songs of a playlist (or toplist), fetching full
// track details when a playlist exceeds the initial detail response size.
func (c *Client) PlaylistSongs(id int64) ([]model.Song, error) {
	_, songs, err := c.Playlist(id)
	return songs, err
}

// Playlist returns playlist metadata and all of its songs.
func (c *Client) Playlist(id int64) (*model.Playlist, []model.Song, error) {
	code, body, err := c.postWeapi("/weapi/v6/playlist/detail", map[string]any{
		"id": id,
		"n":  100000,
		"s":  0,
	})
	if err != nil {
		return nil, nil, err
	}
	var resp struct {
		Playlist struct {
			ID         int64  `json:"id"`
			Name       string `json:"name"`
			CoverImg   string `json:"coverImgUrl"`
			TrackCount int    `json:"trackCount"`
			Creator    struct {
				UserID   int64  `json:"userId"`
				Nickname string `json:"nickname"`
			} `json:"creator"`
			Tracks   []model.Song `json:"tracks"`
			TrackIDs []struct {
				ID int64 `json:"id"`
			} `json:"trackIds"`
		} `json:"playlist"`
		Privileges []privilegeInfo `json:"privileges"`
	}
	if err := parse(code, body, &resp); err != nil {
		return nil, nil, err
	}
	p := &model.Playlist{
		ID:         resp.Playlist.ID,
		Name:       resp.Playlist.Name,
		Cover:      resp.Playlist.CoverImg,
		TrackCount: resp.Playlist.TrackCount,
		Creator:    resp.Playlist.Creator.Nickname,
		CreatorID:  resp.Playlist.Creator.UserID,
	}
	songs := resp.Playlist.Tracks
	applyPrivileges(songs, resp.Privileges)

	// NetEase caps inline tracks at 1000; fetch any remaining trackIds in batches.
	if len(resp.Playlist.TrackIDs) > len(songs) {
		have := make(map[int64]bool, len(songs))
		for _, s := range songs {
			have[s.ID] = true
		}
		var missing []int64
		for _, tid := range resp.Playlist.TrackIDs {
			if !have[tid.ID] {
				missing = append(missing, tid.ID)
			}
		}
		const chunkSize = 500
		for i := 0; i < len(missing); i += chunkSize {
			end := i + chunkSize
			if end > len(missing) {
				end = len(missing)
			}
			extra, err := c.SongDetail(missing[i:end])
			if err != nil {
				break
			}
			songs = append(songs, extra...)
		}
	}
	return p, songs, nil
}

// Album returns album metadata and its songs.
func (c *Client) Album(id int64) (*model.AlbumInfo, error) {
	code, body, err := c.postWeapi(fmt.Sprintf("/weapi/v1/album/%d", id), nil)
	if err != nil {
		return nil, err
	}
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
	type idObj struct {
		ID int64 `json:"id"`
	}
	objs := make([]idObj, len(ids))
	for i, id := range ids {
		objs[i] = idObj{ID: id}
	}
	cJSON, err := json.Marshal(objs)
	if err != nil {
		return nil, err
	}
	code, body, err := c.postWeapi("/weapi/v3/song/detail", map[string]any{
		"c": string(cJSON),
	})
	if err != nil {
		return nil, err
	}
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
	code, body, err := c.postWeapi("/weapi/v3/discovery/recommend/songs", nil)
	if err != nil {
		return nil, err
	}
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
		code, body, err := c.postWeapi("/weapi/user/playlist", map[string]any{
			"uid":          uid,
			"limit":        pageSize,
			"offset":       offset,
			"includeVideo": true,
		})
		if err != nil {
			return nil, err
		}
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
	code, body, err := c.postWeapi("/weapi/song/like/get", map[string]any{
		"uid": uid,
	})
	if err != nil {
		return nil, err
	}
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
	code, body, err := c.postWeapi("/weapi/radio/like", map[string]any{
		"trackId": id,
		"alg":     "itembased",
		"time":    3,
		"like":    like,
	})
	if err != nil {
		return err
	}
	return parse(code, body, nil)
}

// DeletePlaylist deletes a user playlist by ID.
func (c *Client) DeletePlaylist(id int64) error {
	code, body, err := c.postWeapi("/weapi/playlist/remove", map[string]any{
		"ids": fmt.Sprintf("[%d]", id),
	})
	if err != nil {
		return err
	}
	return parse(code, body, nil)
}

// DeletePlaylistTrack removes songs from a playlist.
func (c *Client) DeletePlaylistTrack(playlistID int64, songIDs []int64) error {
	code, body, err := c.postWeapi("/weapi/playlist/manipulate/tracks", map[string]any{
		"op":       "del",
		"pid":      playlistID,
		"trackIds": formatJSONIDs(songIDs),
		"imme":     "true",
	})
	if err != nil {
		return err
	}
	return parse(code, body, nil)
}

// PersonalFM returns recommendations from Personal FM.
func (c *Client) PersonalFM() ([]model.Song, error) {
	code, body, err := c.postWeapi("/weapi/v1/radio/get", nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data []model.Song `json:"data"`
	}
	if err := parse(code, body, &resp); err != nil {
		return nil, err
	}
	return resp.Data, nil
}

// SongURL is a playable stream URL.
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
	code, body, err := c.postWeapi("/weapi/song/enhance/player/url/v1", map[string]any{
		"ids":        formatJSONIDs(ids),
		"level":      quality,
		"encodeType": "flac",
	})
	if err != nil {
		return nil, nil, err
	}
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
	code, body, err := c.postWeapi("/weapi/song/lyric", map[string]any{
		"id": strconv.FormatInt(id, 10),
		"lv": -1,
		"tv": -1,
		"kv": -1,
	})
	if err != nil {
		return nil, err
	}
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
	key string
	ac  *Client
}

// NewQRLogin creates a QR login session and returns the URL to encode.
func (c *Client) NewQRLogin() (*QRLogin, error) {
	code, body, err := c.postWeapi("/weapi/login/qrcode/unikey", map[string]any{
		"type": 1,
	})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Unikey string `json:"unikey"`
	}
	if err := parse(code, body, &resp); err != nil {
		return nil, err
	}
	if resp.Unikey == "" {
		return nil, errors.New("无法生成登录二维码")
	}
	return &QRLogin{
		URL: "https://music.163.com/login?codekey=" + url.QueryEscape(resp.Unikey),
		key: resp.Unikey,
		ac:  c,
	}, nil
}

// Check polls the QR login status. Codes: 800 expired, 801 waiting,
// 802 scanned but not confirmed, 803 success.
func (q *QRLogin) Check() (int, error) {
	code, body, err := q.ac.postWeapi("/weapi/login/qrcode/client/login", map[string]any{
		"type": 1,
		"key":  q.key,
	})
	if err != nil {
		return 0, err
	}
	if code != http.StatusOK && code != 800 && code != 801 && code != 802 && code != 803 {
		return 0, fmt.Errorf("网易云登录接口 HTTP %d", code)
	}
	var resp struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return 0, err
	}
	return resp.Code, nil
}
