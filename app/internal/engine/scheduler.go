package engine

import (
	"log"
	"sync"
	"time"

	"kongtan/internal/store"
)

// Scheduler 调度器：goroutine 定期轮询 schedules 表，到点触发任务（§4.4）。
type Scheduler struct {
	st       *store.Store
	eng      *Engine
	interval time.Duration
	stop     chan struct{}
	once     sync.Once
}

// NewScheduler 每 tick 轮询一次 due 调度（默认 30s）。
func NewScheduler(st *store.Store, eng *Engine, tick time.Duration) *Scheduler {
	if tick <= 0 {
		tick = 30 * time.Second
	}
	return &Scheduler{st: st, eng: eng, interval: tick, stop: make(chan struct{})}
}

// Start 启动调度循环（非阻塞）。
func (s *Scheduler) Start() {
	go s.loop()
}

func (s *Scheduler) Stop() {
	s.once.Do(func() { close(s.stop) })
}

func (s *Scheduler) loop() {
	t := time.NewTicker(s.interval)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			s.tickOnce()
		}
	}
}

func (s *Scheduler) tickOnce() {
	due, err := s.st.DueSchedules(store.Now())
	if err != nil {
		log.Printf("[scheduler] 查询到期调度失败: %v", err)
		return
	}
	for _, sc := range due {
		if err := s.st.ScheduleRunning(sc.ID); err != nil {
			log.Printf("[scheduler] 置执行中失败 schedule=%d: %v", sc.ID, err)
			continue
		}
		go s.runSchedule(sc)
	}
}

// runSchedule 执行调度绑定的任务；完成后按 §4.4 顺延规则收尾。
func (s *Scheduler) runSchedule(sc store.Schedule) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[scheduler] 调度 %d panic: %v", sc.ID, r)
			_ = s.st.ScheduleDone(sc.ID, true)
		}
	}()
	task, err := s.st.GetTask(sc.TaskID)
	if err != nil {
		log.Printf("[scheduler] 调度 %d 关联任务 %d 不存在: %v", sc.ID, sc.TaskID, err)
		_ = s.st.ScheduleDone(sc.ID, true)
		return
	}
	res, err := s.eng.run(task.GroupID, task.ID, sc.ID, 0)
	failed := err != nil || res == nil || res.Failed > 0 && res.Succeeded == 0
	if err != nil {
		log.Printf("[scheduler] 调度 %d 执行失败: %v", sc.ID, err)
	} else {
		log.Printf("[scheduler] 调度 %d「%s」完成: 尝试域名 %d，入库 %d 条，成功 %d，跳过 %d，失败 %d",
			sc.ID, sc.TaskName, res.Domains, res.Fetched, res.Succeeded, res.Skipped, res.Failed)
	}
	if err := s.st.ScheduleDone(sc.ID, failed); err != nil {
		log.Printf("[scheduler] 调度 %d 收尾失败: %v", sc.ID, err)
	}
}
