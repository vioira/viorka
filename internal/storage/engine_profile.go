package storage

import (
	"context"
	"database/sql"
	"strings"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func sessionEngineProfile(caps []string) (string, error) {
	var profile string
	for _, capability := range caps {
		if name, ok := strings.CutPrefix(capability, "engine.profile."); ok {
			name, ok = strings.CutSuffix(name, ".v1")
			if !ok || !proxy.ValidEngine(name) || profile != "" {
				return "", auth.ErrInvalid
			}
			profile = name
		}
	}
	return profile, nil
}

func checkEngineProfile(profile, name, operation string) error {
	if profile == "" || profile == name || operation == v1.EngineRecoverOperation || operation == "engine.stop" || operation == "engine.uninstall" {
		return nil
	}
	return proxy.EngineProfileMismatch(profile)
}

// Update only queued operations. Never change a lease, attempt or uncertain
// result when a different Agent configuration connects to the same node.
func updateEngineBlocks(ctx context.Context, tx *sql.Tx, node string) (bool, error) {
	result, err := tx.ExecContext(ctx, `WITH blocks AS (
		SELECT t.id, CASE
		 WHEN n.agent_management_connected=1 AND (n.engine_capable=0 OR
		   (t.task_type='engine.recover' AND n.engine_recovery_capable=0)) THEN 'engine_unavailable'
		 WHEN n.agent_management_connected=1 AND n.engine_profile!='' AND e.name!=n.engine_profile
		   AND o.operation NOT IN ('engine.stop','engine.uninstall','engine.recover') THEN 'engine_profile_mismatch'
		 WHEN t.last_error IN ('engine_profile_mismatch','engine_unavailable') THEN NULL
		 ELSE t.last_error END AS reason
		FROM tasks t JOIN nodes n ON n.id=t.node_id
		LEFT JOIN engine_operations o ON o.task_id=t.id LEFT JOIN engines e ON e.id=o.engine_id
		WHERE t.node_id=? AND t.state='queued' AND (o.task_id IS NOT NULL OR t.task_type='engine.recover'))
		UPDATE tasks SET last_error=blocks.reason FROM blocks
		WHERE tasks.id=blocks.id AND coalesce(tasks.last_error,'')!=coalesce(blocks.reason,'')`, node)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count > 0, err
}
