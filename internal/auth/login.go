// Package auth handles interactive QR-code and cookie login for ncmpv.
package auth

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/mdp/qrterminal/v3"

	"github.com/shawnfeng0/ncmpv/internal/api"
	"github.com/shawnfeng0/ncmpv/internal/config"
)

// Login runs the QR-code or cookie login flow and saves cookies to cfg.
func Login(cfg *config.Config, args []string) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cookie := fs.String("cookie", "", `直接导入 MUSIC_U cookie；传 "-" 从标准输入读取`)
	force := fs.Bool("force", false, "即使已登录也重新扫码")
	if err := fs.Parse(args); err != nil {
		return err
	}

	ac, err := api.New(cfg)
	if err != nil {
		return err
	}

	if *cookie != "" {
		return importCookie(cfg, ac, *cookie)
	}

	if !*force && cfg.HasLogin() {
		if user, err := ac.Account(); err == nil {
			fmt.Printf("当前已登录：%s（UID %d），使用 --force 重新扫码\n", user.Nickname, user.ID)
			return nil
		}
	}

	return loginQR(ac)
}

// Logout clears all saved login cookies.
func Logout(cfg *config.Config) error {
	cfg.ClearCookies()
	if err := cfg.Save(); err != nil {
		return err
	}
	fmt.Println("已退出登录")
	return nil
}

func importCookie(cfg *config.Config, ac *api.Client, raw string) error {
	if raw == "-" {
		data, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		if err != nil {
			return fmt.Errorf("读取标准输入失败: %w", err)
		}
		raw = strings.TrimSpace(string(data))
		if raw == "" {
			return errors.New("标准输入中没有 cookie")
		}
	}
	old := make(map[string]string, len(cfg.Cookies))
	for k, v := range cfg.Cookies {
		old[k] = v
	}
	if err := ac.ImportCookieString(raw); err != nil {
		return err
	}
	user, err := ac.Account()
	if err != nil {
		cfg.Cookies = old
		_ = cfg.Save()
		return fmt.Errorf("cookie 校验失败: %w", err)
	}
	fmt.Printf("登录成功：%s（UID %d）\n", user.Nickname, user.ID)
	return nil
}

func loginQR(ac *api.Client) error {
	qr, err := ac.NewQRLogin()
	if err != nil {
		return err
	}
	fmt.Println("请使用网易云音乐 App 扫描下方二维码登录（按 Ctrl+C 取消）：")
	fmt.Println()
	qrterminal.GenerateHalfBlock(qr.URL, qrterminal.L, os.Stdout)
	fmt.Println()
	fmt.Printf("如果二维码显示异常，可直接打开链接：%s\n", qr.URL)
	fmt.Println("等待扫码…")

	scanned := false
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		time.Sleep(2 * time.Second)
		code, err := qr.Check()
		if err != nil {
			continue
		}
		switch code {
		case 800:
			return errors.New("二维码已过期，请重试")
		case 801:
			// waiting for scan
		case 802:
			if !scanned {
				scanned = true
				fmt.Println("已扫码，请在手机上点击确认登录…")
			}
		case 803:
			if err := ac.SaveCookies(); err != nil {
				return fmt.Errorf("保存 cookie 失败: %w", err)
			}
			if user, err := ac.Account(); err == nil {
				fmt.Printf("登录成功：%s（UID %d）\n", user.Nickname, user.ID)
			} else {
				fmt.Println("登录成功")
			}
			return nil
		}
	}
	return errors.New("登录超时，请重试")
}
