package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/alerts"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/monitoring"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestAlertIncidentAndOutbox(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.InitSettings(ctx, "https://panel.test"); err != nil {
		t.Fatal(err)
	}
	metricNode(t, s, "n")
	view, err := s.AlertSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c := view.Config
	c.Timezone = "Asia/Shanghai"
	c.Channels = []alerts.Channel{{ID: "tg", Name: "运维", Kind: "telegram", Target: "-123"}, {ID: "b", Name: "手机", Kind: "bark", Target: "https://api.day.app"}}
	r := alerts.Rule{ID: "cpu", Name: "负载", Metric: "cpu", Mode: "all", Threshold: 85, WindowMinutes: 1, RepeatMinutes: 2, Enabled: true, Recovery: true, Template: "default", Channels: []string{"tg", "b"}, Nodes: []string{"n"}}
	c.Rules = append(c.Rules, r)
	edit := alerts.Edit{Config: c, Secrets: map[string]string{"tg": "123:test", "b": "test-key"}}
	if err = s.SaveAlertSettings(ctx, "admin", edit); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveAlertSettings(ctx, "admin", edit); !errors.Is(err, auth.ErrConflict) {
		t.Fatal(err)
	}
	var raw, encrypted string
	if err = s.db.QueryRow("SELECT config_json,secret_encrypted FROM alert_config,alert_channels WHERE alert_channels.id='tg'").Scan(&raw, &encrypted); err != nil || strings.Contains(raw, "123:test") || strings.Contains(encrypted, "123:test") {
		t.Fatal("plaintext credentials", err)
	}
	start := time.Now().Add(time.Second)
	w := alerts.Windows{}
	cfg := v1.DefaultTelemetrySettings()
	sample := func(sec int, v float64) {
		t.Helper()
		now := start.Add(time.Duration(sec) * time.Second)
		b := v1.TelemetryBatch{NodeID: "n", RunID: "run", Fast: []*v1.TelemetryFast{{Sequence: uint64(sec + 1), SampledAt: now, CPUPercent: &v}}}
		if e := s.EvaluateAlerts(ctx, b, cfg, true, [3]uint64{}, now, &w); e != nil {
			t.Fatal(e)
		}
	}
	count := func(want int) {
		t.Helper()
		items, e := s.Notifications(ctx, "admin")
		if e != nil || len(items) != want {
			t.Fatalf("inbox %d, want %d: %v", len(items), want, e)
		}
		var n int
		if e = s.db.QueryRow("SELECT count(*) FROM alert_deliveries").Scan(&n); e != nil || n != want*2 {
			t.Fatalf("outbox %d, want %d: %v", n, want*2, e)
		}
	}
	for _, sec := range []int{0, 30, 60, 90, 120, 150} {
		sample(sec, 95)
	}
	count(1)
	sample(180, 95)
	count(2)
	sample(210, 80)
	sample(240, 95)
	count(2)
	sample(270, 80)
	sample(300, 80)
	sample(330, 80)
	count(3)
	items, _ := s.Notifications(ctx, "admin")
	if items[0].EventKind != "recovery" || items[0].Title != "✅ 已恢复｜n｜负载" || !strings.Contains(items[0].Message, "本次告警持续 4 分钟 30 秒。") || !strings.Contains(items[0].Message, "+08:00") {
		t.Fatal(items[0].Message)
	}
	for _, sec := range []int{360, 390, 420} {
		sample(sec, 92)
	}
	count(4)
	sample(420, 92)
	count(4)
}

