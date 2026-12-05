package services

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 图片代理不再让 WebView2 重复缓存：所有 /image 响应必须是 no-store。
func TestImageProxyResponseIsNoStore(t *testing.T) {
	s := NewImageProxyService()
	s.token = "test-token"

	req := httptest.NewRequest(http.MethodHead,
		"/image?t=test-token&url=https%3A%2F%2Fi0.hdslb.com%2Ftest.jpg", nil)
	rec := httptest.NewRecorder()
	s.handleImage(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("HEAD status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
}

// 预算清理按访问时间淘汰最旧文件，并同步删除 .type 边车文件。
func TestImageCachePruneToBudget(t *testing.T) {
	dir := t.TempDir()
	s := &ImageProxyService{cacheDir: dir}

	now := time.Now()
	for i := 0; i < 5; i++ {
		name := filepath.Join(dir, string(rune('a'+i))+".img")
		if err := os.WriteFile(name, make([]byte, 100), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name+".type", []byte("image/jpeg"), 0o644); err != nil {
			t.Fatal(err)
		}
		// i 越大越新；最旧的先被淘汰
		mod := now.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(name, mod, mod); err != nil {
			t.Fatal(err)
		}
	}

	s.pruneCacheWithBudget(250)

	imgs, err := filepath.Glob(filepath.Join(dir, "*.img"))
	if err != nil {
		t.Fatal(err)
	}
	types, err := filepath.Glob(filepath.Join(dir, "*.type"))
	if err != nil {
		t.Fatal(err)
	}
	if len(imgs) != 2 || len(types) != 2 {
		t.Fatalf("after prune: %d img / %d type, want 2 / 2", len(imgs), len(types))
	}
	for _, name := range imgs {
		if filepath.Base(name) != "d.img" && filepath.Base(name) != "e.img" {
			t.Fatalf("pruned wrong file: %s", name)
		}
	}
}

// 超过 7 天未访问的缓存应直接删除，即使预算还没超。
func TestImageCachePruneExpired(t *testing.T) {
	dir := t.TempDir()
	s := &ImageProxyService{cacheDir: dir}
	name := filepath.Join(dir, "old.img")
	if err := os.WriteFile(name, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name+".type", []byte("image/jpeg"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(name, old, old); err != nil {
		t.Fatal(err)
	}

	s.pruneCacheWithBudget(1 << 30)

	if _, err := os.Stat(name); !os.IsNotExist(err) {
		t.Fatalf("expired img still present, stat err = %v", err)
	}
	if _, err := os.Stat(name + ".type"); !os.IsNotExist(err) {
		t.Fatalf("expired type still present, stat err = %v", err)
	}
}
