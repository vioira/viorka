package httpapi

import (
	"strings"
	"testing"

	"github.com/vioira/viorka/internal/scheduler"
)

func TestTaskResponseOperationNames(t *testing.T) {
	probe := &scheduler.TaskRelayProbe{Source: "auto", Listen: "passed", Dial: "timeout"}
	got := taskResponse(scheduler.Task{Operation: "engine.inspect", State: "succeeded", RelayProbe: probe})
	if got.OperationName != "中转线路探测" || got.Operation != "engine.inspect" || got.RelayProbe != probe || got.State != "succeeded" {
		t.Fatalf("unexpected probe response: %+v", got)
	}
	for operation, name := range map[string]string{
		"node.inspect":      "检查节点",
		"traffic.calibrate": "校准节点流量",
		"engine.install":    "安装引擎",
		"engine.upgrade":    "升级引擎",
		"engine.start":      "启动引擎",
		"engine.stop":       "停止引擎",
		"engine.uninstall":  "卸载引擎",
		"engine.apply":      "应用引擎配置",
		"engine.inspect":    "检查引擎",
		"future.operation":  "future.operation",
	} {
		t.Run(operation, func(t *testing.T) {
			got := taskResponse(scheduler.Task{ID: "task", Operation: operation})
			if got.OperationName != name || got.Operation != operation || got.ID != "task" {
				t.Fatalf("unexpected task response: %+v", got)
			}
		})
	}
}

func TestTaskResponseOmitsRecoveryObservation(t *testing.T) {
	for _, result := range []string{
		`{"recovery_encrypted":"encrypted-payload","engine":{"name":"sing-box","recovery":{"command":{"uuid":"secret"}}}}`,
		`{"recovery_encrypted":"encrypted-payload"}`,
	} {
		response := taskResponse(scheduler.Task{Operation: "engine.inspect", Result: []byte(result)})
		if strings.Contains(string(response.Result), "recovery") || strings.Contains(string(response.Result), "secret") || strings.Contains(string(response.Result), "encrypted-payload") {
			t.Fatalf("recovery exposed through ordinary task response: %s", response.Result)
		}
	}
}

func TestTaskResponseOmitsNativeConfiguration(t *testing.T) {
	response := taskResponse(scheduler.Task{Operation: "engine.inspect", Result: []byte(`{"configuration_encrypted":"encrypted-payload","engine":{"name":"realm","status":"running","configuration":{"revision":1,"files":[{"name":"config.toml","content":"node-specific configuration"}]}}}`)})
	if strings.Contains(string(response.Result), "configuration") {
		t.Fatal("configuration exposed through ordinary task response")
	}
	if !strings.Contains(string(response.Result), "running") {
		t.Fatal("task state lost")
	}
}

func TestTaskResponseRetainsInspectionAndTimeline(t *testing.T) {
	event := scheduler.TaskAttemptEvent{Attempt: 1, State: "accepted", RecordedAt: "2026-12-15T00:00:03Z"}
	response := taskResponse(scheduler.Task{
		Operation: "engine.stop", State: "failed", ErrorCode: "engine_result_unknown", Attempt: 1,
		AttemptEvents: []scheduler.TaskAttemptEvent{event}, InspectEngineID: "sing",
	})
	if response.InspectEngineID != "sing" || len(response.AttemptEvents) != 1 || response.AttemptEvents[0] != event {
		t.Fatalf("missing task detail: %+v", response)
	}
}
