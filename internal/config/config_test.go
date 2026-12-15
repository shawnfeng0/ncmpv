package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadSaveAndSetGet(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("NCMPV_CONFIG_DIR", dir)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load default: %v", err)
	}
	if cfg.Quality != "exhigh" || cfg.Volume != 80 || cfg.MPVPath != "mpv" || cfg.HasLogin() {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}

	if err := cfg.Set("quality", "lossless"); err != nil {
		t.Fatalf("Set quality: %v", err)
	}
	if err := cfg.Set("volume", "65"); err != nil {
		t.Fatalf("Set volume: %v", err)
	}
	if err := cfg.Set("quality", "bogus"); err == nil {
		t.Fatal("expected error for invalid quality")
	}
	if err := cfg.Set("volume", "150"); err == nil {
		t.Fatal("expected error for out-of-range volume")
	}

	cfg.Cookies["MUSIC_U"] = "test-cookie"
	if err := cfg.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	info, err := os.Stat(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("stat config.json: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("config.json perm = %o, want 0600", perm)
	}

	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load saved: %v", err)
	}
	if loaded.Quality != "lossless" || loaded.Volume != 65 || !loaded.HasLogin() {
		t.Fatalf("unexpected loaded config: %+v", loaded)
	}

	loaded.ClearCookies()
	if loaded.HasLogin() {
		t.Fatal("expected HasLogin false after ClearCookies")
	}
}
