package engine

import (
	"log"

	"kongtan/internal/store"
)

// history 落库辅助：query_history 生命周期（起始行 → 预检回写 → 收尾回写）。

func (e *Engine) createHistory(h *store.QueryHistory) (int64, error) {
	return e.st.CreateHistory(h)
}

func (e *Engine) updateHistoryPrecheck(historyID int64, total, cost int64) {
	if err := e.st.UpdateHistoryPrecheck(historyID, total, cost); err != nil {
		log.Printf("[engine] history 预检回写失败: %v", err)
	}
}

func (e *Engine) setRemark(historyID int64, remark string) {
	if err := e.st.SetHistoryRemark(historyID, remark); err != nil {
		log.Printf("[engine] history remark 写入失败: %v", err)
	}
}

// finalizeHistory 结束回写 finished_at/status/error。status 为 nil 时按 fetched>0 推导。
func (e *Engine) finalizeHistory(historyID int64, fetched, newCount int, errMsg *string, status *int, remark string) {
	st := 0
	if status != nil {
		st = *status
	} else if errMsg != nil {
		st = 2
	}
	if err := e.st.FinalizeHistory(historyID, fetched, newCount, st, errMsg, remark); err != nil {
		log.Printf("[engine] history 收尾失败: %v", err)
	}
}

// finishHistoryErr 预检报错收尾：0 数据时 status=2，返回原 error 供 Key 回退。
func (e *Engine) finishHistoryErr(historyID int64, err error, _ int) error {
	msg := err.Error()
	e.finalizeHistory(historyID, 0, 0, &msg, nil, "")
	return err
}
