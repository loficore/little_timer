package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/image/bmp"

	"little-timer/internal/domain"
	"little-timer/internal/http/app"
	"little-timer/internal/settings"
	"little-timer/internal/storage"
)

func newWallpaperTestApp(t *testing.T) (*app.App, string) {
	t.Helper()
	tmpDir := t.TempDir()
	dbPath := tmpDir + "/test.db"
	wallpaperDir := tmpDir + "/wallpapers"

	sqlite := storage.NewSqliteManager().Init(dbPath)
	if err := sqlite.Open(); err != nil {
		t.Fatalf("sqlite open: %v", err)
	}
	t.Cleanup(func() { _ = sqlite.Close() })

	if err := sqlite.Migrate(); err != nil {
		t.Fatalf("sqlite migrate: %v", err)
	}

	sm, err := settings.NewFromSqliteManager(sqlite, dbPath)
	if err != nil {
		t.Fatalf("settings: %v", err)
	}

	if err := os.MkdirAll(wallpaperDir, 0o700); err != nil {
		t.Fatalf("mkdir wallpapers: %v", err)
	}

	a := app.NewApp(
		domain.NewClockManager(domain.NewDefaultClockTaskConfig()),
		sm,
		sqlite,
		nil,
		dbPath,
	)
	return a, wallpaperDir
}

func createTestWallpaper(t *testing.T, dir, name string, content []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("write wallpaper: %v", err)
	}
	return name
}

// createTestPNG 生成给定尺寸（像素）的合法 PNG 并返回字节。
func createTestPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode test PNG: %v", err)
	}
	return buf.Bytes()
}

// createTestJPEG 生成给定尺寸的合法 JPEG 并返回字节。
func createTestJPEG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("encode test JPEG: %v", err)
	}
	return buf.Bytes()
}

// testWebpBytes 是取自 golang.org/x/image/testdata 的合法无损 webp。
var testWebpBytes = []byte{
	0x52, 0x49, 0x46, 0x46, 0xb2, 0x01, 0x00, 0x00, 0x57, 0x45, 0x42, 0x50, 0x56, 0x50, 0x38, 0x4c,
	0xa5, 0x01, 0x00, 0x00, 0x2f, 0x4a, 0xc0, 0x18, 0x00, 0x0f, 0x30, 0xff, 0xf3, 0x3f, 0xff, 0xf3,
	0x1f, 0x78, 0x90, 0x24, 0x6d, 0x7b, 0xda, 0x48, 0x6e, 0xe6, 0xf1, 0x0d, 0xc6, 0x7d, 0x84, 0x81,
	0x25, 0xe9, 0x30, 0x43, 0x3b, 0x66, 0xfc, 0x87, 0x19, 0x96, 0x0c, 0x27, 0x99, 0x62, 0x26, 0x9f,
	0x60, 0x4a, 0xed, 0xa1, 0x66, 0x06, 0xd9, 0xd5, 0x8a, 0xbe, 0xaa, 0xff, 0xff, 0x15, 0x3a, 0x41,
	0x44, 0xff, 0x19, 0xb8, 0x6d, 0xa4, 0xc8, 0xbb, 0xc7, 0x38, 0xf0, 0x0a, 0xc4, 0xa3, 0xaf, 0x81,
	0xdf, 0x31, 0x4a, 0x62, 0x59, 0xf7, 0xa6, 0xa0, 0xa5, 0x48, 0x22, 0x97, 0xd1, 0xb7, 0xa0, 0x15,
	0x30, 0x17, 0x14, 0xe2, 0xd7, 0x1d, 0x2c, 0x85, 0xf1, 0xc0, 0x8d, 0x71, 0x91, 0x06, 0xe0, 0xec,
	0xb0, 0xb8, 0x0e, 0x0a, 0x55, 0x57, 0xc9, 0x0a, 0x20, 0x2b, 0x53, 0xb1, 0x80, 0x80, 0x92, 0x3c,
	0xfa, 0x52, 0x4f, 0xfc, 0xe2, 0x8c, 0x4f, 0xf7, 0xc1, 0x02, 0x37, 0xaf, 0x83, 0x57, 0x18, 0x07,
	0xb6, 0x15, 0x90, 0x5b, 0x96, 0x81, 0xad, 0xa5, 0xc8, 0xf8, 0xb9, 0x23, 0x41, 0xc5, 0xcb, 0x96,
	0x13, 0xa5, 0x62, 0x07, 0x83, 0x44, 0x59, 0xa6, 0x49, 0xe2, 0x45, 0x55, 0xbd, 0xa1, 0xd1, 0xc0,
	0x28, 0xec, 0x28, 0xb1, 0x6b, 0x8e, 0x19, 0xdc, 0x48, 0xca, 0x7d, 0x8e, 0xbd, 0xa0, 0x83, 0xbe,
	0x18, 0x3f, 0xc1, 0xee, 0x93, 0xc1, 0xa7, 0x4f, 0x04, 0xf6, 0xea, 0x05, 0x5e, 0x7c, 0x32, 0xc2,
	0xe6, 0x30, 0x9f, 0x32, 0x66, 0x73, 0x96, 0x93, 0xc4, 0x91, 0xcf, 0x83, 0x7e, 0x42, 0x8c, 0x8f,
	0x2f, 0xe3, 0x27, 0x6a, 0x6c, 0xcc, 0xbd, 0xc1, 0x35, 0xac, 0x73, 0x44, 0xaf, 0xdd, 0x45, 0xf4,
	0x62, 0x99, 0x3d, 0x55, 0x1c, 0x4b, 0xdc, 0x3b, 0x3e, 0x18, 0x47, 0xdf, 0xab, 0x2e, 0x07, 0xda,
	0x8f, 0x79, 0x86, 0xff, 0xa0, 0xb9, 0x3a, 0x72, 0xe4, 0xe2, 0x27, 0x4c, 0x0e, 0x2b, 0x79, 0xb9,
	0x87, 0x57, 0x0a, 0x8d, 0x6e, 0x84, 0x55, 0x90, 0x98, 0x30, 0xae, 0xdd, 0xc5, 0xc2, 0x82, 0x05,
	0xd8, 0x0f, 0xf4, 0x79, 0x0a, 0xaf, 0xd8, 0x24, 0x00, 0xed, 0x8f, 0xf0, 0x62, 0x99, 0x19, 0x65,
	0x5d, 0x20, 0x06, 0xad, 0x41, 0xaf, 0xb5, 0x20, 0x3a, 0x6d, 0xea, 0xac, 0xa8, 0xad, 0x5c, 0x1d,
	0xcb, 0x4d, 0x71, 0x75, 0x6f, 0x09, 0x91, 0xf9, 0x3a, 0xc6, 0x31, 0x17, 0x99, 0x54, 0x10, 0xf8,
	0x74, 0x1d, 0x16, 0xbe, 0x8e, 0x2a, 0x12, 0x0d, 0xdf, 0x87, 0x57, 0x5a, 0xad, 0x3e, 0xd2, 0xaa,
	0xfa, 0x10, 0x94, 0x82, 0x79, 0xe5, 0x4b, 0x1f, 0xdf, 0xa0, 0xbc, 0x64, 0xcb, 0xca, 0xa3, 0x3a,
	0xe4, 0xf4, 0x38, 0xe2, 0x28, 0x73, 0x95, 0x35, 0xf1, 0x40, 0xa8, 0xca, 0x6c, 0x0b, 0xec, 0x85,
	0x78, 0x22, 0xaf, 0xb2, 0xe2, 0x97, 0xdc, 0x38, 0x2f, 0x66, 0xef, 0x33, 0x27, 0x26, 0x8d, 0x07,
	0x2a, 0x5d, 0xa3, 0x02, 0x3b, 0xa0, 0x65, 0x63, 0x6f, 0x22, 0xf8, 0x53, 0x8b, 0xcd, 0xb7, 0xc8,
	0xd6, 0xf1, 0x2a, 0xc4, 0x08, 0x68, 0xb6, 0x87, 0x00, 0x00,
}

