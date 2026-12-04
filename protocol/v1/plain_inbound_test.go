package v1

import (
	"strings"
	"testing"
)

func TestPlainProxyInbound(t *testing.T) {
	for _, name := range []string{"sing-box", "xray"} {
		for _, protocol := range []string{"socks5", "http"} {
			service := EngineService{ID: "lan", Name: "LAN", Protocol: protocol, ListenHost: "127.0.0.1", ListenPort: 1080, Username: "lan", Password: "p:a-ss"}
			command := EngineCommand{Name: name, Version: EngineMinimumVersion(name), Revision: 1, RunIntent: "running", Services: []*EngineService{&service}}
			if err := command.Validate("engine.apply"); err != nil || InboundNetwork(protocol) != "tcp" {
				t.Fatalf("%s/%s inbound: %v", name, protocol, err)
			}
			for _, change := range []func(*EngineService){
				func(s *EngineService) { s.Username = "" },
				func(s *EngineService) { s.Password = "" },
				func(s *EngineService) { s.Username = "user:name" },
				func(s *EngineService) { s.Username = strings.Repeat("a", 256) },
				func(s *EngineService) { s.Password = strings.Repeat("a", 256) },
				func(s *EngineService) { s.Password = "hello\nworld" },
				func(s *EngineService) { s.Method = "aes-128-gcm" },
				func(s *EngineService) { s.TargetHost = "example.com" },
				func(s *EngineService) { s.TargetPort = 80 },
				func(s *EngineService) { s.Uuid = "id" },
				func(s *EngineService) { s.ServerName = "example.com" },
				func(s *EngineService) { s.PrivateKey = "key" },
				func(s *EngineService) { s.ShortIds = []string{"ab"} },
				func(s *EngineService) { s.CertificateID = "cert_lan" },
				func(s *EngineService) { s.CertificateSource = "local" },
			} {
				invalid := service
				change(&invalid)
				command.Services = []*EngineService{&invalid}
				if command.Validate("engine.apply") == nil {
					t.Fatalf("%s/%s accepted incompatible fields", name, protocol)
				}
			}
			command.Name = "realm"
			command.Services = []*EngineService{&service}
			if command.Validate("engine.apply") == nil {
				t.Fatalf("Realm accepted %s", protocol)
			}
		}
	}
}