// A mature, healthy window can yield a normal reading on every frame. Once
// warmed, evaluation must proceed even when the only writer is occupied.
func TestHealthyMetricAlertDoesNotAcquireConnection(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	metricNode(t, s, "n")
	v, err := s.AlertSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	v.Config.Rules = append(v.Config.Rules, alerts.Rule{ID: "cpu", Name: "CPU", Metric: "cpu", Mode: "average", Threshold: 85, WindowMinutes: 1, Enabled: true, Template: "default", Nodes: []string{"n"}, Channels: []string{}})
	if err := s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: v.Config}); err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(time.Second)
	var w alerts.Windows
	sample := func(ctx context.Context, seconds int) error {
		at := start.Add(time.Duration(seconds) * time.Second)
		cpu := 12.0
		batch := v1.TelemetryBatch{NodeID: "n", RunID: "r", Fast: []*v1.TelemetryFast{{SampledAt: at, Sequence: uint64(seconds + 1), CPUPercent: &cpu}}}
		return s.EvaluateAlerts(ctx, batch, v1.DefaultTelemetrySettings(), true, [3]uint64{}, at, &w)
	}
	for _, sec := range []int{0, 30, 60} {
		if err := sample(ctx, sec); err != nil {
			t.Fatal(err)
		}
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	bounded, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if err := sample(bounded, 90); err != nil {
		t.Fatal(err)
	}
	if v := w.Readings()["cpu"]; v.State != "normal" || v.SampleMS != start.Add(90*time.Second).UnixMilli() {
		t.Fatal(v)
	}
}

func TestWindowAdmissionIsAtomicOnRetry(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	if e := s.InitSettings(ctx, "https://test.example"); e != nil {
		t.Fatal(e)
	}
	metricNode(t, s, "node-demo")
	view, e := s.AlertSettings(ctx)
	if e != nil {
		t.Fatal(e)
	}
	view.Config.Rules = append(view.Config.Rules, alerts.Rule{ID: "high", Name: "CPU", Metric: "cpu", Mode: "average", Threshold: 10, WindowMinutes: 1, Enabled: true, Nodes: []string{}, Channels: []string{}, Template: "default"})
	if e = s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: view.Config}); e != nil {
		t.Fatal(e)
	}
	now := time.Now().Add(time.Second)
	rec, e := monitoring.NewTelemetryRecorder(ctx, s, now)
	if e != nil {
		t.Fatal(e)
	}
	ingress := monitoring.NewTelemetryIngress(rec)
	ingress.ConfigureAlerts(s)
	key := strings.Repeat("a", 64)
	if e = ingress.Activate("node-demo", key, "generation", now.Add(time.Hour), v1.DefaultTelemetrySettings(), now); e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile("../../api/agent/v1/examples/node.metrics.v3.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Payload v1.TelemetryBatch `json:"payload"`
	}
	if e = json.Unmarshal(raw, &fixture); e != nil {
		t.Fatal(e)
	}
	batch := fixture.Payload
	send := func(seq int) (v1.TelemetryReceipt, error) {
		t.Helper()
		at := now.Add(time.Duration(seq-1) * 30 * time.Second)
		batch.Fast[0].Sequence = uint64(seq)
		batch.Fast[0].SampledAt = at
		batch.Full = []*v1.TelemetryFull{}
		b, e := json.Marshal(batch)
		if e != nil {
			t.Fatal(e)
		}
		return ingress.ReceiveWebSocket(ctx, "node-demo", key, "generation", batch.BatchID, b, false, at)
	}
	for _, i := range []int{1, 2} {
		if _, e := send(i); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = s.db.Exec("CREATE TRIGGER fail_alert BEFORE INSERT ON notifications BEGIN SELECT RAISE(ABORT,'test rollback'); END"); e != nil {
		t.Fatal(e)
	}
	if _, e = send(3); !errors.Is(e, monitoring.ErrTelemetryOverloaded) {
		t.Fatal("expected retry", e)
	}
	if _, e = s.db.Exec("DROP TRIGGER fail_alert"); e != nil {
		t.Fatal(e)
	}
	if receipt, e := send(3); e != nil || receipt.AcceptedCount != 1 {
		t.Fatal(receipt, e)
	}
	if receipt, e := send(3); e != nil || receipt.DuplicateCount != 1 {
		t.Fatal(receipt, e)
	}
	items, e := s.Notifications(ctx, "admin")
	if e != nil || len(items) != 1 {
		t.Fatal(items, e)
	}
}