// uuidFilenameRe 匹配 UUID 文件名：32 位小写 hex + 点 + 扩展名。
var uuidFilenameRe = regexp.MustCompile(`^[0-9a-f]{32}\.(jpg|png|gif|svg|bmp)$`)

func TestHandleWallpaperUpload(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)

	// 生成真 PNG，让 decode 流水线能工作。
	pngData := createTestPNG(t, 100, 100)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)

	part, err := writer.CreateFormFile("file", "test.png")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	_, err = part.Write(pngData)
	if err != nil {
		t.Fatalf("write file content: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodPost, "/api/wallpapers", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	c.Request = req
	c.Set("app", a)

	WallpaperUpload(c)

	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", w.Code, w.Body.String())
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}
	if got["filename"] == nil {
		t.Errorf("missing filename in response")
	}
	filename := got["filename"].(string)
	if !uuidFilenameRe.MatchString(filename) {
		t.Errorf("filename %q does not match UUID pattern %s", filename, uuidFilenameRe.String())
	}
	if !strings.HasSuffix(filename, ".png") {
		t.Errorf("expected .png extension, got %q", filename)
	}

	entries, _ := os.ReadDir(wallpaperDir)
	if len(entries) == 0 {
		t.Errorf("no wallpaper files created in %s", wallpaperDir)
	}
}

func TestHandleWallpaperUpload_MissingFile(t *testing.T) {
	a, _ := newWallpaperTestApp(t)
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/wallpapers", strings.NewReader(""))
	c.Set("app", a)

	WallpaperUpload(c)

	if w.Code != http.StatusBadRequest {
		t.Errorf("code = %d, want 400", w.Code)
	}
}

// TestHandleWallpaperUpload_InvalidImage 验证非图片数据
// （如伪装成 PNG 的文本）被 400 拒绝。
func TestHandleWallpaperUpload_InvalidImage(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "fake.png")
	part.Write([]byte("not a real png"))
	writer.Close()

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodPost, "/api/wallpapers", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	c.Request = req
	c.Set("app", a)

	WallpaperUpload(c)

	if w.Code != http.StatusBadRequest {
		t.Errorf("code = %d, want 400 for invalid image data", w.Code)
	}

	entries, _ := os.ReadDir(wallpaperDir)
	if len(entries) != 0 {
		t.Errorf("expected no files for invalid image, got %d", len(entries))
	}
}

// TestHandleWallpaperUpload_Resize 验证长边 >1920px 的图片被缩小。
func TestHandleWallpaperUpload_Resize(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)

	// 4000×3000 PNG —— 长边 4000 > 1920，应缩放到 1920×1440。
	pngData := createTestPNG(t, 4000, 3000)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "big.png")
	part.Write(pngData)
	writer.Close()

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodPost, "/api/wallpapers", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	c.Request = req
	c.Set("app", a)

	WallpaperUpload(c)

	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", w.Code, w.Body.String())
	}

	var got map[string]any
	json.Unmarshal(w.Body.Bytes(), &got)
	filename := got["filename"].(string)

	filePath := filepath.Join(wallpaperDir, filename)
	data, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("read saved file: %v", err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode saved image: %v", err)
	}
	if cfg.Width > 1920 || cfg.Height > 1920 {
		t.Errorf("expected dimensions ≤1920, got %d×%d", cfg.Width, cfg.Height)
	}
	// 长边应恰好是 1920（或至少接近，允许微小取整误差）。
	if cfg.Width != 1920 && cfg.Height != 1920 {
		t.Errorf("expected long edge 1920, got %d×%d", cfg.Width, cfg.Height)
	}
}

// TestHandleWallpaperUpload_DimensionsTooLarge 验证任一维度 >12000px
// 的图片被 413 拒绝。
func TestHandleWallpaperUpload_DimensionsTooLarge(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)

	// 12001×1 PNG —— 超过 12000px 限制。
	pngData := createTestPNG(t, 12001, 1)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "huge.png")
	part.Write(pngData)
	writer.Close()

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodPost, "/api/wallpapers", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	c.Request = req
	c.Set("app", a)

	WallpaperUpload(c)

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("code = %d, want 413 for >12000px image", w.Code)
	}

	entries, _ := os.ReadDir(wallpaperDir)
	if len(entries) != 0 {
		t.Errorf("expected no partial files, got %d entries", len(entries))
	}
}

// TestHandleWallpaperUpload_GIFPassthrough 验证 GIF 文件原样存储
// （不解码/重编码）。
func TestHandleWallpaperUpload_GIFPassthrough(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)

	gifData := []byte("GIF89a\000\000\000\000\000\000")
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "test.gif")
	part.Write(gifData)
	writer.Close()

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodPost, "/api/wallpapers", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	c.Request = req
	c.Set("app", a)

	WallpaperUpload(c)

	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", w.Code, w.Body.String())
	}

	var got map[string]any
	json.Unmarshal(w.Body.Bytes(), &got)
	filename := got["filename"].(string)
	if !uuidFilenameRe.MatchString(filename) {
		t.Errorf("filename %q does not match UUID pattern", filename)
	}
	if !strings.HasSuffix(filename, ".gif") {
		t.Errorf("expected .gif extension, got %q", filename)
	}

	filePath := filepath.Join(wallpaperDir, filename)
	saved, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("read saved file: %v", err)
	}
	if !bytes.Equal(saved, gifData) {
		t.Errorf("GIF content changed")
	}
}

// TestHandleWallpaperUpload_UniqueNames 验证同一秒内两次上传产生不同
// 文件名（不会覆盖）。
func TestHandleWallpaperUpload_UniqueNames(t *testing.T) {
	a, _ := newWallpaperTestApp(t)

	pngData := createTestPNG(t, 10, 10)

	upload := func() string {
		body := &bytes.Buffer{}
		writer := multipart.NewWriter(body)
		part, _ := writer.CreateFormFile("file", "same.png")
		part.Write(pngData)
		writer.Close()

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		req := httptest.NewRequest(http.MethodPost, "/api/wallpapers", body)
		req.Header.Set("Content-Type", writer.FormDataContentType())
		c.Request = req
		c.Set("app", a)
		WallpaperUpload(c)
		if w.Code != http.StatusOK {
			t.Fatalf("upload failed: %d", w.Code)
		}
		var got map[string]any
		json.Unmarshal(w.Body.Bytes(), &got)
		return got["filename"].(string)
	}

	f1 := upload()
	f2 := upload()

	if f1 == f2 {
		t.Errorf("two uploads produced same filename %q", f1)
	}
	if !uuidFilenameRe.MatchString(f1) || !uuidFilenameRe.MatchString(f2) {
		t.Errorf("filenames don't match UUID pattern: %q, %q", f1, f2)
	}
}

