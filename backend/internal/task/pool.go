// Package task 实现进程内后台任务 worker pool（docs/06 §12）：
// 「tasks 表 + N goroutine」持久化任务、启动恢复、重试退避、周期调度；不引入 Redis。
package task

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"panlite/internal/model"
	"panlite/internal/repository"
)

// Handler 是任务处理器：payload 为入队时的 JSON，返回结果会被序列化写入 tasks.result。
type Handler func(ctx context.Context, payload json.RawMessage) (any, error)

const (
	defaultPollInterval         = time.Second
	defaultScheduleInterval     = 10 * time.Minute
	defaultHistoryPurgeInterval = 24 * time.Hour
	defaultStaleAfter           = 30 * time.Minute
	defaultMaxAttempts          = 3
	defaultTaskTimeout          = 2 * time.Hour
	defaultBackoffBase          = 5 * time.Second
	maxBackoff                  = 10 * time.Minute
)

// 周期调度任务：每次调度确保存在一个 pending 实例（若已有 pending/running 则跳过）。
// purge_history 每天执行一次（启动时立即执行），避免每 10 分钟产生一条清理任务记录。
var periodicTypes = []string{
	model.TaskTypePurgeTrash,
	model.TaskTypeCleanUploads,
	model.TaskTypePurgeHistory,
}

// periodicIntervals 为个别周期任务指定独立调度间隔；未列出的类型按 scheduleInterval 调度。
var periodicIntervals = map[string]time.Duration{
	model.TaskTypePurgeHistory: defaultHistoryPurgeInterval,
}

// Pool 是后台任务工作池。
type Pool struct {
	store    *repository.Store
	logger   *slog.Logger
	workers  int
	workerID string

	pollInterval     time.Duration
	scheduleInterval time.Duration
	staleAfter       time.Duration
	periodic         []string
	periodicEvery    map[string]time.Duration
	lastScheduled    map[string]time.Time
	taskTimeout      time.Duration

	mu       sync.RWMutex
	handlers map[string]Handler

	started bool
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	wake    chan struct{}
}

// NewPool 创建任务池；workers < 1 时按 1 处理。
func NewPool(store *repository.Store, logger *slog.Logger, workers int) *Pool {
	if logger == nil {
		logger = slog.Default()
	}
	if workers < 1 {
		workers = 1
	}
	return &Pool{
		store:            store,
		logger:           logger,
		workers:          workers,
		workerID:         newWorkerID(),
		pollInterval:     defaultPollInterval,
		scheduleInterval: defaultScheduleInterval,
		staleAfter:       defaultStaleAfter,
		periodic:         append([]string(nil), periodicTypes...),
		periodicEvery:    copyPeriodicIntervals(),
		lastScheduled:    map[string]time.Time{},
		taskTimeout:      defaultTaskTimeout,
		handlers:         map[string]Handler{},
		wake:             make(chan struct{}, 1),
	}
}

func newWorkerID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("worker-%d", time.Now().UnixNano())
	}
	return "worker-" + hex.EncodeToString(b)
}

// Handle 注册任务类型处理器（应在 Start 之前完成注册）。
func (p *Pool) Handle(taskType string, h Handler) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.handlers[taskType] = h
}

func (p *Pool) handler(taskType string) (Handler, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	h, ok := p.handlers[taskType]
	return h, ok
}

// SetIntervals 调整轮询 / 周期调度 / 超时阈值（测试用）。
func (p *Pool) SetIntervals(poll, schedule, staleAfter time.Duration) {
	if poll > 0 {
		p.pollInterval = poll
	}
	if schedule > 0 {
		p.scheduleInterval = schedule
	}
	if staleAfter > 0 {
		p.staleAfter = staleAfter
	}
}

// SetPeriodicTypes 覆盖周期调度任务类型（测试用；传空切片可关闭周期调度）。
func (p *Pool) SetPeriodicTypes(types ...string) {
	p.periodic = append([]string(nil), types...)
	p.lastScheduled = map[string]time.Time{}
}

// Enqueue 写入一条待执行任务并唤醒本进程 worker。
func (p *Pool) Enqueue(ctx context.Context, taskType string, payload any, priority int) (*model.Task, error) {
	return p.enqueue(ctx, taskType, payload, priority, defaultMaxAttempts, time.Now())
}

func (p *Pool) enqueue(ctx context.Context, taskType string, payload any, priority, maxAttempts int, runAfter time.Time) (*model.Task, error) {
	raw := "{}"
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("序列化任务 payload: %w", err)
		}
		raw = string(b)
	}
	now := time.Now()
	t := &model.Task{
		Type:        taskType,
		Payload:     &raw,
		Status:      model.TaskStatusPending,
		Priority:    priority,
		Attempts:    0,
		MaxAttempts: maxAttempts,
		RunAfter:    runAfter,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := p.store.Tasks.Create(ctx, t); err != nil {
		return nil, fmt.Errorf("创建后台任务: %w", err)
	}
	select {
	case p.wake <- struct{}{}:
	default:
	}
	return t, nil
}

// EnqueueScheduled 幂等入队周期任务：同类型已有 pending / running 时直接返回 nil。
func (p *Pool) EnqueueScheduled(ctx context.Context, taskType string) (*model.Task, error) {
	active, err := p.store.Tasks.HasActiveOfType(ctx, taskType)
	if err != nil {
		return nil, err
	}
	if active {
		return nil, nil
	}
	return p.Enqueue(ctx, taskType, map[string]any{"scheduled": true}, 0)
}

