package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStaticResourceAccessAndSafeContent(t *testing.T) {
	root := t.TempDir()
	web, uploads := filepath.Join(root, "web"), filepath.Join(root, "uploads")
	put := func(root, name, value string) {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	put(web, "index.html", "root app")
	put(web, "js/app.js", "const fixture=1;")
	put(web, "js/app.js.bak-unread", "old backup")
	put(uploads, "files/member.html", "<!doctype html><p>fixture</p>")
	put(uploads, "files/member.txt", "abcd0123")
	put(uploads, "images/inline.png", "\x89PNG\r\n\x1a\nfixture")
	put(uploads, "images/inline-no-ext", "\x89PNG\r\n\x1a\nfixture")
	put(uploads, "images/legacy.svg", `<svg xmlns="http://www.w3.org/2000/svg"/>`)
	put(uploads, "legacy-file.txt", "old direct link")
	put(uploads, "group-uploads/session/0.part", "unpublished")
	put(uploads, "group-uploads/session/meta.json", "unpublished metadata")
	put(uploads, "groupfiles/physical.bin", "protected storage")
	put(uploads, "saves/cas/object.bin", "private save")
	put(uploads, "saves-tmp/pending.zip", "private tmp save")
	put(uploads, ".upload-pending", "temporary")
	a := &App{cfg: &Config{WebDir: web, UploadDir: uploads}, mux: http.NewServeMux()}
	a.registerStatic()
	get := func(method, path, rangeHeader string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		if rangeHeader != "" {
			req.Header.Set("Range", rangeHeader)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, req)
		return w
	}
	for _, p := range []string{"/uploads/", "/uploads/files/", "/uploads/files", "/uploads/group-uploads/session/0.part", "/uploads/group-uploads/session/meta.json", "/uploads/groupfiles/physical.bin", "/uploads/saves/cas/object.bin", "/uploads/saves-tmp/pending.zip", "/uploads/.upload-pending", "/js/", "/js/app.js.bak-unread"} {
		if w := get("GET", p, ""); w.Code != http.StatusNotFound {
			t.Errorf("%s: got %d, expected 404", p, w.Code)
		}
	}
	for _, p := range []string{"/", "/js/app.js", "/uploads/legacy-file.txt"} {
		if w := get("GET", p, ""); w.Code != http.StatusOK {
			t.Errorf("%s: got %d", p, w.Code)
		}
	}
	for _, p := range []string{"/uploads/files/member.html", "/uploads/files/member.txt"} {
		w := get("GET", p, "")
		if w.Code != 200 || w.Header().Get("Content-Type") != "application/octet-stream" || w.Header().Get("Content-Disposition") != "attachment" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("unsafe or broken file response %s: %d %v", p, w.Code, w.Header())
		}
	}
	for _, p := range []string{"/uploads/images/inline.png", "/uploads/images/inline-no-ext", "/uploads/images/legacy.svg"} {
		w := get("GET", p, "")
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "image/") || w.Header().Get("Content-Disposition") != "" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
			t.Errorf("media response %s: %d %v", p, w.Code, w.Header())
		}
	}
	w := get("GET", "/uploads/files/member.txt", "bytes=1-3")
	if w.Code != 206 || w.Body.String() != "bcd" {
		t.Errorf("range broken: %d %q", w.Code, w.Body.String())
	}
	w = get("HEAD", "/uploads/files/member.txt", "")
	if w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Length") != "8" {
		t.Errorf("HEAD broken: %d %v", w.Code, w.Header())
	}
	if w = get("POST", "/uploads/files/member.txt", ""); w.Code != 405 {
		t.Errorf("POST got %d", w.Code)
	}
}