func TestHandleWallpaperList(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)

	createTestWallpaper(t, wallpaperDir, "test1.png", []byte("content1"))
	createTestWallpaper(t, wallpaperDir, "test2.jpg", []byte("content2"))

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/wallpapers", nil)
	c.Set("app", a)

	WallpaperList(c)

	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", w.Code, w.Body.String())
	}

	var got []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}

	if len(got) != 2 {
		t.Errorf("expected 2 wallpapers, got %d", len(got))
	}

	names := make(map[string]bool)
	for _, w := range got {
		if name, ok := w["name"].(string); ok {
			names[name] = true
		}
	}
	if !names["test1.png"] || !names["test2.jpg"] {
		t.Errorf("expected test1.png and test2.jpg in list, got %v", names)
	}
}

func TestHandleWallpaperList_SizeAndRefs(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)

	// 磁盘上两个真实 PNG 壁纸。
	fileA := createTestWallpaper(t, wallpaperDir, "refA.png", createTestPNG(t, 10, 10))
	fileB := createTestWallpaper(t, wallpaperDir, "refB.png", createTestPNG(t, 20, 20))

	// 播种一个引用 local:<fileA> 的 habit_set + habit。habits.set_id 是
	// NOT NULL 且外键指向 habit_sets，所以先建 set。
	if _, err := a.SQLite.DB().Exec(`INSERT INTO habit_sets (name) VALUES (?)`, "test-set"); err != nil {
		t.Fatalf("insert habit_set: %v", err)
	}
	if _, err := a.SQLite.DB().Exec(
		`INSERT INTO habits (set_id, name, goal_seconds, color, wallpaper) VALUES (1, ?, 0, '#6366f1', ?)`,
		"habit-a", "local:"+fileA,
	); err != nil {
		t.Fatalf("insert habit: %v", err)
	}

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/wallpapers", nil)
	c.Set("app", a)

	WallpaperList(c)

	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", w.Code, w.Body.String())
	}

	var got []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 wallpapers, got %d: %s", len(got), w.Body.String())
	}

	byName := make(map[string]map[string]any, len(got))
	for _, item := range got {
		byName[item["name"].(string)] = item
	}

	for _, f := range []string{fileA, fileB} {
		item, ok := byName[f]
		if !ok {
			t.Fatalf("wallpaper %q missing from list", f)
		}
		size, ok := item["size"].(float64)
		if !ok || size <= 0 {
			t.Errorf("wallpaper %q: size = %v, want > 0", f, item["size"])
		}
	}

	refsA, _ := byName[fileA]["refs"].(float64)
	if refsA != 1 {
		t.Errorf("wallpaper %q: refs = %v, want 1", fileA, byName[fileA]["refs"])
	}
	refsB, _ := byName[fileB]["refs"].(float64)
	if refsB != 0 {
		t.Errorf("wallpaper %q: refs = %v, want 0", fileB, byName[fileB]["refs"])
	}
}

func TestHandleWallpaperList_Empty(t *testing.T) {
	a, _ := newWallpaperTestApp(t)
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/wallpapers", nil)
	c.Set("app", a)

	WallpaperList(c)

	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}

	var got []any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("expected empty list, got %d items", len(got))
	}
}

func TestHandleWallpaperServe(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)
	filename := createTestWallpaper(t, wallpaperDir, "serve_test.png", []byte("image content"))

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/wallpapers/"+filename, nil)
	c.Params = gin.Params{{Key: "id", Value: filename}}
	c.Set("app", a)

	WallpaperServe(c)

	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", w.Code, w.Body.String())
	}

	if ct := w.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type = %q, want image/png", ct)
	}

	if cc := w.Header().Get("Cache-Control"); cc != "public, max-age=86400" {
		t.Errorf("Cache-Control = %q, want public, max-age=86400", cc)
	}
}

func TestHandleWallpaperServe_NotFound(t *testing.T) {
	a, _ := newWallpaperTestApp(t)
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/wallpapers/nonexistent.png", nil)
	c.Params = gin.Params{{Key: "id", Value: "nonexistent.png"}}
	c.Set("app", a)

	WallpaperServe(c)

	if w.Code != http.StatusNotFound {
		t.Errorf("code = %d, want 404", w.Code)
	}
}

func TestHandleWallpaperServe_InvalidFilename(t *testing.T) {
	a, _ := newWallpaperTestApp(t)
	tests := []string{"", "../etc/passwd", "path/with/slash.png"}

	for _, filename := range tests {
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/wallpapers/"+filename, nil)
		c.Set("app", a)

		WallpaperServe(c)

		if w.Code != http.StatusBadRequest {
			t.Errorf("filename %q: code = %d, want 400", filename, w.Code)
		}
	}
}

// --- WallpaperThumb：缩略图端点 ---

// newWallpaperThumbRouter 装配一个只注册 thumb 路由的最小 gin 引擎，
// 并注入测试 app（模拟 auth 中间件）。用它验证路由注册与 handler 行为，
// 而不是绕过路由直接调 handler。
func newWallpaperThumbRouter(a *app.App) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("app", a) })
	wg := r.Group("/api").Group("/wallpapers")
	wg.GET("/:id/thumb", WallpaperThumb)
	return r
}

// TestWallpaperThumb_ReturnsSmallJPEG 验证默认请求把 1200×900 横图
// 缩成"短边 = 256"的 JPEG（cover 语义：341×256），并带上与
// WallpaperServe 一致的缓存头。
func TestWallpaperThumb_ReturnsSmallJPEG(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)
	name := createTestWallpaper(t, wallpaperDir, "thumbtest.png", createTestPNG(t, 1200, 900))
	r := newWallpaperThumbRouter(a)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/wallpapers/"+name+"/thumb", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Errorf("Content-Type = %q, want image/jpeg", ct)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "public, max-age=86400" {
		t.Errorf("Cache-Control = %q, want public, max-age=86400", cc)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(w.Body.Bytes()))
	if err != nil {
		t.Fatalf("decode thumbnail: %v", err)
	}
	if format != "jpeg" {
		t.Errorf("decoded format = %q, want jpeg", format)
	}
	// 默认 size=256 是"覆盖 256×256 方框"：短边（高）= 256，长边按比例
	// 1200/900 → 341。
	if cfg.Width != 341 || cfg.Height != 256 {
		t.Errorf("dimensions = %d×%d, want 341×256", cfg.Width, cfg.Height)
	}
}

// TestWallpaperThumb_PortraitCoversWidth 是 I1 的回归测试：竖构图壁纸在
// `object-cover` 格子里被放大的方向是宽度，所以缩略图的**短边（宽度）**
// 必须达到 size —— 1200×1893 在默认 size=256 下应是 256×404，而不是旧
// 长边语义的 162×256（后者会被格子放大 2 倍以上）。
func TestWallpaperThumb_PortraitCoversWidth(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)
	name := createTestWallpaper(t, wallpaperDir, "portrait.png", createTestPNG(t, 1200, 1893))
	r := newWallpaperThumbRouter(a)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/wallpapers/"+name+"/thumb", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", w.Code, w.Body.String())
	}

	cfg, _, err := image.DecodeConfig(bytes.NewReader(w.Body.Bytes()))
	if err != nil {
		t.Fatalf("decode thumbnail: %v", err)
	}
	if cfg.Width != 256 {
		t.Errorf("width = %d, want 256 (短边必须等于 size)", cfg.Width)
	}
	// 1893/1200*256 ≈ 403.8 → 404（四舍五入）。
	if cfg.Height < 400 || cfg.Height > 406 {
		t.Errorf("height = %d, want ≈404", cfg.Height)
	}
	// 输出面积必须留在 ~1 MP 量级内。
	if area := cfg.Width * cfg.Height; area > 1_000_000 {
		t.Errorf("thumbnail area = %d px, want <= 1 MP", area)
	}
}

