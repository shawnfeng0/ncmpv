package api

import (
	"encoding/base64"
	"encoding/hex"
	"testing"

	"github.com/shawnfeng0/ncmpv/internal/model"
)

func TestEncryptWeapiFormat(t *testing.T) {
	params, encSecKey, err := encryptWeapi(map[string]any{"uid": 12345, "limit": 50})
	if err != nil {
		t.Fatalf("encryptWeapi: %v", err)
	}
	if _, err := base64.StdEncoding.DecodeString(params); err != nil {
		t.Fatalf("params is not valid base64: %v", err)
	}
	if len(encSecKey) != 256 {
		t.Fatalf("encSecKey len = %d, want 256", len(encSecKey))
	}
	if _, err := hex.DecodeString(encSecKey); err != nil {
		t.Fatalf("encSecKey is not valid hex: %v", err)
	}
}

func TestParseCookieString(t *testing.T) {
	got := parseCookieString("MUSIC_U=abc123; __csrf=xyz789; empty=; malformed")
	if got["MUSIC_U"] != "abc123" || got["__csrf"] != "xyz789" || len(got) != 2 {
		t.Fatalf("unexpected parsed cookies: %#v", got)
	}
}

func TestFormatJSONIDs(t *testing.T) {
	if got := formatJSONIDs([]int64{1, 22, 333}); got != "[1,22,333]" {
		t.Fatalf("formatJSONIDs = %q, want [1,22,333]", got)
	}
}

func TestApplyPrivileges(t *testing.T) {
	songs := []model.Song{
		{ID: 1, Name: "playable"},
		{ID: 2, Name: "deleted"},
		{ID: 3, Name: "zero_priv"},
	}
	applyPrivileges(songs, []privilegeInfo{
		{ID: 1, St: 0, Pl: 320000, Cp: 1},
		{ID: 2, St: -200, Pl: 0, Cp: 0},
		{ID: 3, St: 0, Pl: 0, Cp: 0},
	})
	if songs[0].NoCopyright {
		t.Fatal("song 1 should be playable")
	}
	if !songs[1].NoCopyright {
		t.Fatal("song 2 (st=-200) should be NoCopyright")
	}
	if !songs[2].NoCopyright {
		t.Fatal("song 3 (pl=0, cp=0) should be NoCopyright")
	}
}

func TestParseErrors(t *testing.T) {
	if err := parse(200, []byte(`{"code":301}`), nil); err != ErrNeedLogin {
		t.Fatalf("code 301 err = %v, want ErrNeedLogin", err)
	}
	if err := parse(500, []byte(`{}`), nil); err == nil {
		t.Fatal("expected HTTP 500 error")
	}
	var out struct {
		OK bool `json:"ok"`
	}
	if err := parse(200, []byte(`{"code":200,"ok":true}`), &out); err != nil || !out.OK {
		t.Fatalf("parse 200: err=%v out=%+v", err, out)
	}
}
