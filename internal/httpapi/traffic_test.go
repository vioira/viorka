package httpapi

import (
	"context"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/scheduler"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestTrafficSettingsAndCalibrationTask(t *testing.T) {
	f := setup(t, "admin")
	node, _ := f.enroll()
	base := "/api/v1/nodes/" + node
	settings := v1.DefaultTelemetrySettings()
	flow := v1.DefaultTrafficSettings()
	flow.Interfaces = "eth0,eth1"
	flow.ResetDay = 15
	flow.BillingMode = "outbound"
	flow.QuotaBytes = "1073741824000"
	settings.Traffic = &flow
	saved := decodeResponse[v1.TelemetrySettings](t, f.request("PUT", base+"/telemetry-settings", settings, true), 200)
	read := decodeResponse[v1.TelemetrySettings](t, f.request("GET", base+"/telemetry-settings", nil, true), 200)
	if read.Traffic == nil || *read.Traffic != flow || saved.Revision != read.Revision {
		t.Fatal(read)
	}
	bad := saved
	badFlow := flow
	badFlow.ResetDay = 32
	bad.Traffic = &badFlow
	expectStatus(t, f.request("PUT", base+"/telemetry-settings", bad, true), 400)
	start, _ := flow.Period(time.Now())
	req := TrafficCalibrationRequest{IdempotencyKey: "once", Calibration: v1.TrafficCalibration{PeriodStart: start, RXBytes: "123", TXBytes: "456"}}
	task := decodeResponse[scheduler.Task](t, f.request("POST", base+"/traffic-calibrations", req, true), 202)
	req.Calibration.PeriodStart = req.Calibration.PeriodStart.In(time.FixedZone("offset", 19800))
	duplicate := decodeResponse[scheduler.Task](t, f.request("POST", base+"/traffic-calibrations", req, true), 202)
	if task.ID != duplicate.ID || task.State != "queued" || task.Operation != "traffic.calibrate" {
		t.Fatal(task, duplicate)
	}
	req.Calibration.TXBytes = "999"
	expectStatus(t, f.request("POST", base+"/traffic-calibrations", req, true), 409)
	expectStatus(t, f.request("POST", base+"/traffic-calibrations", req, false), 401)
	// Old agents cannot claim calibration tasks; an acknowledged task is not success.
	ctx := context.Background()
	if err := f.store.Online(ctx, node, v1.Hello{OS: "linux", Arch: "amd64", AgentVersion: "test"}); err != nil {
		t.Fatal(err)
	}
	d, err := f.store.Claim(ctx, node)
	if err != nil || d != nil {
		t.Fatal(d, err)
	}
	d, err = f.store.ClaimSupported(ctx, node, true)
	if err != nil || d == nil || d.TrafficCalibration == nil {
		t.Fatal(d, err)
	}
	reply := v1.TaskReply{TaskID: d.TaskID, Attempt: *d.Attempt, ResourceID: node, State: "accepted"}
	if err = f.store.Reply(ctx, node, "task.ack", reply); err != nil {
		t.Fatal(err)
	}
	current, err := f.store.Task(ctx, task.ID)
	if err != nil || current.State != "accepted" {
		t.Fatal(current, err)
	}
	reply.State = "succeeded"
	if f.store.Reply(ctx, node, "task.result", reply) == nil {
		t.Fatal("success without matching result accepted")
	}
	reply.TrafficCalibration = d.TrafficCalibration
	reply.TrafficBefore = &v1.TrafficCalibration{PeriodStart: d.TrafficCalibration.PeriodStart, RXBytes: "0", TXBytes: "0"}
	if err = f.store.Reply(ctx, node, "task.result", reply); err != nil {
		t.Fatal(err)
	}
}