func TestAlertDeliveryRetriesAreIndependent(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	if e := s.InitSettings(ctx, "https://example.test"); e != nil {
		t.Fatal(e)
	}
	view, e := s.AlertSettings(ctx)
	if e != nil {
		t.Fatal(e)
	}
	view.Config.Channels = []alerts.Channel{{ID: "first", Name: "值班", Kind: "telegram", Target: "-123"}, {ID: "next", Name: "备用", Kind: "bark", Target: "https://api.day.app"}}
	if e = s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: view.Config, Secrets: map[string]string{"first": "123:test", "next": "test-key"}}); e != nil {
		t.Fatal(e)
	}
	for _, ch := range view.Config.Channels {
		if e = s.TestAlertChannel(ctx, ch.ID, "admin"); e != nil {
			t.Fatal(e)
		}
	}
	j, e := s.claimAlertJob(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.completeAlertJob(ctx, j, alerts.SendResult{Retry: true, Detail: "等待重试"}); e != nil {
		t.Fatal(e)
	}
	second, e := s.claimAlertJob(ctx)
	if e != nil || second.ch.ID == j.ch.ID {
		t.Fatal(second.ch.ID, e)
	}
	if e = s.completeAlertJob(ctx, second, alerts.SendResult{Accepted: true, Detail: "渠道已接受消息"}); e != nil {
		t.Fatal(e)
	}
	v, e := s.AlertSettings(ctx)
	if e != nil || v.Delivery[second.ch.ID].State != "accepted" || v.Delivery[j.ch.ID].State != "retry" {
		t.Fatal(v.Delivery, e)
	}
	for attempt := 2; attempt <= 5; attempt++ {
		if _, e = s.db.Exec("UPDATE alert_deliveries SET due_ms=0"); e != nil {
			t.Fatal(e)
		}
		retry, e := s.claimAlertJob(ctx)
		if e != nil || retry.id != j.id || retry.attempt != attempt {
			t.Fatal(retry.id, e)
		}
		if e = s.completeAlertJob(ctx, retry, alerts.SendResult{Retry: true, Detail: "重试失败"}); e != nil {
			t.Fatal(e)
		}
	}
	v, e = s.AlertSettings(ctx)
	if e != nil || v.Delivery[j.ch.ID].State != "failed" {
		t.Fatal(v.Delivery, e)
	}
	if _, e = s.claimAlertJob(ctx); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal(e)
	}
}

func TestAlertQueueSummaryAndReviewedCancellations(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	if err := s.InitSettings(ctx, "https://panel.test"); err != nil {
		t.Fatal(err)
	}
	read := func() alerts.View {
		t.Helper()
		v, err := s.AlertSettings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	cfg := read().Config
	cfg.Channels = []alerts.Channel{
		{ID: "phone", Name: "手机", Kind: "bark", Target: "https://bark.test"},
		{ID: "ops", Name: "值班", Kind: "telegram", Target: "-123"},
	}
	if err := s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: cfg, Secrets: map[string]string{"phone": "device-A", "ops": "123:bot"}}); err != nil {
		t.Fatal(err)
	}
	if empty := read().Queues; len(empty) != 2 || empty["phone"] != (alerts.DeliveryQueue{}) {
		t.Fatalf("empty queues = %+v", empty)
	}
	enqueue := func(id string) {
		t.Helper()
		if err := s.TestAlertChannel(ctx, id, "admin"); err != nil {
			t.Fatal(err)
		}
	}
	enqueue("phone")
	if q := read().Queues["phone"]; q.Pending != 1 || q.OldestAt == "" || q.NextRetryAt != "" {
		t.Fatalf("unattempted job = %+v", q)
	}
	job, err := s.claimAlertJob(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if q := read().Queues["phone"]; q.Pending != 1 || q.NextRetryAt != "" {
		t.Fatalf("lease shown as retry = %+v", q)
	}
	if err := s.completeAlertJob(ctx, job, alerts.SendResult{Retry: true, Delay: time.Hour}); err != nil {
		t.Fatal(err)
	}
	enqueue("phone")
	enqueue("ops")
	// A newer entry may have an older timestamp and an earlier due date.
	if _, err := s.db.Exec("UPDATE alert_deliveries SET created_ms=123456789 WHERE channel_id='phone' AND position=2"); err != nil {
		t.Fatal(err)
	}
	var due int64
	if err := s.db.QueryRow("SELECT due_ms FROM alert_deliveries WHERE id=?", job.id).Scan(&due); err != nil {
		t.Fatal(err)
	}
	want := alerts.DeliveryQueue{Pending: 2, OldestAt: at(time.UnixMilli(123456789)), NextRetryAt: at(time.UnixMilli(due))}
	v := read()
	if v.Delivery["phone"].State != "queued" || v.Queues["phone"] != want || v.Queues["ops"].Pending != 1 || v.Queues["ops"].NextRetryAt != "" {
		t.Fatalf("unexpected FIFO summary = %+v", v.Queues)
	}
	edit := alerts.Edit{Config: v.Config, Secrets: map[string]string{"phone": "device-B"}, ExpectedCancellations: map[string]int{"phone": 1}}
	if err := s.SaveAlertSettings(ctx, "admin", edit); !errors.Is(err, alerts.ErrQueueChanged) {
		t.Fatalf("mismatched count = %v", err)
	}
	if after := read(); after.Config.Revision != v.Config.Revision || after.Queues["phone"] != want || after.Delivery["phone"] != v.Delivery["phone"] {
		t.Fatal("failed confirmation modified the queue or configuration")
	}
	edit.Secrets["phone"] = "device-A"
	edit.ExpectedCancellations["phone"] = 0
	if err := s.SaveAlertSettings(ctx, "admin", edit); err != nil || read().Queues["phone"] != want {
		t.Fatal("re-entering the same device key should preserve the queue", err)
	}
	edit.Config = read().Config
	edit.Secrets["phone"] = "device-B"
	edit.ExpectedCancellations["phone"] = 2
	if err := s.SaveAlertSettings(ctx, "admin", edit); err != nil {
		t.Fatal(err)
	}
	v = read()
	if v.Queues["phone"] != (alerts.DeliveryQueue{}) || v.Queues["ops"].Pending != 1 {
		t.Fatalf("wrong queue after retargeting = %+v", v.Queues)
	}
	v.Config.Channels = v.Config.Channels[:1]
	if err := s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: v.Config, ExpectedCancellations: map[string]int{"ops": 0}}); !errors.Is(err, alerts.ErrQueueChanged) || read().Queues["ops"].Pending != 1 {
		t.Fatal("deletion should check the cancellation count", err)
	}
}

