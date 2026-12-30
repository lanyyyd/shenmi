package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const updateMaxInstaller = 500 * 1024 * 1024

var updatePlatforms = map[string]bool{"windows": true, "android": true}
var updateEditions = map[string]bool{"standard": true, "nojiyu": true}

func updateNormPlatform(v string) string {
	p := strings.ToLower(strings.TrimSpace(v))
	if updatePlatforms[p] {
		return p
	}
	return "windows"
}

func updateNormEdition(v string) string {
	e := strings.ToLower(strings.TrimSpace(v))
	if updateEditions[e] {
		return e
	}
	return "standard"
}

func updateBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return s == "1" || s == "true" || s == "yes" || s == "on"
	}
	return asInt(v) != 0
}

func updateTokenName(n int) string { return randomHex((n + 1) / 2)[:n] }

func updateReleaseOut(row map[string]any) map[string]any {
	platform := asStr(row["platform"])
	if platform == "" {
		platform = "windows"
	}
	edition := asStr(row["edition"])
	if edition == "" {
		edition = "standard"
	}
	id := asInt(row["id"])
	return map[string]any{
		"id":            id,
		"version":       asStr(row["version"]),
		"notes":         asStr(row["notes"]),
		"fileName":      asStr(row["file_name"]),
		"fileSize":      asInt(row["file_size"]),
		"sha256":        asStr(row["sha256"]),
		"platform":      platform,
		"edition":       edition,
		"active":        asBool(row["active"]),
		"downloadCount": asInt(row["download_count"]),
		"updatedAt":     asInt(row["created_at"]),
		"url":           "/api/update/download/" + strconv.FormatInt(id, 10),
	}
}

func updateReleasesDir(a *App) string {
	dir := filepath.Join(a.cfg.UploadDir, "releases")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

func updatePruneVersions(a *App, platform, edition string, newlyStaged ...int64) int {
	keep := int64(5)
	if raw := strings.TrimSpace(getSetting("release_keep")); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
			keep = n
		}
	}
	if keep <= 0 {
		return 0
	}
	rows := []map[string]any{}
	for _, row := range queryMaps("SELECT id, file_path, active, edition FROM app_releases WHERE platform=? ORDER BY id DESC", platform) {
		if edition != "" {
			e := asStr(row["edition"])
			if e == "" {
				e = "standard"
			}
			if e != edition {
				continue
			}
		}
		rows = append(rows, row)
	}
	if int64(len(rows)) <= keep {
		return 0
	}
	keepIDs := map[int64]bool{}
	// Staging may temporarily require live + candidate even when retention is one.
	for _, id := range newlyStaged {
		if id > 0 {
			keepIDs[id] = true
		}
	}
	for _, row := range rows {
		if asBool(row["active"]) {
			keepIDs[asInt(row["id"])] = true
		}
	}
	for _, row := range rows {
		if int64(len(keepIDs)) >= keep {
			break
		}
		keepIDs[asInt(row["id"])] = true
	}
	dir := updateReleasesDir(a)
	removed := 0
	for _, row := range rows {
		id := asInt(row["id"])
		if keepIDs[id] {
			continue
		}
		if execUpdate("DELETE FROM app_releases WHERE id = ? AND active = 0", id) > 0 {
			_ = os.Remove(filepath.Join(dir, filepath.Base(asStr(row["file_path"]))))
			removed++
		}
	}
	return removed
}

// ---------------------------------------------------------------- GitHub 自动更新

const (
	updateGHUA             = "SteamEYA-GH-Updater/1.0"
	updateGHAPIMaxBytes    = int64(8 << 20)
	updateGHProbeBatch     = 10
	updateGHProbeMaxBytes  = int64(64 << 10)
	updateGHBlockSeconds   = int64(24 * 3600)
	updateGHConfigKey      = "gh_update_config"
	updateGHStatusKey      = "gh_update_status"
	updateGHBlocksKey      = "gh_update_blocks"
	updateGHKeepKey        = "release_keep"
	updateGHProbeTimeout   = 6 * time.Second
	updateGHDownloadLimit  = 60 * time.Second
	updateGHEditionDefault = "standard"
)

var (
	updateGHOrderedEditions = []string{"standard", "nojiyu"}
	updateGHTagRe           = regexp.MustCompile(`^[vV]\d+(?:\.\d+)*$`)
	updateGHVersionNumRe    = regexp.MustCompile(`\d+`)
	updateGHNotesRe         = regexp.MustCompile(`\n{3,}`)
	updateGHRunMu           sync.Mutex
	updateGHProgressMu      sync.Mutex
	updateGHProgressData    = map[string]any{"active": false}
	errUpdateSourceSlow     = errors.New("下载超时")
)

// updateGHAsset 是一个已匹配到平台/形态的 GitHub Release 资产。
type updateGHAsset struct {
	Name     string
	URL      string
	Size     int64
	SHA256   string
	Platform string
	Edition  string
}

// updateGHRelease 是解析后的最新正式 Release。
type updateGHRelease struct {
	Tag     string
	Version string
	Notes   string
	Assets  map[string]map[string]updateGHAsset
	All     []map[string]any
}

type updateGHAPIAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Digest             string `json:"digest"`
}

type updateGHAPIRelease struct {
	TagName    string             `json:"tag_name"`
	Draft      bool               `json:"draft"`
	Prerelease bool               `json:"prerelease"`
	Body       string             `json:"body"`
	Assets     []updateGHAPIAsset `json:"assets"`
}

type updateGHSource struct {
	Label string
	URL   string
}

// ---------------------------------------------------------------- 通用小工具

func updateGHAnyList(items []string) []any {
	out := make([]any, 0, len(items))
	for _, s := range items {
		out = append(out, s)
	}
	return out
}

func updateGHNormStringList(v any) []string {
	out := []string{}
	switch x := v.(type) {
	case []string:
		for _, s := range x {
			if t := strings.TrimSpace(s); t != "" {
				out = append(out, t)
			}
		}
	case []any:
		for _, it := range x {
			if t := strings.TrimSpace(asStr(it)); t != "" {
				out = append(out, t)
			}
		}
	case string:
		for _, line := range strings.Split(x, "\n") {
			if t := strings.TrimSpace(line); t != "" {
				out = append(out, t)
			}
		}
	}
	return out
}

