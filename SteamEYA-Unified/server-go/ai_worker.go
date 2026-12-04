package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ============================================================ AI 配图后台 worker
// 对应 Python 端 aigen.py 的 process_job / _worker / start_worker。
//
// 流程：新建店铺/菜品（无图）→ 入队 ai_image_jobs → 本 worker 轮询 → 生成提示词
// → 调 OpenAI 兼容 /images/generations → 落盘 /uploads/eat → 回写业务表与任务状态。
//
// 设计要点：
// - 只有单个常驻 goroutine，天然串行，避免同时打爆生图接口；
// - 更新任务状态时尽量带 status 条件，保证后台「重试/取消」能生效；
// - 任何异常都只记日志，绝不让进程 panic。

const (
	aiImagePollInterval = 2500 * time.Millisecond
	aiImageMaxAttempts  = 3 // 首次 + 2 次重试（与 Python 默认 retry_max=2 等价）
)

var aiImageWorkerOnce sync.Once

// startAIImageWorker 启动一次全局的 AI 配图 worker（幂等）。
func startAIImageWorker(a *App) {
	aiImageWorkerOnce.Do(func() {
		// 进程重启后，把卡在 running 的任务放回队列，避免永远挂起。
		execUpdate("UPDATE ai_image_jobs SET status = 'queued' WHERE status = 'running'")
		go func() {
			log.Printf("AI 配图 worker 已启动")
			ticker := time.NewTicker(aiImagePollInterval)
			defer ticker.Stop()
			for range ticker.C {
				aiImageWorkerTick(a)
			}
		}()
	})
}

// aiImageWorkerTick 取一条到期的 queued 任务并处理。
func aiImageWorkerTick(a *App) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("AI 配图 worker 异常: %v", r)
		}
	}()
	if !aiImageReady() {
		return
	}
	cfg := aiImageGetConfig()
	limit := int64(50)
	if v, ok := cfg["daily_limit"]; ok && v != nil {
		limit = asInt(v)
	}
	if aiTodayDone() >= limit {
		return
	}
	// 失败重试的退避：updated_at + attempts * retry_backoff_sec 到期后才重新取。
	backoff := int64(aiFloatOr(cfg["retry_backoff_sec"], 0))
	if backoff < 0 {
		backoff = 0
	}
	job := queryMap("SELECT * FROM ai_image_jobs WHERE status = 'queued' "+
		"AND COALESCE(updated_at, created_at, 0) + COALESCE(attempts, 0) * ? <= ? ORDER BY id ASC LIMIT 1",
		backoff*1000, aiNow())
	if job == nil {
		return
	}
	aiProcessImageJob(a, job)
}

// aiProcessImageJob 处理单条配图任务。
func aiProcessImageJob(a *App, job map[string]any) {
	jobID := asInt(job["id"])
	kind := asStr(job["kind"])
	if kind != "store" && kind != "dish" {
		aiSetJob(jobID, map[string]any{"status": "failed", "error": "未知的配图类型", "finished_at": aiNow()})
		return
	}
	targetID := asInt(job["target_id"])
	row := aiTargetRow(kind, targetID)
	if row == nil {
		aiSetJob(jobID, map[string]any{"status": "failed", "error": "对象已删除", "finished_at": aiNow()})
		return
	}
	mode := aiRV(job, "mode", "auto")
	if mode == "" {
		mode = "auto"
	}
	oldImage := strings.TrimSpace(aiRV(row, "image", ""))
	if mode != "regen" && oldImage != "" {
		aiSetJob(jobID, map[string]any{"status": "canceled", "error": "已有图片，跳过", "finished_at": aiNow()})
		aiSetTargetStatus(kind, targetID, "ok", "")
		return
	}

	// 认领任务：只有仍是 queued 才置 running，避免覆盖后台并发取消/重试。
	if execUpdate("UPDATE ai_image_jobs SET status = 'running', updated_at = ? WHERE id = ? AND status = 'queued'",
		aiNow(), jobID) == 0 {
		return
	}
	aiSetTargetStatus(kind, targetID, "running", "")

	if err := aiRunImageJob(a, jobID, kind, targetID, row, job, mode, oldImage); err != nil {
		attempts := asInt(job["attempts"]) + 1
		msg := aiClipErr(err.Error())
		if attempts < aiImageMaxAttempts {
			aiSetJob(jobID, map[string]any{"status": "queued", "attempts": attempts, "error": msg})
			aiSetTargetStatus(kind, targetID, "queued", msg)
			log.Printf("AI 配图失败，稍后重试（%d/%d）%s#%d：%s", attempts, aiImageMaxAttempts, kind, targetID, msg)
		} else {
			aiSetJob(jobID, map[string]any{
				"status": "failed", "attempts": attempts, "error": msg, "finished_at": aiNow(),
			})
			aiSetTargetStatus(kind, targetID, "failed", msg)
			log.Printf("AI 配图最终失败 %s#%d：%s", kind, targetID, msg)
		}
	}
}