func TestRestoreClearsAlertSecretsAndPendingPush(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	if e := s.InitSettings(ctx, "https://example.test"); e != nil {
		t.Fatal(e)
	}
	view, e := s.AlertSettings(ctx)
	if e != nil {
		t.Fatal(e)
	}
	view.Config.Channels = []alerts.Channel{{ID: "b", Name: "手机", Kind: "bark", Target: "https://api.day.app"}}
	if e = s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: view.Config, Secrets: map[string]string{"b": "test-key"}}); e != nil {
		t.Fatal(e)
	}
	if e = s.TestAlertChannel(ctx, "b", "admin"); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(t.TempDir(), "restored.db")
	if e = s.Backup(ctx, path); e != nil {
		t.Fatal(e)
	}
	if e = ValidateSnapshot(ctx, path); e != nil {
		t.Fatal(e)
	}
	if e = PrepareRestoredSnapshot(ctx, path); e != nil {
		t.Fatal(e)
	}
	restored, e := snapshotDB(path, true)
	if e != nil {
		t.Fatal(e)
	}
	defer restored.Close()
	var secret string
	var pending int
	if e = restored.QueryRow("SELECT secret_encrypted,(SELECT count(*) FROM alert_deliveries) FROM alert_channels WHERE id='b'").Scan(&secret, &pending); e != nil || secret != "" || pending != 0 {
		t.Fatal("restored push credentials or jobs still live", e)
	}
}