func updateGHNormPlatforms(v any) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, p := range updateGHNormStringList(v) {
		p = strings.ToLower(strings.TrimSpace(p))
		if updatePlatforms[p] && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		out = []string{"windows"}
	}
	return out
}

func updateGHPlatforms(cfg map[string]any) []string {
	return updateGHNormPlatforms(cfg["platforms"])
}

func updateGHClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 8 * time.Second}).DialContext,
			TLSHandshakeTimeout:   8 * time.Second,
			ResponseHeaderTimeout: timeout,
			IdleConnTimeout:       30 * time.Second,
		},
	}
}

func updateGHDigestSHA(digest string) string {
	d := strings.TrimSpace(digest)
	if len(d) >= 7 && strings.EqualFold(d[:7], "sha256:") {
		return d[7:]
	}
	return ""
}

// ---------------------------------------------------------------- 配置

func updateGHDefaultAssetRules() map[string]any {
	return map[string]any{
		"windows": map[string]any{
			"standard": map[string]any{
				"include": []any{"-win-x64-setup.exe"},
				"exclude": []any{"nojiyu"},
				"ext":     ".exe",
			},
			"nojiyu": map[string]any{
				"include": []any{"-win-x64-nojiyu-setup.exe"},
				"exclude": []any{},
				"ext":     ".exe",
			},
		},
		"android": map[string]any{
			"standard": map[string]any{
				"include": []any{".apk"},
				"exclude": []any{"nojiyu"},
				"ext":     ".apk",
			},
			"nojiyu": map[string]any{
				"include": []any{"nojiyu", ".apk"},
				"exclude": []any{},
				"ext":     ".apk",
			},
		},
	}
}

func updateGHDefaultConfig() map[string]any {
	return map[string]any{
		"enabled":   false,
		"interval":  int64(360),
		"keep":      int64(5),
		"repo":      "lanyyyd/shenmi",
		"mirrors":   []any{"https://gh.dayiu.cn"},
		"token":     "",
		"platforms": []any{"windows"},
		"assets":    updateGHDefaultAssetRules(),
	}
}

func updateGHNormRule(v any) map[string]any {
	m, _ := v.(map[string]any)
	return map[string]any{
		"include": updateGHAnyList(updateGHNormStringList(m["include"])),
		"exclude": updateGHAnyList(updateGHNormStringList(m["exclude"])),
		"ext":     strings.ToLower(strings.TrimSpace(asStr(m["ext"]))),
	}
}

// updateGHMergeRules 把 incoming（平台 -> 形态 -> 规则）合并到 base，缺失项沿用 base。
func updateGHMergeRules(base map[string]any, incoming any) map[string]any {
	out := map[string]any{}
	for k, v := range base {
		out[k] = v
	}
	m, ok := incoming.(map[string]any)
	if !ok {
		return out
	}
	for platform, pv := range m {
		pm, ok := pv.(map[string]any)
		if !ok {
			continue
		}
		merged := map[string]any{}
		if exist, ok := out[platform].(map[string]any); ok {
			for k, v := range exist {
				merged[k] = v
			}
		}
		for edition, ev := range pm {
			merged[edition] = updateGHNormRule(ev)
		}
		out[platform] = merged
	}
	return out
}

func updateGHConfig() map[string]any {
	def := updateGHDefaultConfig()
	cfg := def
	if raw := strings.TrimSpace(getSetting(updateGHConfigKey)); raw != "" {
		var stored map[string]any
		if json.Unmarshal([]byte(raw), &stored) == nil && stored != nil {
			for k := range def {
				v, ok := stored[k]
				if !ok {
					continue
				}
				if k == "assets" {
					prev, _ := cfg["assets"].(map[string]any)
					cfg["assets"] = updateGHMergeRules(prev, v)
					continue
				}
				cfg[k] = v
			}
		}
	}
	// 老配置缺少新字段时补默认值。
	baseAssets, _ := def["assets"].(map[string]any)
	curAssets, _ := cfg["assets"].(map[string]any)
	cfg["assets"] = updateGHMergeRules(baseAssets, curAssets)

	cfg["enabled"] = updateBool(cfg["enabled"])
	if n := asInt(cfg["interval"]); n >= 5 {
		cfg["interval"] = n
	} else {
		cfg["interval"] = int64(360)
	}
	if raw := strings.TrimSpace(getSetting(updateGHKeepKey)); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n >= 0 {
			cfg["keep"] = n
		}
	}
	cfg["mirrors"] = updateGHAnyList(updateGHNormStringList(cfg["mirrors"]))
	cfg["platforms"] = updateGHAnyList(updateGHNormPlatforms(cfg["platforms"]))
	cfg["token"] = strings.TrimSpace(asStr(cfg["token"]))
	repo := strings.Trim(strings.TrimSpace(asStr(cfg["repo"])), "/")
	if repo == "" {
		repo = "lanyyyd/shenmi"
	}
	cfg["repo"] = repo
	return cfg
}

func updateGHSave(payload map[string]any) map[string]any {
	cfg := updateGHConfig()
	if v, ok := payload["enabled"]; ok {
		cfg["enabled"] = updateBool(v)
	}
	if v, ok := payload["interval"]; ok {
		n := asInt(v)
		if n < 5 {
			n = 360
		}
		cfg["interval"] = n
	}
	if v, ok := payload["keep"]; ok {
		keep := asInt(v)
		if keep < 0 {
			keep = 5
		}
		cfg["keep"] = keep
		setSetting(updateGHKeepKey, strconv.FormatInt(keep, 10))
	}
	if v, ok := payload["repo"]; ok {
		repo := strings.Trim(strings.TrimSpace(asStr(v)), "/")
		if repo != "" {
			cfg["repo"] = repo
		}
	}
	if v, ok := payload["mirrors"]; ok {
		cfg["mirrors"] = updateGHAnyList(updateGHNormStringList(v))
	}
	if v, ok := payload["token"]; ok {
		token := strings.TrimSpace(asStr(v))
		// 前端不回显 token；留空或星号开头表示保持原值。
		if token != "" && !strings.HasPrefix(token, "*") {
			cfg["token"] = token
		}
	}
	if v, ok := payload["platforms"]; ok {
		cfg["platforms"] = updateGHAnyList(updateGHNormPlatforms(v))
	}
	if v, ok := payload["assets"]; ok {
		base, _ := cfg["assets"].(map[string]any)
		cfg["assets"] = updateGHMergeRules(base, v)
	}
	raw, _ := json.Marshal(cfg)
	setSetting(updateGHConfigKey, string(raw))
	return cfg
}

