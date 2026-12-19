package monitoring

import (
	"context"

	v1 "github.com/vioira/viorka/protocol/v1"
)

// A reading expires with the authenticated session that produced it.
type ServiceMeterReading struct {
	Result v1.TelemetryServiceMeterResult
	Done   <-chan struct{}
}

type ServiceMeterReader interface {
	ReadServiceMeters(context.Context, string, v1.TelemetryServiceMeterRequest) (ServiceMeterReading, error)
	AgentHealth(string) AgentHealth
}

type ServiceMeterError string

const (
	MeterOffline ServiceMeterError = "offline"
	MeterLegacy  ServiceMeterError = "unavailable"
	MeterTimeout ServiceMeterError = "timeout"
	MeterChanged ServiceMeterError = "revision_mismatch"
)

func (e ServiceMeterError) Error() string { return "service meter: " + string(e) }
