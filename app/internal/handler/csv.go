// Package handler HTTP handler 层：全部 /api 端点（§5.2）。
package handler

import (
	"encoding/csv"
	"fmt"

	"net/http"

	"time"
)

// writeCSV 流式写出 CSV（UTF-8 带 BOM，Excel 兼容）。
// filename 不含扩展名；列头 rows 用 channel 流式产出（行 []string）。
func writeCSV(w http.ResponseWriter, r *http.Request, filename string, header []string, rows <-chan []string) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="%s-%s.csv"`, filename, time.Now().UTC().Format("20060102-150405")))
	w.WriteHeader(http.StatusOK)
	cw := csv.NewWriter(w)
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF}) // BOM
	_ = cw.Write(header)
	for row := range rows {
		_ = cw.Write(row)
	}
	cw.Flush()
}

func flushRows(rows <-chan []string, out func([]string) error) error {
	for row := range rows {
		if err := out(row); err != nil {
			return err
		}
	}
	return nil
}
