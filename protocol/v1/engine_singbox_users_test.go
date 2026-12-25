package v1

import (
	"encoding/base64"
	"strconv"
	"strings"
	"testing"
)

func TestSingboxSharedServiceCredentials(t *testing.T) {
	key := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	userKey := base64.StdEncoding.EncodeToString([]byte("abcdef0123456789"))
	uuid := "0514a3a2-aa50-49b1-9c90-3996dd481aca"
	tests := []struct {
		name  string
		svc   EngineService
		grant EngineSingboxGrantChange
	}{
		{"VLESS", EngineService{ServerName: "example.com", TargetHost: "example.com", TargetPort: 443, PrivateKey: strings.Repeat("A", 43), ShortIds: []string{"0102"}}, EngineSingboxGrantChange{Uuid: uuid}},
		{"Hysteria2", EngineService{Protocol: "hysteria2", ServerName: "example.com"}, EngineSingboxGrantChange{Password: "grant-password"}},
		{"TUIC", EngineService{Protocol: "tuic", ServerName: "example.com"}, EngineSingboxGrantChange{Uuid: uuid, Password: "grant-password"}},
		{"SOCKS5", EngineService{Protocol: "socks5"}, EngineSingboxGrantChange{Username: "alice", Password: "grant-password"}},
		{"HTTP", EngineService{Protocol: "http"}, EngineSingboxGrantChange{Username: "alice", Password: "grant-password"}},
		{"SS", EngineService{Protocol: "shadowsocks", Method: "aes-128-gcm"}, EngineSingboxGrantChange{Password: "grant-password"}},
		{"SS2022", EngineService{Protocol: "shadowsocks", Method: "2022-blake3-aes-128-gcm", Password: key}, EngineSingboxGrantChange{Password: userKey}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := tt.svc
			if IsQUICInbound(svc.Protocol) {
				version := uint64(1)
				svc.CertificateID, svc.CertificateSource = "cert_site", "panel"
				svc.CertificateVersion, svc.CertificateSHA256 = &version, strings.Repeat("a", 64)
			}
			svc.ID, svc.Name, svc.ListenHost, svc.ListenPort, svc.Enabled = "service", "Service", "127.0.0.1", 4000, true
			svc.SharedUsers = true
			cmd := EngineCommand{Name: "sing-box", Version: EngineMinimumVersion("sing-box"), Revision: 1, RunIntent: "running", SingboxMetering: true, Services: []*EngineService{&svc}}
			if err := cmd.Validate("engine.apply"); err != nil || !ValidSingboxSharedCredentials(&svc, &tt.grant) {
				t.Fatalf("valid shared service failed validation: %v", err)
			}
			cmd.SingboxMetering = false
			if cmd.Validate("engine.apply") == nil {
				t.Fatal("shared service bypassed the instance opt-in")
			}
			if ValidSingboxSharedCredentials(&svc, &EngineSingboxGrantChange{}) {
				t.Fatal("accepted an empty credential")
			}
			svc.SharedUsers = false
			if ValidSingboxSharedCredentials(&svc, &tt.grant) {
				t.Fatal("accepted a grant for a service-level listener")
			}
		})
	}
	if SingboxSharedServiceSupported("shadowsocks", "2022-blake3-chacha20-poly1305") {
		t.Fatal("enabled an unsupported SS2022 method")
	}
	ss := EngineService{Protocol: "shadowsocks", SharedUsers: true, Method: "2022-blake3-aes-128-gcm", Password: key}
	if ValidSingboxSharedCredentials(&ss, &EngineSingboxGrantChange{Password: key}) || ValidSingboxSharedCredentials(&ss, &EngineSingboxGrantChange{Password: key + ":" + userKey}) {
		t.Fatal("accepted a duplicate server key or a client-format key in the user slot")
	}
}