// TestWallpaperThumb_SizeClamped 验证 size 越界（含 int64 溢出）按边界截断。
// 1200×900 横图的短边是高度，所以断言 height == want。
func TestWallpaperThumb_SizeClamped(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)
	name := createTestWallpaper(t, wallpaperDir, "clamp.png", createTestPNG(t, 1200, 900))
	r := newWallpaperThumbRouter(a)

	cases := []struct {
		query string
		want  int
	}{
		{"?size=9999", 512},
		{"?size=1", 32},
		{"?size=64", 64},
		// Atoi 时代的溢出输入：现在必须按边界截断而不是 400。
		{"?size=99999999999999999999", 512},
		{"?size=-99999999999999999999", 32},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/wallpapers/"+name+"/thumb"+tc.query, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("size %q: code = %d, body = %s", tc.query, w.Code, w.Body.String())
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(w.Body.Bytes()))
		if err != nil {
			t.Fatalf("size %q: decode: %v", tc.query, err)
		}
		if cfg.Height != tc.want {
			t.Errorf("size %q: height = %d, want %d", tc.query, cfg.Height, tc.want)
		}
	}
}

// TestWallpaperThumb_InvalidSize 验证非数字 size 返回 400。
func TestWallpaperThumb_InvalidSize(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)
	name := createTestWallpaper(t, wallpaperDir, "badsize.png", createTestPNG(t, 1200, 900))
	r := newWallpaperThumbRouter(a)

	for _, query := range []string{"?size=abc", "?size=12.5", "?size=ten"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/wallpapers/"+name+"/thumb"+query, nil))
		if w.Code != http.StatusBadRequest {
			t.Errorf("size %q: code = %d, want 400", query, w.Code)
		}
	}
}

// TestWallpaperThumb_InvalidFilename 验证路径穿越 / 空文件名被 400 拒绝。
func TestWallpaperThumb_InvalidFilename(t *testing.T) {
	a, _ := newWallpaperTestApp(t)
	tests := []string{"", "../etc/passwd", "path/with/slash.png", "..", `a\b.png`}

	for _, id := range tests {
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/wallpapers/x/thumb", nil)
		c.Params = gin.Params{{Key: "id", Value: id}}
		c.Set("app", a)

		WallpaperThumb(c)

		if w.Code != http.StatusBadRequest {
			t.Errorf("filename %q: code = %d, want 400", id, w.Code)
		}
	}
}

// TestWallpaperThumb_NotFound 验证原图缺失返回 404。
func TestWallpaperThumb_NotFound(t *testing.T) {
	a, _ := newWallpaperTestApp(t)
	r := newWallpaperThumbRouter(a)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/wallpapers/nonexistent.png/thumb", nil))

	if w.Code != http.StatusNotFound {
		t.Errorf("code = %d, want 404", w.Code)
	}
}