func updateGHPublicConfig(cfg map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range cfg {
		if k == "token" {
			continue
		}
		out[k] = v
	}
	out["hasToken"] = asStr(cfg["token"]) != ""
	return out
}

// ---------------------------------------------------------------- 运行状态 / 进度 / 拉黑

func updateGHStatus() map[string]any {
	out := map[string]any{}
	if raw := strings.TrimSpace(getSetting(updateGHStatusKey)); raw != "" {
		if json.Unmarshal([]byte(raw), &out) != nil || out == nil {
			out = map[string]any{}
		}
	}
	return out
}

func updateGHStatusPatch(patch map[string]any) map[string]any {
	st := updateGHStatus()
	for k, v := range patch {
		st[k] = v
	}
	st["updatedTs"] = nowMs()
	raw, _ := json.Marshal(st)
	setSetting(updateGHStatusKey, string(raw))
	return st
}

func updateGHLoadBlocks() map[string]int64 {
	now := nowMs()
	out := map[string]int64{}
	raw := strings.TrimSpace(getSetting(updateGHBlocksKey))
	if raw != "" {
		var data map[string]any
		if json.Unmarshal([]byte(raw), &data) == nil {
			for key, exp := range data {
				e := asInt(exp)
				if e > now {
					out[key] = e
				}
			}
		}
	}
	return out
}

func updateGHBlockSource(label, reason string) {
	if strings.TrimSpace(label) == "" {
		return
	}
	blocks := updateGHLoadBlocks()
	blocks[label] = nowMs() + updateGHBlockSeconds*1000
	raw, _ := json.Marshal(blocks)
	setSetting(updateGHBlocksKey, string(raw))
	log.Printf("下载源暂停使用 %d 小时：%s（%s）", updateGHBlockSeconds/3600, label, reason)
}

func updateGHProgressStart(version, asset string) {
	updateGHProgressMu.Lock()
	updateGHProgressData = map[string]any{
		"active": true, "version": version, "asset": asset, "source": "",
		"downloaded": int64(0), "total": int64(0), "percent": float64(0),
		"speed": int64(0), "startedTs": nowMs(),
	}
	updateGHProgressMu.Unlock()
}

func updateGHProgressSet(patch map[string]any) {
	updateGHProgressMu.Lock()
	for k, v := range patch {
		updateGHProgressData[k] = v
	}
	updateGHProgressMu.Unlock()
}

func updateGHProgressEnd() {
	updateGHProgressMu.Lock()
	updateGHProgressData["active"] = false
	updateGHProgressData["speed"] = int64(0)
	updateGHProgressMu.Unlock()
}

func updateGHProgressSnapshot() map[string]any {
	updateGHProgressMu.Lock()
	defer updateGHProgressMu.Unlock()
	out := map[string]any{}
	for k, v := range updateGHProgressData {
		out[k] = v
	}
	return out
}

// ---------------------------------------------------------------- GitHub API / 资产匹配

func updateGHFetchLatest(cfg map[string]any) (*updateGHRelease, error) {
	repo := strings.Trim(strings.TrimSpace(asStr(cfg["repo"])), "/")
	if repo == "" {
		return nil, fmt.Errorf("未配置 GitHub 仓库")
	}
	url := "https://api.github.com/repos/" + repo + "/releases?per_page=30"
	client := updateGHClient(20 * time.Second)
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", updateGHUA)
	if token := strings.TrimSpace(asStr(cfg["token"])); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求 GitHub 失败：%v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == 403 {
		return nil, fmt.Errorf("GitHub API 被限流（403），可在后台填写 GitHub Token 后重试")
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("GitHub API 返回 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, updateGHAPIMaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取 GitHub 响应失败：%v", err)
	}
	if int64(len(body)) > updateGHAPIMaxBytes {
		return nil, fmt.Errorf("GitHub API 响应过大")
	}
	var releases []updateGHAPIRelease
	if err := json.Unmarshal(body, &releases); err != nil {
		return nil, fmt.Errorf("GitHub API 返回格式异常")
	}
	platforms := updateGHPlatforms(cfg)
	rules, _ := cfg["assets"].(map[string]any)
	for _, rel := range releases {
		if rel.Draft || rel.Prerelease {
			continue
		}
		tag := strings.TrimSpace(rel.TagName)
		// 桌面端 tag 形如 v1.0.95；android-v* / server-* 一律跳过。
		if !updateGHTagRe.MatchString(tag) {
			continue
		}
		matched, all := updateGHMatchAssets(rel.Assets, rules, platforms)
		if len(matched) == 0 {
			continue
		}
		return &updateGHRelease{
			Tag:     tag,
			Version: strings.TrimLeft(tag, "vV"),
			Notes:   updateGHCleanNotes(rel.Body),
			Assets:  matched,
			All:     all,
		}, nil
	}
	return nil, fmt.Errorf("没有找到带安装包的正式 Release")
}