func TestSingboxUserBatchFences(t *testing.T) {
	grant := EngineSingboxGrantChange{ServiceID: "svc", GrantID: "grant", Version: 3, CredentialVersion: 2, Action: "ensure", Password: "secret"}
	batch := EngineSingboxUserBatch{BatchID: strings.Repeat("a", 32), Action: "sync", Changes: []*EngineSingboxGrantChange{&grant}}
	cmd := EngineCommand{Name: "sing-box", Version: EngineMinimumVersion("sing-box"), Revision: 4, RunIntent: "running", SingboxUsers: &batch}
	if err := cmd.Validate(EngineSingboxUserOperation); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*EngineCommand, *EngineSingboxUserBatch, *EngineSingboxGrantChange){
		func(c *EngineCommand, _ *EngineSingboxUserBatch, _ *EngineSingboxGrantChange) { c.Revision = 0 },
		func(c *EngineCommand, _ *EngineSingboxUserBatch, _ *EngineSingboxGrantChange) { c.Name = "xray" },
		func(_ *EngineCommand, b *EngineSingboxUserBatch, g *EngineSingboxGrantChange) {
			b.Changes = append(b.Changes, g)
		},
		func(_ *EngineCommand, b *EngineSingboxUserBatch, _ *EngineSingboxGrantChange) { b.Action = "inspect" },
		func(_ *EngineCommand, _ *EngineSingboxUserBatch, g *EngineSingboxGrantChange) {
			g.CredentialVersion = g.Version + 1
		},
		func(_ *EngineCommand, _ *EngineSingboxUserBatch, g *EngineSingboxGrantChange) { g.Action = "revoke" },
	} {
		c, b, g := cmd, batch, grant
		c.SingboxUsers, b.Changes = &b, []*EngineSingboxGrantChange{&g}
		change(&c, &b, &g)
		if c.Validate(EngineSingboxUserOperation) == nil {
			t.Fatal("accepted an invalid batch")
		}
	}
	batch.Action, batch.Changes = "inspect", nil
	if err := cmd.Validate(EngineSingboxUserOperation); err != nil {
		t.Fatalf("read-only inspection rejected: %v", err)
	}
	batch.Action = "sync"
	for i := range MaxSingboxUserChanges {
		g := grant
		g.GrantID = "grant_" + strconv.Itoa(i)
		g.Password = strings.Repeat("p", 1024)
		batch.Changes = append(batch.Changes, &g)
	}
	if cmd.Validate(EngineSingboxUserOperation) == nil {
		t.Fatal("accepted a batch exceeding the management channel budget")
	}
}

func TestSingboxMeterReceiptValidation(t *testing.T) {
	request := EngineSingboxUserBatch{BatchID: strings.Repeat("a", 32), Action: "settle"}
	command := EngineCommand{Name: "sing-box", Version: EngineMinimumVersion("sing-box"), Revision: 4, RunIntent: "stopped", SingboxUsers: &request}
	meter := &EngineSingboxCounter{ServiceID: "svc", GrantID: "grant", CredentialVersion: 2, Generation: strings.Repeat("b", 32), Uplink: 21, Downlink: 15}
	request.Settled = []*EngineSingboxCounter{meter}
	if err := command.Validate(EngineSingboxUserOperation); err != nil {
		t.Fatal(err)
	}
	request.Settled = append(request.Settled, meter)
	if command.Validate(EngineSingboxUserOperation) == nil {
		t.Fatal("duplicate tail acknowledgement was accepted")
	}
	request.Settled = request.Settled[:1]
	meter.Missing = true
	if command.Validate(EngineSingboxUserOperation) == nil {
		t.Fatal("a missing tail was accepted with measured bytes")
	}
	meter.Missing = false
	grant := &EngineSingboxGrantState{ServiceID: "svc", GrantID: "grant", Version: 3, CredentialVersion: 2, Present: true, Meter: meter}
	reply := &EngineSingboxBatchResult{BatchID: request.BatchID, State: "applied", Grants: []*EngineSingboxGrantState{grant}}
	if !ValidSingboxBatchResult(reply) {
		t.Fatal("a matched grant and meter were rejected")
	}
	meter.GrantID = "other"
	if ValidSingboxBatchResult(reply) {
		t.Fatal("accepted a baseline for a different grant")
	}
}