// aiRunImageJob 生成提示词、调用生图接口、落盘并回写。返回 error 表示失败需重试。
func aiRunImageJob(a *App, jobID int64, kind string, targetID int64, row, job map[string]any,
	mode, oldImage string) error {

	prompt := aiBuildPrompt(kind, row)
	if strings.TrimSpace(prompt) == "" {
		return fmt.Errorf("提示词为空")
	}
	if extra := strings.TrimSpace(aiRV(job, "extra_prompt", "")); extra != "" {
		// 用户补充的提示词追加在原有提示词后面
		prompt = aiCleanPrompt(prompt + ", " + extra)
	}

	cfg := aiImageGetConfig()
	size := ""
	if kind == "store" {
		size = asStr(cfg["store_size"])
	} else {
		size = asStr(cfg["dish_size"])
	}
	if strings.TrimSpace(size) == "" {
		size = asStr(cfg["size"])
	}
	if strings.TrimSpace(size) == "" {
		size = "1024x1024"
	}

	raw, err := aiGenerateImage(prompt, size)
	if err != nil {
		return err
	}

	// 出图期间管理员可能已取消：取消后不再写回业务表（图片文件留作孤儿，可忽略）。
	cur := queryMap("SELECT status FROM ai_image_jobs WHERE id = ?", jobID)
	if cur == nil || asStr(cur["status"]) == "canceled" {
		return nil
	}
	url, err := a.aiSaveImage(raw)
	if err != nil {
		return err
	}

	// 条件更新任务为成功：若期间被取消/重试，则放弃回写业务表。
	ok := execUpdate("UPDATE ai_image_jobs SET status = 'ok', prompt = ?, image_url = ?, error = '', "+
		"finished_at = ?, updated_at = ? WHERE id = ? AND status = 'running'",
		prompt, url, aiNow(), aiNow(), jobID)
	if ok == 0 {
		return nil
	}

	table := "eat_dishes"
	if kind == "store" {
		table = "eat_stores"
	}
	execUpdate("UPDATE "+table+" SET image = ?, image_status = 'ok', image_source = 'ai', "+
		"image_error = '', image_generated_at = ? WHERE id = ?", url, aiNow(), targetID)
	log.Printf("AI 配图完成 %s#%d", kind, targetID)

	if mode == "regen" && oldImage != "" {
		aiDeleteOldImage(a, oldImage, url)
	}
	return nil
}

// aiBuildPrompt 组装提示词：优先文本模型，失败时用内置模板兜底。
func aiBuildPrompt(kind string, row map[string]any) string {
	ctx := aiPromptContext(kind, row)
	cfg := aiImageGetConfig()
	userMsg := aiFormatTemplate(asStr(cfg["prompt_template"]), ctx)
	if prompt := aiAskTextModel(userMsg); prompt != "" {
		extras := make([]string, 0, 3)
		for _, k := range []string{"style_suffix", "extra_prompt", "negative_prompt"} {
			if v := asStr(cfg[k]); v != "" {
				extras = append(extras, v)
			}
		}
		if len(extras) > 0 {
			prompt = aiCleanPrompt(prompt + ", " + strings.Join(extras, ", "))
		}
		return prompt
	}
	return aiFallbackPrompt(kind, ctx)
}

// aiSetJob 按字段更新一条任务（自动带上 updated_at）。
func aiSetJob(jobID int64, fields map[string]any) {
	if jobID == 0 || len(fields) == 0 {
		return
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys)+1)
	args := make([]any, 0, len(keys)+1)
	for _, k := range keys {
		parts = append(parts, k+" = ?")
		args = append(args, fields[k])
	}
	parts = append(parts, "updated_at = ?")
	args = append(args, aiNow())
	args = append(args, jobID)
	execUpdate("UPDATE ai_image_jobs SET "+strings.Join(parts, ", ")+" WHERE id = ?", args...)
}

// aiDeleteOldImage 重新生图成功后删除旧图：只删 /uploads/ 下的本地文件。
func aiDeleteOldImage(a *App, oldURL, keepURL string) {
	u := strings.TrimSpace(oldURL)
	if u == "" || u == keepURL || !strings.HasPrefix(u, "/uploads/") {
		return
	}
	root, err := filepath.Abs(a.cfg.UploadDir)
	if err != nil {
		return
	}
	p, err := filepath.Abs(filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(u, "/uploads/"))))
	if err != nil {
		return
	}
	if p == root || !strings.HasPrefix(p, root+string(os.PathSeparator)) {
		log.Printf("旧图路径越界，已跳过：%s", u)
		return
	}
	if err := os.Remove(p); err == nil {
		log.Printf("已删除旧配图：%s", u)
	}
}