func updateGHMatchAssets(assets []updateGHAPIAsset, rules map[string]any, platforms []string) (map[string]map[string]updateGHAsset, []map[string]any) {
	matched := map[string]map[string]updateGHAsset{}
	all := make([]map[string]any, 0, len(assets))
	for _, a := range assets {
		all = append(all, map[string]any{
			"name":   a.Name,
			"size":   a.Size,
			"sha256": updateGHDigestSHA(a.Digest),
			"url":    a.BrowserDownloadURL,
		})
	}
	for _, platform := range platforms {
		pr, _ := rules[platform].(map[string]any)
		if pr == nil {
			continue
		}
		for _, edition := range updateGHOrderedEditions {
			rv, ok := pr[edition]
			if !ok {
				continue
			}
			include, exclude, ext := updateGHRuleParts(rv)
			bestScore := -1
			var best updateGHAPIAsset
			for _, a := range assets {
				name := strings.ToLower(a.Name)
				if a.BrowserDownloadURL == "" {
					continue
				}
				if ext != "" && !strings.HasSuffix(name, ext) {
					continue
				}
				excluded := false
				for _, ex := range exclude {
					if ex != "" && strings.Contains(name, strings.ToLower(ex)) {
						excluded = true
						break
					}
				}
				if excluded {
					continue
				}
				score := 0
				if len(include) > 0 {
					matchedAll := true
					for _, inc := range include {
						if !strings.Contains(name, strings.ToLower(inc)) {
							matchedAll = false
							break
						}
					}
					if !matchedAll {
						continue
					}
					score = 3
				}
				if score > bestScore {
					bestScore = score
					best = a
				}
			}
			if bestScore < 0 {
				continue
			}
			if matched[platform] == nil {
				matched[platform] = map[string]updateGHAsset{}
			}
			matched[platform][edition] = updateGHAsset{
				Name:     best.Name,
				URL:      best.BrowserDownloadURL,
				Size:     best.Size,
				SHA256:   updateGHDigestSHA(best.Digest),
				Platform: platform,
				Edition:  edition,
			}
		}
	}
	// 给资产列表补上匹配到的平台/形态，便于后台展示。
	for _, item := range all {
		for platform, eds := range matched {
			for edition, as := range eds {
				if strings.EqualFold(asStr(item["name"]), as.Name) {
					item["matched"] = true
					item["platform"] = platform
					item["edition"] = edition
				}
			}
		}
	}
	return matched, all
}

func updateGHRuleParts(v any) (include, exclude []string, ext string) {
	m, _ := v.(map[string]any)
	return updateGHNormStringList(m["include"]), updateGHNormStringList(m["exclude"]),
		strings.ToLower(strings.TrimSpace(asStr(m["ext"])))
}

func updateGHCleanNotes(body string) string {
	text := strings.TrimSpace(strings.ReplaceAll(body, "\r\n", "\n"))
	text = updateGHNotesRe.ReplaceAllString(text, "\n\n")
	return truncateRunes(text, 2000)
}

func updateGHPrimaryAsset(rel *updateGHRelease, cfg map[string]any) (updateGHAsset, bool) {
	for _, platform := range updateGHPlatforms(cfg) {
		if eds := rel.Assets[platform]; eds != nil {
			if a, ok := eds[updateGHEditionDefault]; ok {
				return a, true
			}
		}
	}
	for _, platform := range updateGHPlatforms(cfg) {
		for _, edition := range updateGHOrderedEditions {
			if a, ok := rel.Assets[platform][edition]; ok {
				return a, true
			}
		}
	}
	for _, eds := range rel.Assets {
		for _, a := range eds {
			return a, true
		}
	}
	return updateGHAsset{}, false
}

// ---------------------------------------------------------------- 镜像测速

func updateGHMirrorURL(mirror, url string) string {
	m := strings.TrimSpace(mirror)
	if m == "" {
		return url
	}
	if strings.Contains(m, "{url}") {
		return strings.ReplaceAll(m, "{url}", url)
	}
	return strings.TrimRight(m, "/") + "/" + url
}

func updateGHSources(assetURL string, cfg map[string]any) []updateGHSource {
	out := []updateGHSource{{Label: "GitHub 原站", URL: assetURL}}
	for _, m := range updateGHNormStringList(cfg["mirrors"]) {
		out = append(out, updateGHSource{Label: m, URL: updateGHMirrorURL(m, assetURL)})
	}
	return out
}

// updateGHProbeOne 返回单个源的延迟（毫秒）；不可用返回 false。总耗时不超过 updateGHProbeTimeout。
func updateGHProbeOne(url string) (int64, bool) {
	deadline := time.Now().Add(updateGHProbeTimeout)
	client := updateGHClient(updateGHProbeTimeout)
	start := time.Now()

	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err == nil {
		req.Header.Set("User-Agent", updateGHUA)
		if resp, err := client.Do(req); err == nil {
			_, _ = io.CopyN(io.Discard, resp.Body, 0)
			resp.Body.Close()
			if resp.StatusCode < 400 {
				cancel()
				return time.Since(start).Milliseconds(), true
			}
		}
	}
	cancel()

	if time.Until(deadline) <= 300*time.Millisecond {
		return 0, false
	}
	start = time.Now()
	ctx2, cancel2 := context.WithDeadline(context.Background(), deadline)
	defer cancel2()
	req2, err := http.NewRequestWithContext(ctx2, http.MethodGet, url, nil)
	if err != nil {
		return 0, false
	}
	req2.Header.Set("User-Agent", updateGHUA)
	req2.Header.Set("Range", "bytes=0-0")
	resp, err := client.Do(req2)
	if err != nil {
		return 0, false
	}
	defer resp.Body.Close()
	_, _ = io.CopyN(io.Discard, resp.Body, updateGHProbeMaxBytes)
	if resp.StatusCode < 400 {
		return time.Since(start).Milliseconds(), true
	}
	return 0, false
}

func updateGHProbeMirrors(assetURL string, cfg map[string]any) []map[string]any {
	items := updateGHSources(assetURL, cfg)
	if len(items) == 0 {
		return []map[string]any{}
	}
	if blocks := updateGHLoadBlocks(); len(blocks) > 0 {
		allowed := make([]updateGHSource, 0, len(items))
		for _, it := range items {
			if _, blocked := blocks[it.Label]; !blocked {
				allowed = append(allowed, it)
			}
		}
		// 全部源都在暂停期时仍全部尝试一次，避免完全无法下载。
		if len(allowed) > 0 {
			items = allowed
		}
	}
	results := make([]map[string]any, len(items))
	for start := 0; start < len(items); start += updateGHProbeBatch {
		end := start + updateGHProbeBatch
		if end > len(items) {
			end = len(items)
		}
		var wg sync.WaitGroup
		for i := start; i < end; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				ms, ok := updateGHProbeOne(items[i].URL)
				var val any
				if ok {
					val = ms
				}
				results[i] = map[string]any{"label": items[i].Label, "url": items[i].URL, "ms": val}
			}(i)
		}
		wg.Wait()
	}
	sort.SliceStable(results, func(i, j int) bool {
		mi, mj := results[i]["ms"], results[j]["ms"]
		ni, nj := mi == nil, mj == nil
		if ni != nj {
			return !ni
		}
		if ni {
			return false
		}
		return asInt(mi) < asInt(mj)
	})
	return results
}

