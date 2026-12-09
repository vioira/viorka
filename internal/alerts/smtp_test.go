package alerts

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

func TestSMTPTransport(t *testing.T) {
	cert := httptest.NewTLSServer(nil)
	defer cert.Close()
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	for _, implicit := range []bool{false, true} {
		t.Run(fmt.Sprintf("implicit-%v", implicit), func(t *testing.T) {
			local, peer := net.Pipe()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				defer peer.Close()
				done <- func() error {
					conn := peer
					server := func() net.Conn {
						return tls.Server(peer, &tls.Config{Certificates: cert.TLS.Certificates, MinVersion: tls.VersionTLS12})
					}
					if implicit {
						conn = server()
					}
					reader := textproto.NewReader(bufio.NewReader(conn))
					reply := func(text string) error { _, err := io.WriteString(conn, text+"\r\n"); return err }
					expect := func(prefix string) error {
						line, err := reader.ReadLine()
						if err != nil {
							return err
						}
						if !strings.HasPrefix(line, prefix) {
							return fmt.Errorf("expected SMTP command %s", strings.Fields(prefix)[0])
						}
						return nil
					}
					if err := reply("220 ready"); err != nil {
						return err
					}
					if err := expect("EHLO "); err != nil {
						return err
					}
					if !implicit {
						if err := reply("250-local\r\n250 STARTTLS"); err != nil {
							return err
						}
						if err := expect("STARTTLS"); err != nil {
							return err
						}
						if err := reply("220 go ahead"); err != nil {
							return err
						}
						conn = server()
						reader = textproto.NewReader(bufio.NewReader(conn))
						if err := expect("EHLO "); err != nil {
							return err
						}
					}
					if err := reply("250-local\r\n250 AUTH PLAIN"); err != nil {
						return err
					}
					for i, cmd := range []string{"AUTH PLAIN " + base64.StdEncoding.EncodeToString([]byte("\x00sender\x00test-password")), "MAIL FROM:<sender@example.net>", "RCPT TO:<ops@example.net>"} {
						if err := expect(cmd); err != nil {
							return err
						}
						code := "250 OK"
						if i == 0 {
							code = "235 authenticated"
						}
						if err := reply(code); err != nil {
							return err
						}
					}
					if err := expect("DATA"); err != nil {
						return err
					}
					if err := reply("354 data"); err != nil {
						return err
					}
					data, err := reader.ReadDotBytes()
					if err != nil {
						return err
					}
					if !strings.Contains(string(data), base64.StdEncoding.EncodeToString([]byte("测试正文"))) || strings.Contains(string(data), "\nInjected:") {
						return fmt.Errorf("invalid MIME body or header injection")
					}
					return reply("250 accepted")
				}()
			}()
			ch := Channel{SMTPUser: "sender", SMTPFrom: "sender@example.net", Target: "ops@example.net"}
			result := submitSMTP(ctx, local, &tls.Config{RootCAs: roots, ServerName: "example.com", MinVersion: tls.VersionTLS12}, implicit, ch, "test-password", Message{"标题\r\nInjected: x", "测试正文"})
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if !result.Accepted {
				t.Fatal(result)
			}
		})
	}
}
