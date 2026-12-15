package api

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
)

const (
	weapiPresetKey = "0CoJUm6Qyw8W8jud"
	weapiIV        = "0102030405060708"
	weapiModulus   = "00e0b509f6259df8642dbc35662901477df22677ec152b5ff68ace615bb7b725152b3ab17a876aea8a5aa76d2e417629ec4ee341f56135fccf695280104e0312ecbda92557c93870114af6c9d05c4f7f0c3685b7a46bee255932575cce10b424d813cfe4875d3e82047b97ddef52741d546b8e289dc6935b3ece0462db0a22b8e7"
	weapiExponent  = 0x010001
	weapiCharset   = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	defaultUA      = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"
)

var (
	rsaModulus  = mustParseHexBigInt(weapiModulus)
	rsaExponent = big.NewInt(weapiExponent)
)

func mustParseHexBigInt(s string) *big.Int {
	v, ok := new(big.Int).SetString(s, 16)
	if !ok {
		panic("invalid hex modulus")
	}
	return v
}

// encryptWeapi encodes a payload map using NetEase's two-layer AES-128-CBC +
// raw RSA weapi scheme and returns the form fields (params, encSecKey).
func encryptWeapi(payload map[string]any) (params, encSecKey string, err error) {
	plain, err := json.Marshal(payload)
	if err != nil {
		return "", "", err
	}
	secretKey, err := randomSecretKey(16)
	if err != nil {
		return "", "", err
	}
	first, err := aesCBCEncrypt(plain, []byte(weapiPresetKey), []byte(weapiIV))
	if err != nil {
		return "", "", err
	}
	firstB64 := base64.StdEncoding.EncodeToString(first)
	second, err := aesCBCEncrypt([]byte(firstB64), secretKey, []byte(weapiIV))
	if err != nil {
		return "", "", err
	}
	params = base64.StdEncoding.EncodeToString(second)
	encSecKey = rsaEncryptReversed(secretKey)
	return params, encSecKey, nil
}

func randomSecretKey(n int) ([]byte, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	out := make([]byte, n)
	for i, b := range buf {
		out[i] = weapiCharset[int(b)%len(weapiCharset)]
	}
	return out, nil
}

func aesCBCEncrypt(plain, key, iv []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	padLen := aes.BlockSize - (len(plain) % aes.BlockSize)
	padded := make([]byte, len(plain)+padLen)
	copy(padded, plain)
	for i := len(plain); i < len(padded); i++ {
		padded[i] = byte(padLen)
	}
	dst := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(dst, padded)
	return dst, nil
}

func rsaEncryptReversed(secretKey []byte) string {
	rev := make([]byte, len(secretKey))
	for i := range secretKey {
		rev[i] = secretKey[len(secretKey)-1-i]
	}
	m := new(big.Int).SetBytes(rev)
	c := new(big.Int).Exp(m, rsaExponent, rsaModulus)
	h := hex.EncodeToString(c.Bytes())
	if len(h) < 256 {
		h = strings.Repeat("0", 256-len(h)) + h
	}
	return h
}

func (c *Client) postWeapi(path string, payload map[string]any) (int, []byte, error) {
	if payload == nil {
		payload = map[string]any{}
	}
	csrf := c.cookieValue("__csrf")
	if csrf != "" {
		payload["csrf_token"] = csrf
	}

	params, encSecKey, err := encryptWeapi(payload)
	if err != nil {
		return 0, nil, err
	}

	endpoint := musicHost + path
	if csrf != "" {
		endpoint += "?csrf_token=" + url.QueryEscape(csrf)
	}
	form := url.Values{
		"params":    {params},
		"encSecKey": {encSecKey},
	}

	req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", musicHost+"/")
	req.Header.Set("User-Agent", defaultUA)

	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, body, nil
}

func (c *Client) cookieValue(name string) string {
	target, _ := url.Parse(musicHost)
	for _, ck := range c.jar.Cookies(target) {
		if ck.Name == name {
			return ck.Value
		}
	}
	return ""
}

// parseCookieString parses a raw semicolon-separated Cookie header string.
func parseCookieString(raw string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k != "" && v != "" {
			out[k] = v
		}
	}
	return out
}

func formatJSONIDs(ids []int64) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, id := range ids {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%d", id)
	}
	b.WriteByte(']')
	return b.String()
}