// TestWallpaperThumb_PassthroughFormats 验证**直通格式**（上传管线原样
// 落盘、handler 包里没有对应解码器）返回原图字节 + 原始 MIME：真 GIF、
// 真 SVG、真 BMP。注意这测的是"直通"，不是"损坏"——损坏的 jpg/png/webp
// 走 TestWallpaperThumb_CorruptDecodableFormats 的 404 分支。
func TestWallpaperThumb_PassthroughFormats(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)

	// GIF：300×300 合法 GIF。
	var gifBuf bytes.Buffer
	if err := gif.Encode(&gifBuf, image.NewRGBA(image.Rect(0, 0, 300, 300)), nil); err != nil {
		t.Fatalf("encode gif: %v", err)
	}
	gifData := gifBuf.Bytes()
	gifName := createTestWallpaper(t, wallpaperDir, "anim.gif", gifData)

	// SVG：合法 svg 文本（本就不是位图，没有解码器）。
	svgData := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>`)
	svgName := createTestWallpaper(t, wallpaperDir, "vector.svg", svgData)

	// BMP：合法 24-bit 位图（handler 包没有注册 bmp 解码器）。
	var bmpBuf bytes.Buffer
	if err := bmp.Encode(&bmpBuf, image.NewRGBA(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatalf("encode bmp: %v", err)
	}
	bmpData := bmpBuf.Bytes()
	bmpName := createTestWallpaper(t, wallpaperDir, "bitmap.bmp", bmpData)

	r := newWallpaperThumbRouter(a)

	for _, tc := range []struct {
		name string
		data []byte
		mime string
	}{
		{gifName, gifData, "image/gif"},
		{svgName, svgData, "image/svg+xml"},
		{bmpName, bmpData, "image/bmp"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/wallpapers/"+tc.name+"/thumb", nil))
			if w.Code != http.StatusOK {
				t.Fatalf("code = %d, body = %s", w.Code, w.Body.String())
			}
			if ct := w.Header().Get("Content-Type"); ct != tc.mime {
				t.Errorf("Content-Type = %q, want %q", ct, tc.mime)
			}
			if !bytes.Equal(w.Body.Bytes(), tc.data) {
				t.Errorf("fallback body changed; want original bytes")
			}
			if cc := w.Header().Get("Cache-Control"); cc != "public, max-age=86400" {
				t.Errorf("Cache-Control = %q, want public, max-age=86400", cc)
			}
		})
	}
}

// TestWallpaperThumb_CorruptDecodableFormats 验证损坏 / 截断的 jpg / png /
// webp 不再被当成"直通格式"返回 200 + 原图字节 + 24h 缓存，而是 404 且
// 不设长缓存。
func TestWallpaperThumb_CorruptDecodableFormats(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)

	// 截断的 PNG：IHDR 完好（DecodeConfig 能读出尺寸），IDAT 缺失
	// （Decode 失败）—— 模拟"文件被截断"。
	fullPNG := createTestPNG(t, 64, 64)
	if len(fullPNG) < 80 {
		t.Fatalf("test PNG unexpectedly small: %d bytes", len(fullPNG))
	}
	truncatedPNG := fullPNG[:80]

	r := newWallpaperThumbRouter(a)

	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"broken.jpg", []byte("not really a jpeg")},
		{"broken.png", []byte("not really a png")},
		{"broken.webp", []byte("not really a webp")},
		{"broken.gif", []byte("GIF89a\000\000\000\000\000\000")},
		{"truncated.png", truncatedPNG},
	} {
		name := createTestWallpaper(t, wallpaperDir, tc.name, tc.data)
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/wallpapers/"+name+"/thumb", nil))
			if w.Code != http.StatusNotFound {
				t.Fatalf("code = %d, want 404 (body %s)", w.Code, w.Body.String())
			}
			if cc := w.Header().Get("Cache-Control"); strings.Contains(cc, "max-age=86400") {
				t.Errorf("Cache-Control = %q, want no long cache for a corrupt file", cc)
			}
		})
	}
}

// TestWallpaperThumb_DimensionsTooLarge 验证标注尺寸 >12000px 的原图返回
// 413（与上传管线一致），不做整图解码。
func TestWallpaperThumb_DimensionsTooLarge(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)
	name := createTestWallpaper(t, wallpaperDir, "huge.png", createTestPNG(t, 12001, 1))
	r := newWallpaperThumbRouter(a)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/wallpapers/"+name+"/thumb", nil))

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("code = %d, want 413 (body %s)", w.Code, w.Body.String())
	}
}

// TestWallpaperThumb_SmallImageNotUpscaled 验证小于 size 的图保持原尺寸
// （只缩不放），即使请求了更大的 size。
func TestWallpaperThumb_SmallImageNotUpscaled(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)
	name := createTestWallpaper(t, wallpaperDir, "tiny.png", createTestPNG(t, 100, 80))
	r := newWallpaperThumbRouter(a)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/wallpapers/"+name+"/thumb?size=512", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", w.Code, w.Body.String())
	}

	cfg, _, err := image.DecodeConfig(bytes.NewReader(w.Body.Bytes()))
	if err != nil {
		t.Fatalf("decode thumbnail: %v", err)
	}
	if cfg.Width != 100 || cfg.Height != 80 {
		t.Errorf("dimensions = %d×%d, want 100×80 (小图不放大)", cfg.Width, cfg.Height)
	}
}

// TestWallpaperThumb_LongEdgeCap 验证极端全景图的长边被 4×size 封顶，
// 输出面积不会随长宽比无限膨胀。
func TestWallpaperThumb_LongEdgeCap(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)
	// 2400×100：短边 100 < size 256，但长边 2400 > 4×256 = 1024。
	name := createTestWallpaper(t, wallpaperDir, "pano.png", createTestPNG(t, 2400, 100))
	r := newWallpaperThumbRouter(a)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/wallpapers/"+name+"/thumb", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", w.Code, w.Body.String())
	}

	cfg, _, err := image.DecodeConfig(bytes.NewReader(w.Body.Bytes()))
	if err != nil {
		t.Fatalf("decode thumbnail: %v", err)
	}
	if cfg.Width != 1024 {
		t.Errorf("width = %d, want 1024 (4×size cap)", cfg.Width)
	}
	if cfg.Width*cfg.Height > 1_000_000 {
		t.Errorf("area = %d px, want <= 1 MP", cfg.Width*cfg.Height)
	}
}

// TestWallpaperFilename 覆盖 serve/thumb/delete 共用的文件名校验。
func TestWallpaperFilename(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"0123456789abcdef0123456789abcdef.jpg", true},
		{"serve_test.png", true},
		{"", false},
		{".", false},
		{"..", false},
		{"../etc/passwd", false},
		{"a/b.png", false},
		{`a\b.png`, false},
	}
	for _, tc := range cases {
		got, ok := wallpaperFilename(tc.in)
		if ok != tc.want {
			t.Errorf("wallpaperFilename(%q) ok = %v, want %v", tc.in, ok, tc.want)
		}
		if ok && got != tc.in {
			t.Errorf("wallpaperFilename(%q) = %q, want unchanged", tc.in, got)
		}
	}
}

func TestHandleWallpaperDelete(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)
	filename := createTestWallpaper(t, wallpaperDir, "delete_test.png", []byte("to delete"))

	path := filepath.Join(wallpaperDir, filename)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("test file doesn't exist: %v", err)
	}

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodDelete, "/api/wallpapers/"+filename, nil)
	c.Params = gin.Params{{Key: "id", Value: filename}}
	c.Set("app", a)

	WallpaperDelete(c)

	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", w.Code, w.Body.String())
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}
	if got["success"] != true {
		t.Errorf("success = %v, want true", got["success"])
	}
	if unbound, ok := got["unbound"].(float64); !ok || unbound != 0 {
		t.Errorf("unbound = %v, want 0 for an unreferenced wallpaper", got["unbound"])
	}

	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("file still exists after deletion")
	}
}

// TestHandleWallpaperDelete_UnbindsRefs 验证删除被 habits 引用的壁纸时，
// 先清空 wallpaper 列（经事务性的 UnbindWallpaper）并返回解绑数量，再删除
// 文件。两个 habit 绑定同一壁纸 => unbound=2，且两行的 wallpaper 列都被清空。
func TestHandleWallpaperDelete_UnbindsRefs(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)
	filename := createTestWallpaper(t, wallpaperDir, "bound_delete.png", []byte("to delete"))

	// 先播种 habit_set —— habits.set_id 是 NOT NULL 且外键指向 habit_sets。
	if _, err := a.SQLite.DB().Exec(`INSERT INTO habit_sets (name) VALUES (?)`, "set-A"); err != nil {
		t.Fatalf("insert habit_set: %v", err)
	}
	for _, name := range []string{"habit-1", "habit-2"} {
		if _, err := a.SQLite.DB().Exec(
			`INSERT INTO habits (set_id, name, goal_seconds, color, wallpaper) VALUES (1, ?, 0, '#000000', ?)`,
			name, "local:"+filename,
		); err != nil {
			t.Fatalf("insert habit %q: %v", name, err)
		}
	}

	// 合理性检查：删除前的引用数。
	refs, err := a.SQLite.CountWallpaperRefs("local:" + filename)
	if err != nil {
		t.Fatalf("count refs: %v", err)
	}
	if refs != 2 {
		t.Fatalf("refs before delete = %d, want 2", refs)
	}

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodDelete, "/api/wallpapers/"+filename, nil)
	c.Params = gin.Params{{Key: "id", Value: filename}}
	c.Set("app", a)

	WallpaperDelete(c)

	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", w.Code, w.Body.String())
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}
	if got["success"] != true {
		t.Errorf("success = %v, want true", got["success"])
	}
	if unbound, ok := got["unbound"].(float64); !ok || unbound != 2 {
		t.Errorf("unbound = %v, want 2", got["unbound"])
	}

	if _, err := os.Stat(filepath.Join(wallpaperDir, filename)); !os.IsNotExist(err) {
		t.Errorf("file still exists after deletion")
	}

	var w1, w2 string
	if err := a.SQLite.DB().QueryRow(`SELECT wallpaper FROM habits WHERE name = 'habit-1'`).Scan(&w1); err != nil {
		t.Fatalf("read habit-1 wallpaper: %v", err)
	}
	if err := a.SQLite.DB().QueryRow(`SELECT wallpaper FROM habits WHERE name = 'habit-2'`).Scan(&w2); err != nil {
		t.Fatalf("read habit-2 wallpaper: %v", err)
	}
	if w1 != "" || w2 != "" {
		t.Errorf("habits not unbound: habit-1=%q habit-2=%q, want both ''", w1, w2)
	}
}

// TestHandleWallpaperDelete_Unbound 验证删除没有 DB 引用的壁纸仍然成功，
// 且报告 unbound=0。
func TestHandleWallpaperDelete_Unbound(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)
	filename := createTestWallpaper(t, wallpaperDir, "unbound_delete.png", []byte("to delete"))

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodDelete, "/api/wallpapers/"+filename, nil)
	c.Params = gin.Params{{Key: "id", Value: filename}}
	c.Set("app", a)

	WallpaperDelete(c)

	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", w.Code, w.Body.String())
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}
	if unbound, ok := got["unbound"].(float64); !ok || unbound != 0 {
		t.Errorf("unbound = %v, want 0", got["unbound"])
	}

	if _, err := os.Stat(filepath.Join(wallpaperDir, filename)); !os.IsNotExist(err) {
		t.Errorf("file still exists after deletion")
	}
}

func TestHandleWallpaperDelete_NotFound(t *testing.T) {
	a, _ := newWallpaperTestApp(t)
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodDelete, "/api/wallpapers/nonexistent.png", nil)
	c.Params = gin.Params{{Key: "id", Value: "nonexistent.png"}}
	c.Set("app", a)

	WallpaperDelete(c)

	if w.Code != http.StatusInternalServerError {
		t.Errorf("code = %d, want 500", w.Code)
	}
}

func TestHandleWallpaperDelete_InvalidFilename(t *testing.T) {
	a, _ := newWallpaperTestApp(t)
	tests := []string{"", "../etc/passwd"}

	for _, filename := range tests {
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/wallpapers/"+filename, nil)
		c.Set("app", a)

		WallpaperDelete(c)

		if w.Code != http.StatusBadRequest {
			t.Errorf("filename %q: code = %d, want 400", filename, w.Code)
		}
	}
}

func TestSanitizeFilename(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"test.png", "test.png"},
		{"test file.png", "test_file.png"},
		{"test/../evil.png", "test_.._evil.png"},
		{"test<script>.png", "test_script_.png"},
		{"日本語.png", "___.png"},
		{"file with spaces.jpg", "file_with_spaces.jpg"},
	}

	for _, tt := range tests {
		got := sanitizeFilename(tt.input)
		if got != tt.want {
			t.Errorf("sanitizeFilename(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestMimeByExt(t *testing.T) {
	tests := []struct {
		ext  string
		want string
	}{
		{".jpg", "image/jpeg"},
		{".jpeg", "image/jpeg"},
		{".png", "image/png"},
		{".gif", "image/gif"},
		{".webp", "image/webp"},
		{".svg", "image/svg+xml"},
		{".bmp", "image/bmp"},
		{".unknown", "application/octet-stream"},
		{".JPG", "image/jpeg"},
	}

	for _, tt := range tests {
		if got := mimeByExt(tt.ext); got != tt.want {
			t.Errorf("mimeByExt(%q) = %q, want %q", tt.ext, got, tt.want)
		}
	}
}

func TestWallpapersDir(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test.db")

	dir, err := wallpapersDir(dbPath)
	if err != nil {
		t.Fatalf("wallpapersDir: %v", err)
	}

	expected := filepath.Join(tmpDir, "wallpapers")
	if dir != expected {
		t.Errorf("wallpapersDir = %q, want %q", dir, expected)
	}

	if _, err := os.Stat(dir); err != nil {
		t.Errorf("wallpapers directory not created: %v", err)
	}
}

// processWallpaperImage 单元测试

func TestProcessWallpaperImage_PNG(t *testing.T) {
	pngData := createTestPNG(t, 100, 100)
	out, outExt, err := processWallpaperImage(bytes.NewReader(pngData), ".png")
	if err != nil {
		t.Fatalf("processWallpaperImage: %v", err)
	}
	if outExt != ".png" {
		t.Errorf("outExt = %q, want .png", outExt)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if cfg.Width != 100 || cfg.Height != 100 {
		t.Errorf("output dimensions = %d×%d, want 100×100", cfg.Width, cfg.Height)
	}
}

func TestProcessWallpaperImage_JPEG(t *testing.T) {
	jpegData := createTestJPEG(t, 200, 150)
	out, outExt, err := processWallpaperImage(bytes.NewReader(jpegData), ".jpg")
	if err != nil {
		t.Fatalf("processWallpaperImage: %v", err)
	}
	if outExt != ".jpg" {
		t.Errorf("outExt = %q, want .jpg", outExt)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if cfg.Width != 200 || cfg.Height != 150 {
		t.Errorf("output dimensions = %d×%d, want 200×150", cfg.Width, cfg.Height)
	}
}

func TestProcessWallpaperImage_Resize(t *testing.T) {
	// 4000×3000 —— 长边 4000，应缩放到 1920×1440。
	pngData := createTestPNG(t, 4000, 3000)
	out, outExt, err := processWallpaperImage(bytes.NewReader(pngData), ".png")
	if err != nil {
		t.Fatalf("processWallpaperImage: %v", err)
	}
	if outExt != ".png" {
		t.Errorf("outExt = %q, want .png", outExt)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if cfg.Width != 1920 || cfg.Height != 1440 {
		t.Errorf("expected 1920×1440, got %d×%d", cfg.Width, cfg.Height)
	}
}

func TestProcessWallpaperImage_ScalesDownTo1920(t *testing.T) {
	// 造一张 3000x1000 的 PNG
	img := image.NewRGBA(image.Rect(0, 0, 3000, 1000))
	var buf bytes.Buffer
	png.Encode(&buf, img)
	out, _, err := processWallpaperImage(bytes.NewReader(buf.Bytes()), ".png")
	if err != nil {
		t.Fatalf("processWallpaperImage: %v", err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if cfg.Width != 1920 {
		t.Fatalf("width = %d, want 1920", cfg.Width)
	}
}

func TestProcessWallpaperImage_WebpToJPEG(t *testing.T) {
	// webp 输出 .jpg。
	out, outExt, err := processWallpaperImage(bytes.NewReader(testWebpBytes), ".webp")
	if err != nil {
		t.Fatalf("processWallpaperImage webp: %v", err)
	}
	if outExt != ".jpg" {
		t.Errorf("outExt = %q, want .jpg (webp→jpeg transcode)", outExt)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if cfg.Width < 1 || cfg.Height < 1 {
		t.Errorf("expected non-zero dimensions, got %d×%d", cfg.Width, cfg.Height)
	}
}

func TestProcessWallpaperImage_GIFPassthrough(t *testing.T) {
	gifData := []byte("GIF89a\000\000\000\000\000\000")
	out, outExt, err := processWallpaperImage(bytes.NewReader(gifData), ".gif")
	if err != nil {
		t.Fatalf("processWallpaperImage: %v", err)
	}
	if outExt != ".gif" {
		t.Errorf("outExt = %q, want .gif", outExt)
	}
	if !bytes.Equal(out, gifData) {
		t.Errorf("GIF passthrough changed bytes")
	}
}

func TestProcessWallpaperImage_DimensionsTooLarge(t *testing.T) {
	// 12001×1
	pngData := createTestPNG(t, 12001, 1)
	_, _, err := processWallpaperImage(bytes.NewReader(pngData), ".png")
	if err != ErrWallpaperDimensionsTooLarge {
		t.Errorf("err = %v, want ErrWallpaperDimensionsTooLarge", err)
	}
}

func TestProcessWallpaperImage_UnsupportedFormat(t *testing.T) {
	_, _, err := processWallpaperImage(bytes.NewReader([]byte("data")), ".tiff")
	if err != ErrWallpaperUnsupportedFormat {
		t.Errorf("err = %v, want ErrWallpaperUnsupportedFormat", err)
	}
}

func TestNewUUIDHex(t *testing.T) {
	u := newUUIDHex()
	if len(u) != 32 {
		t.Errorf("uuid length = %d, want 32", len(u))
	}
	match, _ := regexp.MatchString(`^[0-9a-f]{32}$`, u)
	if !match {
		t.Errorf("uuid %q does not match hex pattern", u)
	}

	// 唯一性检查。
	u2 := newUUIDHex()
	if u == u2 {
		t.Errorf("two UUIDs are identical: %q", u)
	}
}

// POST /api/wallpapers/from-url 测试

func TestHandleWallpaperFromURL(t *testing.T) {
	t.Run("FromURL_Happy", func(t *testing.T) {
		a, wallpaperDir := newWallpaperTestApp(t)

		pngData := createTestPNG(t, 100, 100)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			w.Write(pngData)
		}))
		defer srv.Close()

		body, _ := json.Marshal(map[string]string{"url": srv.URL + "/test.png"})
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/wallpapers/from-url", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("app", a)

		WallpaperFromURL(c)

		if w.Code != http.StatusOK {
			t.Fatalf("code = %d, body = %s", w.Code, w.Body.String())
		}
		var got map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("response not JSON: %v", err)
		}
		if got["filename"] == nil || got["filename"].(string) == "" {
			t.Errorf("missing or empty filename in response")
		}
		filename := got["filename"].(string)
		if !uuidFilenameRe.MatchString(filename) {
			t.Errorf("filename %q does not match UUID pattern", filename)
		}
		filePath := filepath.Join(wallpaperDir, filename)
		if _, err := os.Stat(filePath); err != nil {
			t.Errorf("file not saved: %v", err)
		}
	})

	t.Run("FromURL_ContentTypeWithParams", func(t *testing.T) {
		a, wallpaperDir := newWallpaperTestApp(t)

		pngData := createTestPNG(t, 100, 100)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png; charset=binary")
			w.Write(pngData)
		}))
		defer srv.Close()

		body, _ := json.Marshal(map[string]string{"url": srv.URL + "/img.png"})
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/wallpapers/from-url", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("app", a)

		WallpaperFromURL(c)

		if w.Code != http.StatusOK {
			t.Fatalf("code = %d, body = %s", w.Code, w.Body.String())
		}
		var got map[string]any
		json.Unmarshal(w.Body.Bytes(), &got)
		filename := got["filename"].(string)
		if !strings.HasSuffix(filename, ".png") {
			t.Errorf("filename %q should end with .png", filename)
		}
		if !uuidFilenameRe.MatchString(filename) {
			t.Errorf("filename %q does not match UUID pattern", filename)
		}
		if _, err := os.Stat(filepath.Join(wallpaperDir, filename)); err != nil {
			t.Errorf("file not saved: %v", err)
		}
	})

	t.Run("FromURL_Redirect", func(t *testing.T) {
		a, wallpaperDir := newWallpaperTestApp(t)

		jpegData := createTestJPEG(t, 100, 100)
		finalSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write(jpegData)
		}))
		defer finalSrv.Close()

		redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, finalSrv.URL+"/real.jpg", http.StatusMovedPermanently)
		}))
		defer redirectSrv.Close()

		body, _ := json.Marshal(map[string]string{"url": redirectSrv.URL + "/redirect.jpg"})
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/wallpapers/from-url", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("app", a)

		WallpaperFromURL(c)

		if w.Code != http.StatusOK {
			t.Fatalf("code = %d, body = %s", w.Code, w.Body.String())
		}
		var got map[string]any
		json.Unmarshal(w.Body.Bytes(), &got)
		if _, err := os.Stat(filepath.Join(wallpaperDir, got["filename"].(string))); err != nil {
			t.Errorf("file not saved after redirect: %v", err)
		}
	})

	t.Run("FromURL_NonImage", func(t *testing.T) {
		a, wallpaperDir := newWallpaperTestApp(t)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<html>not an image</html>"))
		}))
		defer srv.Close()

		body, _ := json.Marshal(map[string]string{"url": srv.URL + "/page.html"})
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/wallpapers/from-url", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("app", a)

		WallpaperFromURL(c)

		if w.Code != http.StatusUnsupportedMediaType {
			t.Errorf("code = %d, want 415", w.Code)
		}
		entries, _ := os.ReadDir(wallpaperDir)
		if len(entries) != 0 {
			t.Errorf("expected no files in wallpapers dir, got %d", len(entries))
		}
	})

	t.Run("FromURL_TooLarge", func(t *testing.T) {
		a, wallpaperDir := newWallpaperTestApp(t)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			// 写入 50MB + 1 字节
			chunk := make([]byte, 1024*1024)
			for i := 0; i < 50; i++ {
				w.Write(chunk)
			}
			w.Write([]byte("x"))
		}))
		defer srv.Close()

		body, _ := json.Marshal(map[string]string{"url": srv.URL + "/big.png"})
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/wallpapers/from-url", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("app", a)

		WallpaperFromURL(c)

		if w.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("code = %d, want 413", w.Code)
		}
		entries, _ := os.ReadDir(wallpaperDir)
		if len(entries) != 0 {
			t.Errorf("expected no partial files, got %d entries", len(entries))
		}
	})

	t.Run("FromURL_Timeout", func(t *testing.T) {
		a, _ := newWallpaperTestApp(t)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(35 * time.Second)
		}))
		defer srv.Close()

		body, _ := json.Marshal(map[string]string{"url": srv.URL + "/slow.png"})
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		// 客户端 5s 超时 —— server 端 35s 睡眠触发它。
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		req := httptest.NewRequest(http.MethodPost, "/api/wallpapers/from-url", bytes.NewReader(body))
		req = req.WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		c.Request = req
		c.Set("app", a)

		WallpaperFromURL(c)

		if w.Code != http.StatusGatewayTimeout {
			t.Errorf("code = %d, want 504", w.Code)
		}
	})

	t.Run("FromURL_UpstreamError", func(t *testing.T) {
		a, _ := newWallpaperTestApp(t)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		body, _ := json.Marshal(map[string]string{"url": srv.URL + "/gone.png"})
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/wallpapers/from-url", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("app", a)

		WallpaperFromURL(c)

		if w.Code != http.StatusBadGateway {
			t.Errorf("code = %d, want 502", w.Code)
		}
	})

	t.Run("FromURL_MissingField", func(t *testing.T) {
		a, _ := newWallpaperTestApp(t)

		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/wallpapers/from-url", strings.NewReader(""))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("app", a)

		WallpaperFromURL(c)

		if w.Code != http.StatusBadRequest {
			t.Errorf("code = %d, want 400", w.Code)
		}
	})

	t.Run("FromURL_BadScheme", func(t *testing.T) {
		a, _ := newWallpaperTestApp(t)

		body, _ := json.Marshal(map[string]string{"url": "file:///etc/passwd"})
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/wallpapers/from-url", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("app", a)

		WallpaperFromURL(c)

		if w.Code != http.StatusBadRequest {
			t.Errorf("code = %d, want 400", w.Code)
		}
	})

	t.Run("FromURL_WebpToJPEG", func(t *testing.T) {
		a, wallpaperDir := newWallpaperTestApp(t)

		// 提供合法 webp；handler 应转码为 .jpg。
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/webp")
			w.Write(testWebpBytes)
		}))
		defer srv.Close()

		body, _ := json.Marshal(map[string]string{"url": srv.URL + "/test.webp"})
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/wallpapers/from-url", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("app", a)

		WallpaperFromURL(c)

		if w.Code != http.StatusOK {
			t.Fatalf("code = %d, body = %s", w.Code, w.Body.String())
		}
		var got map[string]any
		json.Unmarshal(w.Body.Bytes(), &got)
		filename := got["filename"].(string)
		if !strings.HasSuffix(filename, ".jpg") {
			t.Errorf("webp→jpeg: expected .jpg suffix, got %q", filename)
		}
		if !uuidFilenameRe.MatchString(filename) {
			t.Errorf("filename %q does not match UUID pattern", filename)
		}
		if _, err := os.Stat(filepath.Join(wallpaperDir, filename)); err != nil {
			t.Errorf("file not saved: %v", err)
		}
	})
}

// SSRF 防护测试（WallpaperFromURL 的 host / redirect 检查）

func TestIsBlockedHost(t *testing.T) {
	cases := []struct {
		name string
		host string
		want bool
	}{
		// 应拦截：云 metadata + 不可路由的 private / link-local 段。
		{"metadata ipv4", "169.254.169.254", true},
		{"private 10/8", "10.0.0.1", true},
		{"private 172.16/12", "172.16.0.1", true},
		{"private 172.31.255.254", "172.31.255.254", true},
		{"private 192.168/16", "192.168.1.1", true},
		{"link-local", "169.254.1.2", true},
		{"ipv6 link-local", "fe80::1", true},
		{"ipv6 unique local", "fd00::1", true},
		{"unspecified", "0.0.0.0", true},
		{"multicast", "224.0.0.1", true},
		// 应放行：loopback（dev/test httptest）+ 公网地址。
		{"loopback ipv4", "127.0.0.1", false},
		{"loopback ipv6", "::1", false},
		{"public ipv4", "8.8.8.8", false},
		{"public hostname", "example.com", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isBlockedHost(tc.host); got != tc.want {
				t.Errorf("isBlockedHost(%q) = %v, want %v", tc.host, got, tc.want)
			}
		})
	}
}

func TestIsBlockedHost_ResolutionFailure(t *testing.T) {
	// 无法解析的 host 名必须按拦截处理（保守策略）。
	if !isBlockedHost("does-not-exist.invalid") {
		t.Errorf("isBlockedHost(does-not-exist.invalid) = false, want true (blocked)")
	}
}

func TestIsBlockedHost_MappedIPv6(t *testing.T) {
	// ::ffff:127.0.0.1 是 loopback → 放行；::ffff:10.0.0.1 是 private → 拦截。
	if isBlockedHost("::ffff:127.0.0.1") {
		t.Errorf("::ffff:127.0.0.1 should be allowed (loopback)")
	}
	if !isBlockedHost("::ffff:10.0.0.1") {
		t.Errorf("::ffff:10.0.0.1 should be blocked (private)")
	}
}

// postFromURL 是个小辅助函数：POST {"url": u} 到 WallpaperFromURL 并
// 返回 recorder。
func postFromURL(t *testing.T, a *app.App, rawURL string) *httptest.ResponseRecorder {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"url": rawURL})
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/wallpapers/from-url", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("app", a)
	WallpaperFromURL(c)
	return w
}

func TestHandleWallpaperFromURL_SSRFBlocked(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)

	// 真实的 private / metadata IP 必须在任何连接发起之前被拒绝 ——
	// 不需要 server，拦截发生在 parse 时。
	for _, rawURL := range []string{
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/",
		"http://192.168.1.1/",
		"http://172.16.0.1/",
		"http://[fd00::1]/",
	} {
		w := postFromURL(t, a, rawURL)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: code = %d, want 400", rawURL, w.Code)
		}
		if !strings.Contains(w.Body.String(), "not allowed") {
			t.Errorf("%s: body %q missing 'not allowed'", rawURL, w.Body.String())
		}
	}

	entries, _ := os.ReadDir(wallpaperDir)
	if len(entries) != 0 {
		t.Errorf("expected no files saved for blocked hosts, got %d", len(entries))
	}
}

func TestHandleWallpaperFromURL_SSRFBlockedHostname(t *testing.T) {
	// 解析到被拦截 IP 的 host 名必须被拒绝。打桩 resolver 让测试自包含
	// （不依赖外部 DNS）。
	a, wallpaperDir := newWallpaperTestApp(t)

	orig := netLookupIP
	netLookupIP = func(host string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("10.0.0.1")}, nil
	}
	defer func() { netLookupIP = orig }()

	w := postFromURL(t, a, "http://internal.example/x.png")
	if w.Code != http.StatusBadRequest {
		t.Errorf("hostname resolving to private IP: code = %d, want 400 (body %s)", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "not allowed") {
		t.Errorf("hostname resolving to private IP: body %q missing 'not allowed'", w.Body.String())
	}
	entries, _ := os.ReadDir(wallpaperDir)
	if len(entries) != 0 {
		t.Errorf("expected no files saved for blocked hostname, got %d", len(entries))
	}
}

func TestHandleWallpaperFromURL_SSRFRedirectBlocked(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)

	// 起点看似公开（loopback httptest 被放行），但 redirect 进被拦截的
	// private 段 → 必须拒绝，不能跟随。
	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://10.0.0.1/x.png", http.StatusFound)
	}))
	defer redirectSrv.Close()

	w := postFromURL(t, a, redirectSrv.URL+"/start.png")
	if w.Code != http.StatusBadRequest {
		t.Errorf("redirect to private host: code = %d, want 400 (body %s)", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "not allowed") {
		t.Errorf("redirect to private host: body %q missing 'not allowed'", w.Body.String())
	}

	entries, _ := os.ReadDir(wallpaperDir)
	if len(entries) != 0 {
		t.Errorf("expected no files saved after blocked redirect, got %d", len(entries))
	}
}

// Content-Type 大小写不敏感（RFC 7231 §3.1.1.1）

func TestContentTypeToExt_CaseInsensitive(t *testing.T) {
	cases := []struct{ in, want string }{
		{"image/png", ".png"},
		{"IMAGE/PNG", ".png"},
		{"Image/Png", ".png"},
		{"image/jpeg", ".jpg"},
		{"IMAGE/JPEG", ".jpg"},
		{"image/webp", ".webp"},
		{"IMAGE/WEBP", ".webp"},
		{"image/svg+xml", ".svg"},
		{"IMAGE/SVG+XML", ".svg"},
		{"text/html", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := contentTypeToExt(tc.in); got != tc.want {
			t.Errorf("contentTypeToExt(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestHandleWallpaperFromURL_ContentTypeCaseInsensitive(t *testing.T) {
	a, wallpaperDir := newWallpaperTestApp(t)

	pngData := createTestPNG(t, 100, 100)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 按 RFC 7231 用大写 Content-Type（media type 大小写不敏感）。
		w.Header().Set("Content-Type", "IMAGE/PNG")
		w.Write(pngData)
	}))
	defer srv.Close()

	w := postFromURL(t, a, srv.URL+"/u.png")
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s (want 200 for IMAGE/PNG)", w.Code, w.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response not JSON: %v", err)
	}
	filename := got["filename"].(string)
	if !strings.HasSuffix(filename, ".png") {
		t.Errorf("filename %q should end with .png for IMAGE/PNG", filename)
	}
	if _, err := os.Stat(filepath.Join(wallpaperDir, filename)); err != nil {
		t.Errorf("file not saved: %v", err)
	}
}
