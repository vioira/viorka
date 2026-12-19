package v1

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func TestSingboxAdmissionContract(t *testing.T) {
	epoch := strings.Repeat("a", 32)
	version, newer := uint64(3), uint64(4)
	dedicated := &EngineSingboxBlock{ServiceID: "east", Assignment: epoch, Reason: "listener_meter_waiting"}
	shared := &EngineSingboxBlock{GrantID: "shared", Version: &version, CredentialVersion: &version, Reason: "grant_meter_stale"}
	p := &EngineSingboxAdmission{Sequence: 1, Blocks: []*EngineSingboxBlock{dedicated, shared}}
	cmd := EngineCommand{Name: "sing-box", Version: EngineMinimumVersion("sing-box"), Revision: 2, RunIntent: "running", Services: []*EngineService{}, SingboxAdmission: p}
	hash := p.Digest()
	p.Inspect = true
	if hash != p.Digest() || cmd.Validate(EngineSingboxAdmissionOperation) != nil || cmd.Validate("engine.apply") == nil {
		t.Fatal("mixing a config mutation or changing identity on inspection")
	}
	for _, modify := range []func(*EngineCommand){
		func(c *EngineCommand) { c.SingboxAdmission = nil },
		func(c *EngineCommand) { c.Services = []*EngineService{{ID: "other"}} },
		func(c *EngineCommand) { c.Revision = 0 },
		func(c *EngineCommand) { c.SingboxUsers = &EngineSingboxUserBatch{} },
		func(c *EngineCommand) { c.IncludeConfig = true },
		func(c *EngineCommand) { c.Name = "xray"; c.Version = EngineMinimumVersion("xray") },
	} {
		bad := cmd
		modify(&bad)
		if bad.Validate(EngineSingboxAdmissionOperation) == nil {
			t.Fatal("accepted a mixed or unbound command")
		}
	}
	for i, blocks := range [][]*EngineSingboxBlock{
		nil, {nil}, {dedicated, dedicated}, {shared, shared},
		{{GrantID: "shared", ServiceID: "east", Reason: "expired"}},
		{{GrantID: "shared", Version: &version, CredentialVersion: &newer, Reason: "expired"}},
		{{GrantID: "shared", Version: &version, CredentialVersion: &version, Reason: "listener_meter_stale"}},
		{{ServiceID: "east", Assignment: epoch, Reason: "grant_meter_stale"}},
		{{ServiceID: "east", Reason: "expired"}},
		{{ServiceID: "127.0.0.1:80", Assignment: epoch, Reason: "exhausted"}},
		{{ServiceID: "east", Assignment: epoch, Reason: "unknown"}},
	} {
		if (&EngineSingboxAdmission{Sequence: 1, Blocks: blocks}).Valid() {
			t.Fatalf("invalid set %d accepted", i)
		}
	}
	p.Blocks = []*EngineSingboxBlock{}
	if !p.Valid() || p.Digest() == hash {
		t.Fatal("explicit release is not distinguishable")
	}
	p.Sequence = 1 << 53
	if p.Valid() {
		t.Fatal("out-of-range sequence")
	}
	p.Sequence = 2
	result := &EngineSingboxAdmissionResult{Sequence: p.Sequence, PolicySHA256: p.Digest(), SampledAt: time.Now().UTC(), State: "applied"}
	m := &EngineSingboxAdmissionMeter{GrantID: "shared", Epoch: epoch, Up: 298, Down: 201}
	result.Meters = []*EngineSingboxAdmissionMeter{m}
	if !result.Valid() {
		t.Fatal("valid receipt rejected")
	}
	for i, meters := range [][]*EngineSingboxAdmissionMeter{
		{nil}, {m, m}, {{GrantID: "a", ServiceID: "b", Epoch: epoch}}, {{ServiceID: "a", Down: 3, Epoch: epoch}}, {{GrantID: "a", Up: math.MaxUint64, Epoch: epoch}}, {{GrantID: "a"}},
	} {
		result.Meters = meters
		if result.Valid() {
			t.Fatalf("invalid meter %d accepted", i)
		}
	}
	result.State = "drift"
	result.Meters = []*EngineSingboxAdmissionMeter{m}
	if result.Valid() {
		t.Fatal("drift is not a settlement")
	}
}

func TestSingboxAdmissionCapacity(t *testing.T) {
	p := &EngineSingboxAdmission{Sequence: 1}
	version := uint64(1<<53 - 1)
	receipt := &EngineSingboxAdmissionResult{Sequence: 1, SampledAt: time.Now().UTC(), State: "applied"}
	epoch := strings.Repeat("a", 32)
	for i := range MaxSingboxActiveGrants + 32 {
		id := fmt.Sprintf("%064x", i+1)
		if i < MaxSingboxActiveGrants {
			p.Blocks = append(p.Blocks, &EngineSingboxBlock{GrantID: id, Reason: "grant_meter_stale", Version: &version, CredentialVersion: &version})
			receipt.Meters = append(receipt.Meters, &EngineSingboxAdmissionMeter{GrantID: id, Epoch: epoch, Up: math.MaxInt64, Down: math.MaxInt64})
		} else {
			p.Blocks = append(p.Blocks, &EngineSingboxBlock{ServiceID: id, Assignment: epoch, Reason: "listener_meter_waiting"})
			receipt.Meters = append(receipt.Meters, &EngineSingboxAdmissionMeter{ServiceID: id, Epoch: epoch, Up: math.MaxInt64})
		}
	}
	receipt.PolicySHA256 = p.Digest()
	if !p.Valid() || !receipt.Valid() {
		t.Fatal("maximum managed policy or receipt exceeds wire budget")
	}
	p.Blocks = append(p.Blocks, &EngineSingboxBlock{ServiceID: "extra", Assignment: epoch, Reason: "expired"})
	if p.Valid() {
		t.Fatal("accepted too many listeners")
	}
}