func TestBarkDeviceChangeCancelsQueuedAndRetryDeliveries(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	if err := s.InitSettings(ctx, "https://panel.test"); err != nil {
		t.Fatal(err)
	}
	save := func(name, key string) {
		t.Helper()
		v, err := s.AlertSettings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		v.Config.Channels = []alerts.Channel{{ID: "phone", Kind: "bark", Target: "https://bark.test", Name: name}}
		if err := s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: v.Config, Secrets: map[string]string{"phone": key}}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want int, state string) {
		t.Helper()
		var n int
		if err := s.db.QueryRow("SELECT count(*) FROM alert_deliveries WHERE channel_id='phone'").Scan(&n); err != nil || n != want {
			t.Fatalf("queued deliveries = %d, want %d: %v", n, want, err)
		}
		v, err := s.AlertSettings(ctx)
		if err != nil || v.Delivery["phone"].State != state {
			t.Fatalf("delivery status = %q, want %q: %v", v.Delivery["phone"].State, state, err)
		}
	}
	save("值班", "fixture-A")
	for range 2 {
		if err := s.TestAlertChannel(ctx, "phone", "admin"); err != nil {
			t.Fatal(err)
		}
	}
	job, err := s.claimAlertJob(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.completeAlertJob(ctx, job, alerts.SendResult{Retry: true}); err != nil {
		t.Fatal(err)
	}
	save("手机", "")
	check(2, "retry")
	save("手机", "fixture-A")
	check(2, "retry")
	save("手机", "fixture-B")
	check(0, "")
	if err := s.TestAlertChannel(ctx, "phone", "admin"); err != nil {
		t.Fatal(err)
	}
	next, err := s.claimAlertJob(ctx)
	if err != nil || next.id == job.id || next.secret != "fixture-B" {
		t.Fatalf("new notification was not routed to the new device: %v", err)
	}
	if err := s.completeAlertJob(ctx, next, alerts.SendResult{Accepted: true}); err != nil {
		t.Fatal(err)
	}
	// Restored channels have no credential to decrypt when a new device is configured.
	if _, err := s.db.Exec("UPDATE alert_channels SET secret_encrypted='' WHERE id='phone'"); err != nil {
		t.Fatal(err)
	}
	save("手机", "fixture-C")
	check(0, "")
}

func TestBarkWorkerDeliversSavedChannel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	var received = make(chan map[string]string, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/push" || r.URL.RawQuery != "" {
			http.Error(w, "bad request", 400)
			return
		}
		var msg map[string]string
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			http.Error(w, "bad JSON", 400)
			return
		}
		select {
		case received <- msg:
		default:
			t.Error("message delivered twice")
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]int{"code": 200})
	}))
	defer server.Close()
	s := testStore(t)
	if e := s.InitSettings(ctx, "https://panel.test"); e != nil {
		t.Fatal(e)
	}
	cfg, e := s.AlertSettings(ctx)
	if e != nil {
		t.Fatal(e)
	}
	cfg.Config.Channels = []alerts.Channel{{ID: "phone", Kind: "bark", Target: server.URL, Name: "值班手机"}}
	if e = s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: cfg.Config, Secrets: map[string]string{"phone": "fixture-key"}}); e != nil {
		t.Fatal(e)
	}
	if e = s.TestAlertChannel(ctx, "phone", "admin"); e != nil {
		t.Fatal(e)
	}
	stopped := make(chan struct{})
	go func() { defer close(stopped); s.runAlertDelivery(ctx, server.Client()) }()
	defer func() { cancel(); <-stopped }()
	select {
	case <-ctx.Done():
		t.Fatal("test push was not delivered")
	case msg := <-received:
		if msg["device_key"] != "fixture-key" || msg["title"] != "Viorka 测试通知" {
			t.Fatal("invalid test delivery")
		}
	}
	for ctx.Err() == nil {
		v, e := s.AlertSettings(ctx)
		if e != nil {
			t.Fatal(e)
		}
		if v.Delivery["phone"].State == "accepted" {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("missing provider receipt")
}

func TestDeletingFinalAlertNodeDoesNotBroadenRule(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	if err := s.InitSettings(ctx, "https://panel.test"); err != nil {
		t.Fatal(err)
	}
	metricNode(t, s, "one")
	metricNode(t, s, "two")
	before, err := s.AlertSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	before.Config.Rules[0].Nodes = []string{"one"}
	before.Config.Rules = append(before.Config.Rules, alerts.Rule{ID: "cpu", Name: "CPU", Metric: "cpu", Mode: "average", Enabled: true, WindowMinutes: 1, Threshold: 10, Nodes: []string{"one", "two"}, Channels: []string{}, Template: alerts.DefaultTemplate})
	if err := s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: before.Config}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNode(ctx, "admin", "one"); err != nil {
		t.Fatal(err)
	}
	after, err := s.AlertSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.Config.Rules[0].Enabled || len(after.Config.Rules[0].Nodes) != 0 || !after.Config.Rules[1].Applies("two") || after.Config.Rules[1].Applies("one") || after.Config.Revision != before.Config.Revision+2 {
		t.Fatal(after.Config.Rules)
	}
}

