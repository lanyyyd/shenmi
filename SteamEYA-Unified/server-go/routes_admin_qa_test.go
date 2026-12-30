package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdminInviteCapRejectsAccidentalUnlimited(t *testing.T) {
	a := aiTestApp(t)
	registerAdminRoutes(a)
	path := "/api/admin/invite-codes"
	call := func(url, body, tok string, want int) map[string]any {
		t.Helper()
		st, v, raw := wheelCall(a, "POST", url, body, tok)
		if st != want {
			t.Fatalf("%s %d != %d: %s", url, st, want, raw)
		}
		return v
	}
	call(path, `{"code":"CAP","maxUses":3}`, "utok", 403)
	call(path, `{"code":"CAP","maxUses":3}`, "atok", 200)
	row := queryMap("SELECT id FROM invite_codes WHERE code='CAP'")
	id := asInt(row["id"])
	for _, v := range []string{"-1", "1.5", "100001", "null", `""`, `false`} {
		call(path, fmt.Sprintf(`{"code":"INVALID","maxUses":%s}`, v), "atok", 400)
		call(path+"/update", fmt.Sprintf(`{"id":%d,"maxUses":%s}`, id, v), "atok", 400)
		if cap := asInt(queryMap("SELECT max_uses FROM invite_codes WHERE id=?", id)["max_uses"]); cap != 3 {
			t.Fatalf("invalid %s modified cap to %d", v, cap)
		}
	}
	call(path+"/update", fmt.Sprintf(`{"id":%d,"active":false}`, id), "atok", 200)
	call(path+"/update", fmt.Sprintf(`{"id":%d,"maxUses":"0"}`, id), "atok", 200)
	row = queryMap("SELECT max_uses,active FROM invite_codes WHERE id=?", id)
	if asInt(row["max_uses"]) != 0 || asBool(row["active"]) {
		t.Fatal("explicit zero or partial update broke")
	}
	call(path, `{"code":"CAP","maxUses":5}`, "atok", 409)
}

func TestAdminInstallerStageDoesNotPublish(t *testing.T) {
	a := aiTestApp(t)
	a.cfg.UploadDir = t.TempDir()
	registerUpdateRoutes(a)
	post := func(url, ver, tok, flag string, want int) map[string]any {
		t.Helper()
		b := new(bytes.Buffer)
		form := multipart.NewWriter(b)
		for k, v := range map[string]string{"platform": "android", "version": ver} {
			_ = form.WriteField(k, v)
		}
		if flag != "" {
			_ = form.WriteField("activate", flag)
		}
		f, _ := form.CreateFormFile("file", ver+".apk")
		_, _ = f.Write([]byte("Local inert test bytes, not executable"))
		_ = form.Close()
		r := httptest.NewRequest(http.MethodPost, url, b)
		r.AddCookie(&http.Cookie{Name: "token", Value: tok})
		r.Header.Set("Content-Type", form.FormDataContentType())
		w := httptest.NewRecorder()
		a.mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d want %d: %s", url, ver, w.Code, want, w.Body.String())
		}
		v := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &v)
		return v
	}
	base := "/api/admin/releases"
	stage := base + "/stage"
	latest := func() string {
		t.Helper()
		_, resp, _ := wheelCall(a, "GET", "/api/update/public/latest?platform=android", "", "")
		return asStr(resp["version"])
	}
	post(stage, "member", "utok", "0", 403)
	old := post(base, "legacy-active", "atok", "", 200)
	if !asBool(old["active"]) || latest() != "legacy-active" {
		t.Fatal("legacy API regression")
	}
	setSetting("release_keep", "1")
	d := post(stage, "staged", "atok", "true", 200)
	id := asInt(d["id"])
	if id == 0 || asBool(d["active"]) || latest() != "legacy-active" {
		t.Fatal("stage unexpectedly published")
	}
	if queryMap("SELECT id FROM app_releases WHERE id=?", id) == nil {
		t.Fatal("retention removed a newly staged upload")
	}
	st, _, _ := wheelCall(a, "POST", base+"/activate", fmt.Sprintf(`{"id":%d}`, id), "utok")
	if st != 403 {
		t.Fatal("member activate allowed")
	}
	st, _, _ = wheelCall(a, "POST", base+"/activate", fmt.Sprintf(`{"id":%d}`, id), "atok")
	if st != 200 || latest() != "staged" {
		t.Fatal("explicit activation failed")
	}
	// A failed replacement may not take the current release down or leak a partial installer.
	_, err := db.Exec("CREATE TRIGGER reject_test_release BEFORE INSERT ON app_releases WHEN NEW.version='fail' BEGIN SELECT RAISE(ABORT,'synthetic storage fault'); END")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(a.cfg.UploadDir, "releases")
	files, _ := os.ReadDir(dir)
	post(base, "fail", "atok", "", 500)
	after, _ := os.ReadDir(dir)
	if len(after) != len(files) || latest() != "staged" {
		t.Fatal("replacement failure changed release or leaked file")
	}
	if !strings.Contains(asStr(post(base, "held", "atok", "0", 200)["platform"]), "android") || latest() != "staged" {
		t.Fatal("explicit legacy flag wrongly published")
	}
}

