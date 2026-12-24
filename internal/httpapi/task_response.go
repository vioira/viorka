package httpapi

import (
	"encoding/json"

	"github.com/vioira/viorka/internal/agentupdate"
	"github.com/vioira/viorka/internal/scheduler"
)

// TaskResponse keeps display names in the REST boundary, separate from dispatch operations.
type TaskResponse struct {
	RelayProbe      *scheduler.TaskRelayProbe    `json:"relay_probe,omitempty"`
	AttemptEvents   []scheduler.TaskAttemptEvent `json:"attempt_events,omitempty" doc:"Panel-recorded dispatch, acceptance and running transitions for task details"`
	InspectEngineID string                       `json:"inspect_engine_id,omitempty" doc:"Bound engine for a separate read-only inspection after an unknown outcome"`
	BlockedReason   string                       `json:"blocked_reason,omitempty"`
	AgentUpdate     *agentupdate.TaskInfo        `json:"agent_update,omitempty"`
	ID              string                       `json:"id"`
	NodeID          string                       `json:"node_id"`
	Operation       string                       `json:"operation"`
	IdempotencyKey  string                       `json:"idempotency_key"`
	State           string                       `json:"state"`
	Attempt         uint64                       `json:"attempt"`
	DeadlineAt      string                       `json:"deadline_at"`
	Result          json.RawMessage              `json:"result"`
	NodeName        string                       `json:"node_name"`
	MaxAttempts     uint64                       `json:"max_attempts"`
	CreatedAt       string                       `json:"created_at"`
	UpdatedAt       string                       `json:"updated_at"`
	ErrorCode       string                       `json:"error_code"`
	OperationName   string                       `json:"operation_name" doc:"Human-readable Chinese task type; unknown operations retain their code"`
}

type TaskPageResponse struct {
	Items []TaskResponse `json:"items"`
	Total int            `json:"total"`
}

func taskResponse(task scheduler.Task) TaskResponse {
	if task.Operation == "engine.inspect" && len(task.Result) > 0 {
		var result map[string]json.RawMessage
		if json.Unmarshal(task.Result, &result) == nil {
			delete(result, "configuration_encrypted")
			delete(result, "recovery_encrypted")
			var engine map[string]json.RawMessage
			if json.Unmarshal(result["engine"], &engine) == nil {
				delete(engine, "configuration")
				delete(engine, "recovery")
				result["engine"], _ = json.Marshal(engine)
			}
			task.Result, _ = json.Marshal(result)
		}
	}
	return TaskResponse{
		RelayProbe:      task.RelayProbe,
		AttemptEvents:   task.AttemptEvents,
		InspectEngineID: task.InspectEngineID,
		BlockedReason:   task.BlockedReason, AgentUpdate: task.AgentUpdate, ID: task.ID,
		NodeID:         task.NodeID,
		Operation:      task.Operation,
		IdempotencyKey: task.IdempotencyKey,
		State:          task.State,
		Attempt:        task.Attempt,
		DeadlineAt:     task.DeadlineAt,
		Result:         task.Result,
		NodeName:       task.NodeName,
		MaxAttempts:    task.MaxAttempts,
		CreatedAt:      task.CreatedAt,
		UpdatedAt:      task.UpdatedAt,
		ErrorCode:      task.ErrorCode,
		OperationName:  taskOperationName(task.Operation, task.RelayProbe),
	}
}

func taskResponses(tasks []scheduler.Task) []TaskResponse {
	items := make([]TaskResponse, len(tasks))
	for i, task := range tasks {
		items[i] = taskResponse(task)
	}
	return items
}

func taskOperationName(operation string, probe *scheduler.TaskRelayProbe) string {
	switch operation {
	case "agent.update":
		return "更新 Agent"
	case "node.inspect":
		return "检查节点"
	case "traffic.calibrate":
		return "校准节点流量"
	case "engine.install":
		return "安装引擎"
	case "engine.upgrade":
		return "升级引擎"
	case "engine.start":
		return "启动引擎"
	case "engine.stop":
		return "停止引擎"
	case "engine.uninstall":
		return "卸载引擎"
	case "engine.apply":
		return "应用引擎配置"
	case "engine.inspect":
		if probe != nil {
			return "中转线路探测"
		}
		return "检查引擎"
	case "engine.recover":
		return "核对可恢复的托管引擎"
	case "engine.singbox.admission":
		return "同步 sing-box 配额暂停与恢复"
	case "engine.singbox.users":
		return "同步共享授权与计量"
	default:
		return operation
	}
}
