package engine

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// 原始响应归档：轮次结束把平台原始 records JSON gzip 写盘至
// raw/{platform}/{域名}/{history_id}.json.gz，库内只存指针（raw_path/raw_size/raw_sha256）。
// 归档目录默认为数据库同目录的 raw/ 子目录。

// archiveRaw 把原始 records 归档并回写指针；records 为平台原始 JSON（未提取）。
// rawDir 为空则不归档。任何失败仅记日志，不影响查询主流程。
func (e *Engine) archiveRaw(historyID int64, platform, domain string, records []json.RawMessage) {
	if e.rawDir == "" {
		return
	}
	// records 可能为空（如"预检命中 N 但 scroll 返回空"的矛盾轮次）——
	// 归档页面级空响应同样有排查价值，照常写盘。
	if records == nil {
		records = []json.RawMessage{}
	}
	safeDomain := sanitizeFilename(domain)
	dir := filepath.Join(e.rawDir, platform, safeDomain)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		log.Printf("[raw] 创建归档目录失败: %v", err)
		return
	}
	path := filepath.Join(dir, fmt.Sprintf("%d.json.gz", historyID))

	b, err := json.Marshal(records)
	if err != nil {
		log.Printf("[raw] 序列化失败: %v", err)
		return
	}
	f, err := os.CreateTemp(dir, ".tmp-raw-*")
	if err != nil {
		log.Printf("[raw] 创建临时文件失败: %v", err)
		return
	}
	tmpName := f.Name()
	sum := sha256.New()
	gz := gzip.NewWriter(io.MultiWriter(f, sum))
	var size int64
	if _, err = gz.Write(b); err == nil {
		err = gz.Close()
	}
	if err == nil {
		err = f.Sync()
	}
	fi, statErr := f.Stat()
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil && statErr == nil {
		size = fi.Size()
	}
	if err != nil {
		os.Remove(tmpName)
		log.Printf("[raw] 写归档失败: %v", err)
		return
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		log.Printf("[raw] 重命名归档失败: %v", err)
		return
	}
	rel, err := filepath.Rel(e.rawDir, path)
	if err != nil {
		rel = path
	}
	rel = filepath.ToSlash(rel)
	sumHex := fmt.Sprintf("%x", sum.Sum(nil))
	if uerr := e.st.UpdateHistoryRaw(historyID, rel, size, sumHex); uerr != nil {
		log.Printf("[raw] 回写指针失败: %v", uerr)
		return
	}
	log.Printf("[raw] 已归档 %s（%d 条原始记录，%d 字节）", rel, len(records), size)
}

// enforceRawRetention 每域名只保留最近 N 轮归档；超出删除旧文件并清空指针。
// N<=0 = 永久保留。扫描任务结束调用一次（避免每轮开销）。
func (e *Engine) enforceRawRetention(platform, domain string, keep int) {
	if e.rawDir == "" || keep <= 0 {
		return
	}
	dir := filepath.Join(e.rawDir, platform, sanitizeFilename(domain))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	// 文件名 {history_id}.json.gz，id 升序即轮次升序
	var ids []int64
	for _, en := range entries {
		name := en.Name()
		if !strings.HasSuffix(name, ".json.gz") {
			continue
		}
		idStr := strings.TrimSuffix(strings.TrimSuffix(name, ".gz"), ".json")
		var id int64
		if _, err := fmt.Sscanf(idStr, "%d", &id); err == nil && id > 0 {
			ids = append(ids, id)
		}
	}
	if len(ids) <= keep {
		return
	}
	ids = ids[:len(ids)-keep] // 超出的旧轮次
	for _, id := range ids {
		p := filepath.Join(dir, fmt.Sprintf("%d.json.gz", id))
		if err := os.Remove(p); err != nil {
			continue
		}
		if err := e.st.ClearHistoryRaw(id); err != nil {
			log.Printf("[raw] 清空指针失败 history=%d: %v", id, err)
		}
	}
}

func sanitizeFilename(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	if b.Len() == 0 {
		return "_"
	}
	return b.String()
}
