package monitoring

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/alerts"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type sustainedCPUAlert struct {
	state string
}

func (a *sustainedCPUAlert) EvaluateAlerts(_ context.Context, b v1.TelemetryBatch, settings v1.TelemetrySettings, ordinary bool, floor [3]uint64, now time.Time, windows *alerts.Windows) error {
	rules := []alerts.Rule{{ID: "cpu", Metric: "cpu", Mode: "all", Threshold: 80, WindowMinutes: 1, Enabled: true}}
	windows.Evaluate(rules, b, settings, ordinary, floor, now)
	a.state = windows.Readings()["cpu"].State
	return nil
}

func TestWebSocketAlertWindowsUseSamplingCadence(t *testing.T) {
	for _, tt := range []struct {
		name     string
		realtime bool
		want     string
	}{
		{"ordinary", false, "high"},
		{"realtime gap", true, "insufficient"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			batch, at := ingressFixture(t)
			recorder, err := NewTelemetryRecorder(t.Context(), &telemetryMemoryRepo{}, at)
			if err != nil {
				t.Fatal(err)
			}
			ingress := NewTelemetryIngress(recorder)
			evaluator := &sustainedCPUAlert{}
			ingress.ConfigureAlerts(evaluator)
			session := strings.Repeat("a", 64)
			if err := ingress.Activate(batch.NodeID, session, "generation", at.Add(time.Minute*5), v1.DefaultTelemetrySettings(), at); err != nil {
				t.Fatal(err)
			}
			batch.Full = []*v1.TelemetryFull{}
			usage := 90.0
			batch.Fast[0].CPUPercent = &usage
			for i := range 3 {
				now := at.Add(time.Duration(i) * 30 * time.Second)
				batch.BatchID = fmt.Sprintf("batch-%d", i+1)
				batch.Fast[0].Sequence = uint64(i + 1)
				batch.Fast[0].SampledAt = now
				body, err := json.Marshal(batch)
				if err != nil {
					t.Fatal(err)
				}
				if receipt, err := ingress.ReceiveWebSocket(t.Context(), batch.NodeID, session, "generation", batch.BatchID, body, tt.realtime, now); err != nil || receipt.AcceptedCount != 1 {
					t.Fatalf("WSS sample was rejected: %v %+v", err, receipt)
				}
			}
			if evaluator.state != tt.want {
				t.Fatalf("CPU alert state %q, want %q", evaluator.state, tt.want)
			}
		})
	}
}