// ---------------------------------------------------------------- 下载 / 落库

func updateGHSaveAsset(a *App, src string, asset updateGHAsset) (string, int64, string, error) {
	ext := strings.ToLower(filepath.Ext(asset.Name))
	if len(ext) > 12 {
		ext = ext[:12]
	}
	if ext == "" {
		if asset.Platform == "android" {
			ext = ".apk"
		} else {
			ext = ".exe"
		}
	}
	dir := updateReleasesDir(a)
	name := fmt.Sprintf("%d-%s%s", nowMs(), updateTokenName(6), ext)
	dest := filepath.Join(dir, name)
	tmp := dest + ".part"

	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return "", 0, "", fmt.Errorf("创建临时文件失败：%v", err)
	}
	success := false
	defer func() {
		if !success {
			_ = out.Close()
			_ = os.Remove(tmp)
		}
	}()

	deadline := time.Now().Add(updateGHDownloadLimit)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()

	client := updateGHClient(0)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return "", 0, "", err
	}
	req.Header.Set("User-Agent", updateGHUA)
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", 0, "", errUpdateSourceSlow
		}
		return "", 0, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", 0, "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if ct := strings.ToLower(resp.Header.Get("Content-Type")); strings.Contains(ct, "text/html") {
		return "", 0, "", fmt.Errorf("返回的是网页而不是安装包")
	}
	total := resp.ContentLength
	if total <= 0 {
		total = asset.Size
	}
	updateGHProgressSet(map[string]any{
		"downloaded": int64(0), "total": total, "percent": float64(0), "speed": int64(0),
	})

	h := sha256.New()
	buf := make([]byte, 256*1024)
	var written int64
	lastT := time.Now()
	lastWritten := int64(0)
	var speed float64

	for {
		if time.Now().After(deadline) {
			return "", 0, "", errUpdateSourceSlow
		}
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > int64(updateMaxInstaller) {
				return "", 0, "", fmt.Errorf("安装包超过 500MB")
			}
			if _, werr := out.Write(buf[:n]); werr != nil {
				return "", 0, "", werr
			}
			h.Write(buf[:n])
			now := time.Now()
			if now.Sub(lastT) >= 500*time.Millisecond {
				inst := float64(written-lastWritten) / now.Sub(lastT).Seconds()
				if speed <= 0 {
					speed = inst
				} else {
					speed = speed*0.6 + inst*0.4
				}
				lastT, lastWritten = now, written
				pct := float64(0)
				if total > 0 {
					pct = float64(written) * 100 / float64(total)
					pct = float64(int(pct*10+0.5)) / 10
				}
				updateGHProgressSet(map[string]any{
					"downloaded": written, "speed": int64(speed), "percent": pct,
				})
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			if ctx.Err() != nil {
				return "", 0, "", errUpdateSourceSlow
			}
			return "", 0, "", rerr
		}
	}

	if err := out.Close(); err != nil {
		return "", 0, "", err
	}
	if written == 0 {
		return "", 0, "", fmt.Errorf("安装包为空")
	}
	if asset.Size > 0 && written != asset.Size {
		return "", 0, "", fmt.Errorf("文件大小不符（%d/%d）", written, asset.Size)
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if asset.SHA256 != "" && !strings.EqualFold(sum, asset.SHA256) {
		return "", 0, "", fmt.Errorf("SHA-256 校验失败")
	}
	if _, statErr := os.Stat(dest); statErr == nil {
		return "", 0, "", fmt.Errorf("目标文件已存在，拒绝覆盖")
	}
	if err := os.Rename(tmp, dest); err != nil {
		return "", 0, "", fmt.Errorf("保存安装包失败：%v", err)
	}
	success = true
	return name, written, sum, nil
}

func updateGHVersionParts(v string) []int64 {
	nums := updateGHVersionNumRe.FindAllString(v, -1)
	parts := make([]int64, 0, 4)
	for i, s := range nums {
		if i >= 4 {
			break
		}
		n, _ := strconv.ParseInt(s, 10, 64)
		parts = append(parts, n)
	}
	if len(parts) == 0 {
		parts = []int64{0}
	}
	return parts
}

// updateGHCompareVersion 语义与 Python 的 _vtuple 比较一致：逐段比较，前缀相同则短版本更小。
func updateGHCompareVersion(a, b string) int {
	pa, pb := updateGHVersionParts(a), updateGHVersionParts(b)
	n := len(pa)
	if len(pb) < n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		if pa[i] < pb[i] {
			return -1
		}
		if pa[i] > pb[i] {
			return 1
		}
	}
	if len(pa) < len(pb) {
		return -1
	}
	if len(pa) > len(pb) {
		return 1
	}
	return 0
}