func TestTrafficCalibrationCancelledReplay(t *testing.T) {
	f := setup(t, "admin")
	node, _ := f.enroll()
	start, _ := v1.DefaultTrafficSettings().Period(time.Now())
	submit := func(key string) scheduler.Task {
		t.Helper()
		req := TrafficCalibrationRequest{IdempotencyKey: key, Calibration: v1.TrafficCalibration{PeriodStart: start, RXBytes: "123", TXBytes: "456"}}
		return decodeResponse[scheduler.Task](t, f.request("POST", "/api/v1/nodes/"+node+"/traffic-calibrations", req, true), 202)
	}
	first := submit("original")
	expectStatus(t, f.request("POST", "/api/v1/tasks/"+first.ID+"/cancel", CancelTaskRequest{}, true), 204)
	same := submit("original")
	if same.ID != first.ID || same.State != "cancelled" || same.Attempt != 0 {
		t.Fatal("lost original cancellation", same)
	}
	next := submit("retry")
	if next.ID == first.ID || next.State != "queued" || next.Attempt != 0 || submit("retry").ID != next.ID {
		t.Fatal("explicit retry must create one new task", next)
	}
}

func TestTrafficCalibrationRequiresAdmin(t *testing.T) {
	for _, role := range []string{"viewer", "operator"} {
		t.Run(role, func(t *testing.T) {
			f := setup(t, role)
			expectStatus(t, f.request("GET", "/api/v1/nodes/any/meter-health", nil, true), 403)
			expectStatus(t, f.request("POST", "/api/v1/nodes/any/traffic-calibrations", TrafficCalibrationRequest{}, true), 403)
		})
	}
}

func TestMeterHealthAndCalibrationRejections(t *testing.T) {
	f := setup(t, "admin")
	node, _ := f.enroll()
	base := "/api/v1/nodes/" + node
	page := decodeResponse[inventory.MeterHealthPage](t, f.request("GET", base+"/meter-health", nil, true), 200)
	if page.Items == nil || page.Total != 0 || page.CheckedAt.IsZero() {
		t.Fatal(page)
	}
	expectStatus(t, f.request("GET", base+"/meter-health?pageSize=101", nil, true), 400)
	expectStatus(t, f.request("GET", "/api/v1/nodes/missing/meter-health", nil, true), 404)
	ctx := t.Context()
	if err := f.store.Online(ctx, node, v1.Hello{OS: "linux", Arch: "amd64", AgentVersion: "test"}); err != nil {
		t.Fatal(err)
	}
	start, _ := v1.DefaultTrafficSettings().Period(time.Now())
	for _, code := range []string{"traffic_ledger_unavailable", "traffic_calibration_limit", "traffic_cycle_changed", "traffic_unavailable", "traffic_period_changed"} {
		req := TrafficCalibrationRequest{IdempotencyKey: code, Calibration: v1.TrafficCalibration{PeriodStart: start, RXBytes: "1", TXBytes: "2"}}
		task := decodeResponse[scheduler.Task](t, f.request("POST", base+"/traffic-calibrations", req, true), 202)
		d, err := f.store.ClaimSupported(ctx, node, true)
		if err != nil || d == nil {
			t.Fatal(d, err)
		}
		reply := v1.TaskReply{TaskID: d.TaskID, Attempt: *d.Attempt, ResourceID: node, State: "failed", ErrorCode: "unknown"}
		if f.store.Reply(ctx, node, "task.result", reply) == nil {
			t.Fatal("unexpected rejection code accepted")
		}
		reply.ErrorCode = code
		reply.TrafficBefore = d.TrafficCalibration
		if f.store.Reply(ctx, node, "task.result", reply) == nil {
			t.Fatal("failure accepted with partial receipt")
		}
		reply.TrafficBefore = nil
		if err := f.store.Reply(ctx, node, "task.result", reply); err != nil {
			t.Fatal(code, err)
		}
		got, err := f.store.Task(ctx, task.ID)
		if err != nil || got.ErrorCode != code {
			t.Fatal(got.ErrorCode, err)
		}
	}
}