func TestAdminInstallerUploadPublishesImmediately(t *testing.T) {
	a := aiTestApp(t)
	a.cfg.UploadDir = t.TempDir()
	registerUpdateRoutes(a)
	post := func(platform, edition, version, filename, content, token string, want int) map[string]any {
		t.Helper()
		b := new(bytes.Buffer)
		fm := multipart.NewWriter(b)
		for k, v := range map[string]string{"platform": platform, "edition": edition, "version": version} {
			_ = fm.WriteField(k, v)
		}
		if filename != "" {
			f, _ := fm.CreateFormFile("file", filename)
			_, _ = f.Write([]byte(content))
		}
		_ = fm.Close()
		r := httptest.NewRequest(http.MethodPost, "/api/admin/releases", b)
		r.AddCookie(&http.Cookie{Name: "token", Value: token})
		r.Header.Set("Content-Type", fm.FormDataContentType())
		w := httptest.NewRecorder()
		a.mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%q %q %q: got %d want %d %s", platform, edition, version, w.Code, want, w.Body.String())
		}
		v := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &v)
		return v
	}
	latest := func(platform, edition, version, content string) {
		t.Helper()
		q := "?platform=" + platform + "&edition=" + edition
		pub, pv, raw := wheelCall(a, "GET", "/api/update/public/latest"+q, "", "")
		pri, v, raw2 := wheelCall(a, "GET", "/api/update/latest"+q, "", "utok")
		if pub != 200 || pri != 200 || asStr(pv["version"]) != version || asStr(v["version"]) != version || !asBool(v["active"]) || pv["url"] != v["url"] {
			t.Fatalf("latest mismatch %s %s", raw, raw2)
		}
		w := httptest.NewRecorder()
		a.mux.ServeHTTP(w, httptest.NewRequest("GET", asStr(pv["url"]), nil))
		if w.Code != 200 || w.Body.String() != content {
			t.Fatalf("download %d %q", w.Code, w.Body.String())
		}
	}
	post("android", "", "member", "member.apk", "not executable", "utok", 403)
	post("android", "", "a1", "app.apk", "android one", "atok", 200)
	latest("android", "standard", "a1", "android one")
	// Omitted platform and edition keep legacy Windows defaults.
	post("", "", "w1", "setup.EXE", "windows one", "atok", 200)
	post("windows", "nojiyu", "n1", "special.exe", "special one", "atok", 200)
	old := post("android", "", "a2", "app.APK", "android two", "atok", 200)
	if !asBool(old["active"]) {
		t.Fatal("normal upload not active")
	}
	latest("android", "standard", "a2", "android two")
	latest("windows", "standard", "w1", "windows one")
	latest("windows", "nojiyu", "n1", "special one")
	dir := filepath.Join(a.cfg.UploadDir, "releases")
	files, _ := os.ReadDir(dir)
	for _, c := range []struct{ p, e, v, f, data string }{
		{"android", "", "empty", "empty.apk", ""},
		{"android", "", "wrong", "wrong.exe", "invalid"},
		{"windows", "", "wrong", "wrong.apk", "invalid"},
		{"unknown", "", "wrong", "wrong.exe", "invalid"},
		{"windows", "unknown", "wrong", "wrong.exe", "invalid"},
		{"android", "", "", "normal.apk", "invalid"},
		{"android", "", "wrong", "", ""},
	} {
		post(c.p, c.e, c.v, c.f, c.data, "atok", 400)
	}
	if _, err := db.Exec("CREATE TRIGGER reject_publish BEFORE INSERT ON app_releases WHEN NEW.version='fail' BEGIN SELECT RAISE(ABORT,'synthetic fault'); END"); err != nil {
		t.Fatal(err)
	}
	post("android", "", "fail", "fail.apk", "not executable", "atok", 500)
	after, _ := os.ReadDir(dir)
	if len(files) != len(after) {
		t.Fatal("failed upload left installer file")
	}
	latest("android", "standard", "a2", "android two")
	latest("windows", "standard", "w1", "windows one")
	latest("windows", "nojiyu", "n1", "special one")
	setSetting("release_keep", "1")
	post("android", "", "a3", "app.apk", "android three", "atok", 200)
	latest("android", "standard", "a3", "android three")
	if rs := queryMaps("SELECT id FROM app_releases WHERE platform='android'"); len(rs) != 1 {
		t.Fatalf("retention=%d", len(rs))
	}
	latest("windows", "standard", "w1", "windows one")
	latest("windows", "nojiyu", "n1", "special one")
}