func updateGHPublishEdition(a *App, platform, edition string, asset updateGHAsset, latest *updateGHRelease, cfg map[string]any, force bool) (map[string]any, error) {
	dir := updateReleasesDir(a)
	row := queryMap(`SELECT version, file_path FROM app_releases WHERE platform = ? AND active = 1
		AND COALESCE(edition, 'standard') = ? ORDER BY id DESC LIMIT 1`, platform, edition)
	curVersion, curPath := "", ""
	if row != nil {
		curVersion = asStr(row["version"])
		curPath = asStr(row["file_path"])
	}
	fileOK := false
	if curPath != "" {
		if st, err := os.Stat(filepath.Join(dir, filepath.Base(curPath))); err == nil && !st.IsDir() {
			fileOK = true
		}
	}
	cmp := updateGHCompareVersion(latest.Version, curVersion)
	if !force && cmp == 0 && fileOK {
		return map[string]any{
			"edition": edition, "platform": platform, "skipped": true,
			"msg": fmt.Sprintf("%s 已是最新版本 %s", edition, latest.Version),
		}, nil
	}
	if cmp < 0 {
		return map[string]any{
			"edition": edition, "platform": platform, "skipped": true,
			"msg": fmt.Sprintf("%s 的 GitHub 版本 %s 低于当前下发 %s，已跳过", edition, latest.Version, curVersion),
		}, nil
	}

	started := time.Now()
	updateGHProgressStart(latest.Version, asset.Name)
	probed := updateGHProbeMirrors(asset.URL, cfg)
	var saved, sha, source string
	var written int64
	errs := []string{}
	for _, p := range probed {
		label := asStr(p["label"])
		if p["ms"] == nil {
			errs = append(errs, label+" 不可达")
			continue
		}
		updateGHProgressSet(map[string]any{
			"source": label, "downloaded": int64(0), "percent": float64(0), "speed": int64(0),
		})
		name, n, sum, err := updateGHSaveAsset(a, asStr(p["url"]), asset)
		if err != nil {
			if errors.Is(err, errUpdateSourceSlow) {
				updateGHBlockSource(label, err.Error())
			}
			errs = append(errs, label+"："+err.Error())
			continue
		}
		saved, written, sha, source = name, n, sum, label
		break
	}
	updateGHProgressEnd()
	elapsed := time.Since(started).Milliseconds()
	if saved == "" {
		limit := len(errs)
		if limit > 4 {
			limit = 4
		}
		return nil, fmt.Errorf("全部下载源均失败：%s", strings.Join(errs[:limit], "；"))
	}

	execUpdate("UPDATE app_releases SET active = 0 WHERE platform = ? AND COALESCE(edition, 'standard') = ?", platform, edition)
	rid := execSQL(`INSERT INTO app_releases (version, notes, file_path, file_name, file_size, sha256,
		platform, edition, active, created_at) VALUES (?,?,?,?,?,?,?,?,1,?)`,
		latest.Version, latest.Notes, "/uploads/releases/"+saved, asset.Name, written, sha, platform, edition, nowMs())
	updatePruneVersions(a, platform, edition)

	return map[string]any{
		"edition": edition, "platform": platform, "skipped": false,
		"version": latest.Version, "id": rid, "asset": asset.Name,
		"source": source, "size": written, "downloaded": written,
		"sha256": sha, "elapsedMs": elapsed, "mirrors": probed,
	}, nil
}

func updateGHMirrorPairs(v any) []map[string]any {
	list, ok := v.([]map[string]any)
	if !ok {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(list))
	for _, m := range list {
		out = append(out, map[string]any{"label": asStr(m["label"]), "ms": m["ms"]})
	}
	return out
}

func updateGHRunOnce(a *App, force bool) (result map[string]any) {
	if !updateGHRunMu.TryLock() {
		return map[string]any{"ok": false, "msg": "已有检查在进行中"}
	}
	defer updateGHRunMu.Unlock()

	started := time.Now()
	cfg := updateGHConfig()
	updateGHStatusPatch(map[string]any{
		"lastCheckTs": nowMs(),
		"lastResult":  "checking",
		"message":     "正在检查 GitHub Release…",
	})
	defer func() {
		if r := recover(); r != nil {
			updateGHProgressEnd()
			msg := fmt.Sprintf("更新过程异常：%v", r)
			updateGHStatusPatch(map[string]any{"lastResult": "error", "message": msg})
			result = map[string]any{"ok": false, "msg": msg}
		}
	}()

	latest, err := updateGHFetchLatest(cfg)
	if err != nil {
		updateGHStatusPatch(map[string]any{"lastResult": "error", "message": err.Error()})
		return map[string]any{"ok": false, "msg": err.Error()}
	}

	platforms := updateGHPlatforms(cfg)
	results := []map[string]any{}
	errs := []string{}
	for _, platform := range platforms {
		eds, ok := latest.Assets[platform]
		if !ok {
			continue
		}
		for _, edition := range updateGHOrderedEditions {
			asset, ok := eds[edition]
			if !ok {
				continue
			}
			res, err := updateGHPublishEdition(a, platform, edition, asset, latest, cfg, force)
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s/%s: %v", platform, edition, err))
				continue
			}
			results = append(results, res)
		}
	}
	if len(results) == 0 && len(errs) > 0 {
		msg := strings.Join(errs, "；")
		updateGHStatusPatch(map[string]any{"lastResult": "error", "message": msg})
		return map[string]any{"ok": false, "msg": msg}
	}

	done := []map[string]any{}
	skipped := []map[string]any{}
	for _, r := range results {
		if updateBool(r["skipped"]) {
			skipped = append(skipped, r)
		} else {
			done = append(done, r)
		}
	}
	parts := []string{}
	for _, r := range done {
		parts = append(parts, fmt.Sprintf("已更新 %s → %s（来源：%s）",
			asStr(r["edition"]), asStr(r["version"]), asStr(r["source"])))
	}
	for _, r := range skipped {
		parts = append(parts, asStr(r["msg"]))
	}
	if len(errs) > 0 {
		parts = append(parts, "失败："+strings.Join(errs, "；"))
	}
	if len(parts) == 0 {
		parts = append(parts, "没有可下发的安装包")
	}
	msg := strings.Join(parts, "；")

	main := map[string]any{}
	for _, r := range done {
		if asStr(r["edition"]) == updateGHEditionDefault {
			main = r
			break
		}
	}
	if len(main) == 0 && len(done) > 0 {
		main = done[0]
	}

	lastResult := "ok"
	if len(errs) > 0 && len(done) == 0 {
		lastResult = "error"
	}
	updateGHStatusPatch(map[string]any{
		"lastResult": lastResult,
		"message":    msg,
		"version":    latest.Version,
		"tag":        latest.Tag,
		"asset":      asStr(main["asset"]),
		"source":     asStr(main["source"]),
		"releaseId":  asInt(main["id"]),
		"editions":   results,
		"mirrors":    updateGHMirrorPairs(main["mirrors"]),
	})

	totalBytes := int64(0)
	for _, r := range done {
		totalBytes += asInt(r["downloaded"])
	}
	return map[string]any{
		"ok":         len(errs) == 0,
		"msg":        msg,
		"version":    latest.Version,
		"tag":        latest.Tag,
		"id":         asInt(main["id"]),
		"asset":      asStr(main["asset"]),
		"source":     asStr(main["source"]),
		"sha256":     asStr(main["sha256"]),
		"downloaded": totalBytes,
		"elapsedMs":  time.Since(started).Milliseconds(),
		"editions":   results,
		"errors":     errs,
	}
}