func TestBlockedChannelDoesNotDelayOtherChannels(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := s.InitSettings(ctx, "https://panel.test"); err != nil {
		t.Fatal(err)
	}
	view, err := s.AlertSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	slowStarted := make(chan struct{})
	slowAgain := make(chan struct{})
	release := make(chan struct{})
	fast := make(chan struct{})
	slow := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-slowStarted:
			close(slowAgain)
		default:
			close(slowStarted)
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = w.Write([]byte(`{"code":200}`))
	}))
	defer slow.Close()
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(fast); _, _ = w.Write([]byte(`{"code":200}`)) }))
	defer other.Close()
	view.Config.Channels = []alerts.Channel{{ID: "slow", Name: "A", Kind: "bark", Target: slow.URL}, {ID: "fast", Name: "B", Kind: "bark", Target: other.URL}}
	if err := s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: view.Config, Secrets: map[string]string{"slow": "fixture", "fast": "fixture"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.TestAlertChannel(ctx, "slow", "admin"); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); s.runAlertDelivery(ctx, slow.Client()) }()
	defer func() { cancel(); close(release); <-done }()
	select {
	case <-slowStarted:
	case <-ctx.Done():
		t.Fatal("first channel did not start")
	}
	for _, id := range []string{"slow", "fast"} {
		if err := s.TestAlertChannel(ctx, id, "admin"); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-fast:
	case <-slowAgain:
		t.Fatal("concurrent messages on one channel")
	case <-ctx.Done():
		t.Fatal("slow channel blocked the other channel")
	}
	select {
	case <-slowAgain:
		t.Fatal("concurrent messages on one channel")
	default:
	}
}

func TestMonthlyAlertRecoveryNeedsCompleteUsageOrReset(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	if err := s.InitSettings(ctx, "https://panel.test"); err != nil {
		t.Fatal(err)
	}
	metricNode(t, s, "n")
	view, err := s.AlertSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	view.Config.Rules = append(view.Config.Rules, alerts.Rule{ID: "usage", Name: "usage", Metric: "monthly", Mode: "gb", Threshold: 1, Enabled: true, Recovery: true, Template: "default", Nodes: []string{"n"}, Channels: []string{}})
	if err := s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: view.Config}); err != nil {
		t.Fatal(err)
	}
	cfg := v1.DefaultTelemetrySettings()
	_, reset := cfg.TrafficSettings().Period(time.Now().UTC().Add(time.Hour))
	var w alerts.Windows
	sample := func(at time.Time, rx uint64, quality, reading string, want int, kind string) {
		t.Helper()
		start, end := cfg.TrafficSettings().Period(at)
		tx := uint64(0)
		tr := &v1.TelemetryTraffic{MonthStart: start, PeriodEnd: end, RXBytes: &rx, TXBytes: &tx}
		if quality != "" {
			tr.Quality = []string{quality}
		}
		b := v1.TelemetryBatch{NodeID: "n", RunID: at.String(), Fast: []*v1.TelemetryFast{{Sequence: 1, SampledAt: at, Traffic: tr}}}
		if err := s.EvaluateAlerts(ctx, b, cfg, true, [3]uint64{}, at, &w); err != nil {
			t.Fatal(err)
		}
		if got := w.Readings()["usage"].State; got != reading {
			t.Fatalf("%s: reading %s, want %s", quality, got, reading)
		}
		notes, err := s.Notifications(ctx, "admin")
		if err != nil || len(notes) != want || notes[0].EventKind != kind {
			t.Fatalf("%s: notifications %v, %v", quality, notes, err)
		}
	}
	at := reset.Add(-time.Minute)
	sample(at, 2_000_000_000, "", "high", 1, "trigger")
	for _, flag := range []string{"counter_reset", "identity_changed", "boundary_estimated", "period_gap", "mixed_filter", "partial", "unknown", "persist_failed"} {
		at = at.Add(time.Second)
		sample(at, 10, flag, "insufficient", 1, "trigger")
	}
	sample(at.Add(time.Second), 10, "", "normal", 2, "recovery")
	sample(at.Add(2*time.Second), 2_000_000_000, "counter_reset", "high", 3, "trigger")
	sample(reset.Add(time.Second), 10, "boundary_estimated", "insufficient", 4, "recovery")
	sample(reset.Add(2*time.Second), 20, "boundary_estimated", "insufficient", 4, "recovery")
}