// Start 启动 worker 与周期调度（重复调用无效果）；ctx 取消时 worker 退出。
func (p *Pool) Start(ctx context.Context) {
	p.mu.Lock()
	if p.started {
		p.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	p.cancel = cancel
	p.started = true
	p.mu.Unlock()

	now := time.Now()
	if n, err := p.store.Tasks.RecoverStale(runCtx, now.Add(-p.staleAfter), now); err != nil {
		p.logger.Warn("恢复超时后台任务失败", "error", err)
	} else if n > 0 {
		p.logger.Warn("已将超时的 running 任务重置为 pending", "count", n)
	}

	for i := 0; i < p.workers; i++ {
		p.wg.Add(1)
		go p.workerLoop(runCtx, i+1)
	}
	if len(p.periodic) > 0 {
		p.wg.Add(1)
		go p.schedulerLoop(runCtx)
	}
}

// Stop 取消 worker 并等待其退出。
func (p *Pool) Stop() {
	p.mu.Lock()
	cancel := p.cancel
	p.started = false
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	p.wg.Wait()
}

func (p *Pool) workerLoop(ctx context.Context, idx int) {
	defer p.wg.Done()
	ticker := time.NewTicker(p.pollInterval)
	defer ticker.Stop()
	for {
		// 尽量清空队列，再等待下一次轮询 / 唤醒
		for {
			processed, err := p.ProcessOne(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				p.logger.Warn("领取后台任务失败", "worker", idx, "error", err)
				break
			}
			if !processed {
				break
			}
			if ctx.Err() != nil {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-p.wake:
		case <-ticker.C:
		}
	}
}

func copyPeriodicIntervals() map[string]time.Duration {
	out := make(map[string]time.Duration, len(periodicIntervals))
	for k, v := range periodicIntervals {
		out[k] = v
	}
	return out
}

func (p *Pool) schedulerLoop(ctx context.Context) {
	defer p.wg.Done()
	p.runScheduled(ctx, time.Now())
	ticker := time.NewTicker(p.scheduleInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.runScheduled(ctx, time.Now())
		}
	}
}

func (p *Pool) runScheduled(ctx context.Context, now time.Time) {
	for _, taskType := range p.periodic {
		if every := p.periodicEvery[taskType]; every > 0 {
			if last, ok := p.lastScheduled[taskType]; ok && now.Sub(last) < every {
				continue
			}
		}
		if _, err := p.EnqueueScheduled(ctx, taskType); err != nil {
			p.logger.Warn("周期任务入队失败", "type", taskType, "error", err)
			continue
		}
		p.lastScheduled[taskType] = now
	}
}

// ProcessOne 领取并执行一个到期的 pending 任务；没有可执行任务时返回 (false, nil)。
// worker 循环与测试均通过该方法驱动，便于确定性验证。
func (p *Pool) ProcessOne(ctx context.Context) (bool, error) {
	now := time.Now()
	t, err := p.store.Tasks.ClaimNext(ctx, p.workerID, now)
	if err != nil {
		return false, err
	}
	if t == nil {
		return false, nil
	}

	h, ok := p.handler(t.Type)
	if !ok {
		msg := fmt.Sprintf("未注册的任务处理器: %s", t.Type)
		if markErr := p.store.Tasks.MarkFailed(ctx, t.ID, msg, time.Now()); markErr != nil {
			p.logger.Warn("标记任务失败状态出错", "task_id", t.ID, "error", markErr)
		}
		return true, nil
	}

	payload := json.RawMessage("{}")
	if t.Payload != nil && *t.Payload != "" {
		payload = json.RawMessage(*t.Payload)
	}
	taskCtx, cancel := context.WithTimeout(ctx, p.taskTimeout)
	result, handleErr := safeHandle(taskCtx, h, payload)
	cancel()

	finishedAt := time.Now()
	if handleErr != nil {
		msg := handleErr.Error()
		if len(msg) > 1000 {
			msg = msg[:1000]
		}
		if t.Attempts >= t.MaxAttempts {
			p.logger.Warn("后台任务最终失败", "task_id", t.ID, "type", t.Type, "attempts", t.Attempts, "error", msg)
			if err := p.store.Tasks.MarkFailed(ctx, t.ID, msg, finishedAt); err != nil {
				p.logger.Warn("标记任务失败状态出错", "task_id", t.ID, "error", err)
			}
		} else {
			backoff := defaultBackoffBase << uint(t.Attempts-1)
			if backoff > maxBackoff || backoff <= 0 {
				backoff = maxBackoff
			}
			p.logger.Warn("后台任务失败，稍后重试", "task_id", t.ID, "type", t.Type, "attempts", t.Attempts, "retry_in", backoff.String(), "error", msg)
			if err := p.store.Tasks.MarkRetry(ctx, t.ID, msg, finishedAt.Add(backoff), finishedAt); err != nil {
				p.logger.Warn("标记任务重试状态出错", "task_id", t.ID, "error", err)
			}
		}
		return true, nil
	}

	var resultJSON *string
	if result != nil {
		if b, err := json.Marshal(result); err == nil {
			s := string(b)
			resultJSON = &s
		}
	}
	if err := p.store.Tasks.MarkDone(ctx, t.ID, resultJSON, finishedAt); err != nil {
		p.logger.Warn("标记任务完成状态出错", "task_id", t.ID, "error", err)
	}
	return true, nil
}

func safeHandle(ctx context.Context, h Handler, payload json.RawMessage) (result any, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("任务处理器 panic: %v", r)
		}
	}()
	return h(ctx, payload)
}

// ErrNoHandler 保留给调用方判断的哨兵错误。
var ErrNoHandler = errors.New("task: 未注册的任务处理器")