func registerUpdateRoutes(a *App) {
	a.mux.HandleFunc("GET /api/update/public/latest", func(w http.ResponseWriter, r *http.Request) {
		p := updateNormPlatform(r.URL.Query().Get("platform"))
		e := updateNormEdition(r.URL.Query().Get("edition"))
		row := queryMap(`SELECT id, version, file_name, file_size FROM app_releases
			WHERE active = 1 AND platform = ? AND COALESCE(edition, 'standard') = ?
			ORDER BY id DESC LIMIT 1`, p, e)
		if row == nil {
			okJSON(w, map[string]any{"ok": true, "available": false, "platform": p, "edition": e})
			return
		}
		okJSON(w, map[string]any{
			"ok": true, "available": true, "platform": p, "edition": e,
			"version":  asStr(row["version"]),
			"fileName": asStr(row["file_name"]),
			"fileSize": asInt(row["file_size"]),
			"url":      "/api/update/download/" + strconv.FormatInt(asInt(row["id"]), 10),
		})
	})

	a.mux.HandleFunc("GET /api/update/latest", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireUser(w, r); !ok {
			return
		}
		p := updateNormPlatform(r.URL.Query().Get("platform"))
		e := updateNormEdition(r.URL.Query().Get("edition"))
		row := queryMap(`SELECT * FROM app_releases WHERE active = 1 AND platform = ?
			AND COALESCE(edition, 'standard') = ? ORDER BY id DESC LIMIT 1`, p, e)
		if row == nil {
			okJSON(w, map[string]any{"ok": true, "available": false, "platform": p, "edition": e})
			return
		}
		out := updateReleaseOut(row)
		out["ok"] = true
		out["available"] = true
		out["platform"] = p
		out["edition"] = e
		okJSON(w, out)
	})

	a.mux.HandleFunc("GET /api/update/download/{rid}", func(w http.ResponseWriter, r *http.Request) {
		rid := parseIntSafe(r.PathValue("rid"))
		row := queryMap("SELECT * FROM app_releases WHERE id = ?", rid)
		if row == nil {
			fail(w, 404, "版本不存在")
			return
		}
		name := filepath.Base(asStr(row["file_path"]))
		path := filepath.Join(updateReleasesDir(a), name)
		st, err := os.Stat(path)
		if err != nil || st.IsDir() {
			fail(w, 404, "安装包文件缺失")
			return
		}
		execUpdate("UPDATE app_releases SET download_count = download_count + 1 WHERE id = ?", rid)
		display := asStr(row["file_name"])
		if display == "" {
			display = name
		}
		display = strings.NewReplacer("\"", "", "\r", "", "\n", "").Replace(display)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment; filename=\""+display+"\"")
		http.ServeFile(w, r, path)
	})

	// ---------- 管理侧 ----------
	a.mux.HandleFunc("GET /api/admin/releases", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		platform := strings.TrimSpace(r.URL.Query().Get("platform"))
		edition := strings.TrimSpace(r.URL.Query().Get("edition"))
		rows := []map[string]any{}
		if platform != "" {
			rows = queryMaps("SELECT * FROM app_releases WHERE platform = ? ORDER BY id DESC", updateNormPlatform(platform))
			if edition != "" {
				e := updateNormEdition(edition)
				filtered := rows[:0]
				for _, row := range rows {
					re := asStr(row["edition"])
					if re == "" {
						re = "standard"
					}
					if re == e {
						filtered = append(filtered, row)
					}
				}
				rows = filtered
			}
		} else {
			rows = queryMaps("SELECT * FROM app_releases ORDER BY id DESC")
		}
		out := []map[string]any{}
		for _, row := range rows {
			out = append(out, updateReleaseOut(row))
		}
		okJSON(w, map[string]any{"ok": true, "releases": out})
	})

	// Normal uploads atomically become current as soon as the file and row are saved.
	// The old QA2 /stage URL is retained only for old cached pages; the current
	// admin UI never uses it and does not need a second activation.
	uploadRelease := func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		if err := r.ParseMultipartForm(16 << 20); err != nil {
			fail(w, 400, "上传失败：无法解析文件")
			return
		}
		defer r.MultipartForm.RemoveAll()
		file, hdr, err := r.FormFile("file")
		if err != nil {
			fail(w, 400, "请选择安装包文件")
			return
		}
		defer file.Close()
		version := strings.TrimSpace(r.FormValue("version"))
		if version == "" {
			fail(w, 400, "请填写版本号")
			return
		}
		notes := r.FormValue("notes")
		rawPlatform := strings.ToLower(strings.TrimSpace(r.FormValue("platform")))
		if rawPlatform != "" && !updatePlatforms[rawPlatform] {
			fail(w, 400, "不支持的客户端平台")
			return
		}
		p := updateNormPlatform(rawPlatform)
		e := "standard"
		if p == "windows" {
			rawEdition := strings.ToLower(strings.TrimSpace(r.FormValue("edition")))
			if rawEdition != "" && !updateEditions[rawEdition] {
				fail(w, 400, "不支持的电脑端版本分类")
				return
			}
			e = updateNormEdition(rawEdition)
		}
		if hdr.Size > updateMaxInstaller {
			fail(w, 413, "安装包超过 500MB")
			return
		}
		rawName := hdr.Filename
		ext := strings.ToLower(filepath.Ext(rawName))
		expectedExt := ".exe"
		if p == "android" {
			expectedExt = ".apk"
		}
		if ext != expectedExt {
			fail(w, 400, "当前平台仅支持 "+expectedExt+" 安装包")
			return
		}
		name := fmt.Sprintf("%d-%s%s", nowMs(), updateTokenName(6), ext)
		dir := updateReleasesDir(a)
		dest := filepath.Join(dir, name)
		out, err := os.Create(dest)
		if err != nil {
			fail(w, 500, "保存安装包失败")
			return
		}
		h := sha256.New()
		size, err := io.Copy(io.MultiWriter(out, h), file)
		cerr := out.Close()
		if err != nil || cerr != nil {
			_ = os.Remove(dest)
			fail(w, 500, "保存安装包失败")
			return
		}
		if size == 0 {
			_ = os.Remove(dest)
			fail(w, 400, "安装包为空")
			return
		}
		if size > updateMaxInstaller {
			_ = os.Remove(dest)
			fail(w, 413, "安装包超过 500MB")
			return
		}
		sha := hex.EncodeToString(h.Sum(nil))

		active := r.URL.Path != "/api/admin/releases/stage"
		// Existing clients past and present may omit the flag; publish-on-upload is default.
		if raw := strings.TrimSpace(r.FormValue("activate")); raw != "" {
			flag, ferr := strconv.ParseBool(raw)
			if ferr != nil {
				_ = os.Remove(dest)
				fail(w, 400, "activate 必须为布尔值")
				return
			}
			active = active && flag
		}
		tx, err := db.Begin()
		if err != nil {
			_ = os.Remove(dest)
			fail(w, 500, "版本未保存，请重试")
			return
		}
		defer tx.Rollback()
		if active {
			_, err = tx.Exec("UPDATE app_releases SET active = 0 WHERE platform = ? AND COALESCE(edition, 'standard') = ?", p, e)
		}
		var rid int64
		if err == nil {
			res, e2 := tx.Exec(`INSERT INTO app_releases (version, notes, file_path, file_name, file_size, sha256,
    platform, edition, active, created_at) VALUES (?,?,?,?,?,?,?,?,?,?)`, version, notes, "/uploads/releases/"+name, rawName, size, sha, p, e, active, nowMs())
			err = e2
			if err == nil {
				rid, err = res.LastInsertId()
			}
		}
		if err == nil {
			err = tx.Commit()
		}
		if err != nil {
			_ = os.Remove(dest)
			fail(w, 500, "版本未保存，当前下发版本未更改")
			return
		}
		updatePruneVersions(a, p, e, rid)
		okJSON(w, map[string]any{"ok": true, "id": rid, "platform": p, "edition": e, "active": active})
	}
	a.mux.HandleFunc("POST /api/admin/releases", uploadRelease)
	a.mux.HandleFunc("POST /api/admin/releases/stage", uploadRelease)

	a.mux.HandleFunc("POST /api/admin/releases/activate", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		rid := asInt(body["id"])
		row := queryMap("SELECT id, platform, edition FROM app_releases WHERE id = ?", rid)
		if row == nil {
			fail(w, 404, "版本不存在")
			return
		}
		p := updateNormPlatform(asStr(row["platform"]))
		e := updateNormEdition(asStr(row["edition"]))
		// One SQLite statement, with an existence check inside the same write.
		// A concurrent deletion must not clear the live slot.
		if execUpdate(`UPDATE app_releases SET active = CASE WHEN id=? THEN 1 ELSE 0 END
   WHERE platform=? AND COALESCE(edition,'standard')=? AND EXISTS (SELECT 1 FROM app_releases WHERE id=?)`, rid, p, e, rid) == 0 {
			fail(w, 409, "版本状态已变化，请刷新后重试")
			return
		}
		updatePruneVersions(a, p, e)
		okJSON(w, map[string]any{"ok": true, "platform": p, "edition": e})
	})

	a.mux.HandleFunc("POST /api/admin/releases/update", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		rid := asInt(body["id"])
		if queryMap("SELECT id FROM app_releases WHERE id = ?", rid) == nil {
			fail(w, 404, "版本不存在")
			return
		}
		notes, exists := body["notes"]
		if !exists {
			fail(w, 400, "缺少更新内容")
			return
		}
		execUpdate("UPDATE app_releases SET notes = ? WHERE id = ?", truncateRunes(asStr(notes), 5000), rid)
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("DELETE /api/admin/releases/{rid}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		rid := parseIntSafe(r.PathValue("rid"))
		row := queryMap("SELECT * FROM app_releases WHERE id = ?", rid)
		if row == nil {
			fail(w, 404, "版本不存在")
			return
		}
		_ = os.Remove(filepath.Join(updateReleasesDir(a), filepath.Base(asStr(row["file_path"]))))
		execUpdate("DELETE FROM app_releases WHERE id = ?", rid)
		okJSON(w, map[string]any{"ok": true})
	})

	// ---------- GitHub 自动更新 ----------
	a.mux.HandleFunc("GET /api/admin/gh-update", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		cfg := updateGHConfig()
		okJSON(w, map[string]any{
			"ok":       true,
			"config":   updateGHPublicConfig(cfg),
			"status":   updateGHStatus(),
			"progress": updateGHProgressSnapshot(),
		})
	})

	a.mux.HandleFunc("POST /api/admin/gh-update/config", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		cfg := updateGHSave(body)
		okJSON(w, map[string]any{"ok": true, "config": updateGHPublicConfig(cfg)})
	})

	a.mux.HandleFunc("POST /api/admin/gh-update/run", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		okJSON(w, updateGHRunOnce(a, updateBool(body["force"])))
	})

	a.mux.HandleFunc("GET /api/admin/gh-update/probe", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		cfg := updateGHConfig()
		latest, err := updateGHFetchLatest(cfg)
		if err != nil {
			okJSON(w, map[string]any{"ok": false, "msg": "获取 Release 失败：" + err.Error()})
			return
		}
		asset, ok := updateGHPrimaryAsset(latest, cfg)
		if !ok {
			okJSON(w, map[string]any{"ok": false, "msg": "Release 中没有安装包"})
			return
		}
		probed := updateGHProbeMirrors(asset.URL, cfg)
		okJSON(w, map[string]any{
			"ok":       true,
			"tag":      latest.Tag,
			"version":  latest.Version,
			"asset":    asset.Name,
			"size":     asset.Size,
			"sha256":   asset.SHA256,
			"platform": asset.Platform,
			"edition":  asset.Edition,
			"assets":   latest.All,
			"mirrors":  probed,
			"blocked":  updateGHLoadBlocks(),
		})
	})
}
