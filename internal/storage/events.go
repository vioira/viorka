package storage

import (
	"database/sql"
	"github.com/vioira/viorka/internal/realtime"
)

func (s *Store) Events() *realtime.Hub { return s.events }

// Only publish after the transaction is visible to readers. These are bounded
// invalidations, not an audit journal or a delivery guarantee.
func (s *Store) commitChanges(tx *sql.Tx, changes ...realtime.Change) error {
	for _, change := range changes {
		if change.AgentSessionChanged {
			s.agentSessionGeneration(change.NodeID).Add(1)
		}
		switch change.Kind {
		case "access":
			if change.UserID != "" {
				s.webSessionGeneration(change.UserID).Add(1)
			} else {
				for i := range s.webSessionGenerations {
					s.webSessionGenerations[i].Add(1)
				}
			}
		case "settings":
			s.monitoringCache.alerts.Store(nil)
			s.monitoringCache.realtime.Store(nil)
			s.monitoringCache.probes.forget("")
		case "telemetry_settings":
			s.monitoringCache.probes.forget(change.NodeID)
		case "nodes":
			s.monitoringCache.probes.forget(change.NodeID)
			s.monitoringCache.alerts.Store(nil)
			s.monitoringCache.publication.Store(nil)
		case "public_status":
			s.monitoringCache.publication.Store(nil)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, change := range changes {
		s.events.Publish(change)
	}
	return nil
}
