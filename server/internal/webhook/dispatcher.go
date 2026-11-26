package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"time"

	"croon/server/internal/catalog"
)

const (
	queueSize     = 256
	sendTimeout   = 8 * time.Second
	signatureHead = "X-Croon-Signature"
)

// Dispatcher 把事件异步投递给已登记的 Webhook。
// 队列满了就丢弃——通知属于尽力而为，不能拖慢主流程。
type Dispatcher struct {
	repo   *catalog.Repo
	client *http.Client
	logger *slog.Logger
	queue  chan deliverable
}

type deliverable struct {
	hook    catalog.Webhook
	event   string
	payload any
}

func NewDispatcher(repo *catalog.Repo, logger *slog.Logger) *Dispatcher {
	if logger == nil {
		logger = slog.Default()
	}
	return &Dispatcher{
		repo:   repo,
		client: &http.Client{Timeout: sendTimeout},
		logger: logger,
		queue:  make(chan deliverable, queueSize),
	}
}

func (d *Dispatcher) Start(ctx context.Context) {
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case job := <-d.queue:
				d.deliver(ctx, job)
			}
		}
	}()
}

// DeliverNow 把单条事件塞进队列，用于「测试」按钮。
func (d *Dispatcher) DeliverNow(ctx context.Context, hook catalog.Webhook, event string, payload any) {
	select {
	case d.queue <- deliverable{hook: hook, event: event, payload: payload}:
	default:
		d.logger.Warn("webhook queue full, dropping test event", "hook_id", hook.ID)
	}
}

// Emit 在后台派发事件；调用方不会因为 Webhook 慢而被阻塞。
func (d *Dispatcher) Emit(ctx context.Context, event string, payload any) {
	hooks, err := d.repo.EnabledWebhooks(ctx)
	if err != nil {
		d.logger.Warn("load webhooks failed", "err", err)
		return
	}

	for _, hook := range hooks {
		if !hook.Wants(event) {
			continue
		}
		select {
		case d.queue <- deliverable{hook: hook, event: event, payload: payload}:
		default:
			d.logger.Warn("webhook queue full, dropping event", "event", event, "hook_id", hook.ID)
		}
	}
}

func (d *Dispatcher) deliver(ctx context.Context, job deliverable) {
	body := map[string]any{
		"event":       job.event,
		"occurred_at": time.Now().UTC().Format(time.RFC3339),
		"data":        job.payload,
	}
	raw, err := json.Marshal(body)
	if err != nil {
		d.logger.Warn("marshal webhook payload failed", "err", err)
		return
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, job.hook.URL, bytes.NewReader(raw))
	if err != nil {
		d.logger.Warn("build webhook request failed", "hook_id", job.hook.ID, "err", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "croon-webhook/1")
	if job.hook.Secret != "" {
		mac := hmac.New(sha256.New, []byte(job.hook.Secret))
		mac.Write(raw)
		req.Header.Set(signatureHead, "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}

	resp, err := d.client.Do(req)
	if err != nil {
		d.logger.Warn("webhook delivery failed", "hook_id", job.hook.ID, "err", err)
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()

	if resp.StatusCode >= 300 {
		d.logger.Warn("webhook rejected", "hook_id", job.hook.ID, "status", resp.StatusCode)
	}
}
