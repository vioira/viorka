package alerts

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"
)

func mailbox(value string) bool {
	a, err := mail.ParseAddress(value)
	return err == nil && a.Address == value && len(value) <= 254 && !strings.ContainsAny(value, "\r\n")
}
func (ch Channel) validSMTP() bool {
	host, port, err := net.SplitHostPort(ch.SMTPServer)
	n, e := strconv.ParseUint(port, 10, 16)
	return err == nil && e == nil && n > 0 && publicHost(host) && mailbox(ch.SMTPFrom) && mailbox(ch.Target) && len(ch.SMTPUser) > 0 && len(ch.SMTPUser) <= 254 && !strings.ContainsAny(ch.SMTPUser, "\r\n\x00")
}
func smtpOutcome(err error) SendResult {
	var reply *textproto.Error
	retry := !errors.As(err, &reply) || reply.Code/100 == 4
	return SendResult{Retry: retry, Detail: "SMTP 投递失败，请检查服务器、凭证与收件人"}
}

func sendSMTP(ctx context.Context, ch Channel, password string, m Message) SendResult {
	if !ch.validSMTP() || !ch.ValidSecret(password) {
		return SendResult{Detail: "SMTP 配置无效"}
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	host, port, _ := net.SplitHostPort(ch.SMTPServer)
	conn, err := dialPublicProxy(ctx, "tcp", ch.SMTPServer)
	if err != nil {
		return smtpOutcome(err)
	}
	cfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	return submitSMTP(ctx, conn, cfg, port == "465", ch, password, m)
}

// Submit a message over an already checked destination. Authenticate only after
// TLS negotiation and report success only after the DATA acknowledgement.
func submitSMTP(ctx context.Context, conn net.Conn, cfg *tls.Config, implicitTLS bool, ch Channel, password string, m Message) SendResult {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return smtpOutcome(err)
	}
	var remote net.Conn = conn
	if implicitTLS {
		remote = tls.Client(conn, cfg)
	}
	client, err := smtp.NewClient(remote, cfg.ServerName)
	if err != nil {
		return smtpOutcome(err)
	}
	defer client.Close()
	if !implicitTLS {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return SendResult{Detail: "SMTP 服务器未提供 STARTTLS"}
		}
		if err = client.StartTLS(cfg); err != nil {
			return smtpOutcome(err)
		}
	}
	if err = client.Auth(smtp.PlainAuth("", ch.SMTPUser, password, cfg.ServerName)); err != nil {
		return smtpOutcome(err)
	}
	if err = client.Mail(ch.SMTPFrom); err != nil {
		return smtpOutcome(err)
	}
	if err = client.Rcpt(ch.Target); err != nil {
		return smtpOutcome(err)
	}
	data, err := client.Data()
	if err != nil {
		return smtpOutcome(err)
	}
	subject := strings.Join(strings.Fields(m.Title), " ")
	_, err = fmt.Fprintf(data, "Date: %s\r\nFrom: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n", time.Now().Format(time.RFC1123Z), ch.SMTPFrom, ch.Target, mime.BEncoding.Encode("UTF-8", subject))
	if err != nil {
		return smtpOutcome(err)
	}
	body := base64.StdEncoding.EncodeToString([]byte(m.Body))
	for len(body) > 0 {
		n := min(76, len(body))
		if _, err = fmt.Fprint(data, body[:n], "\r\n"); err != nil {
			return smtpOutcome(err)
		}
		body = body[n:]
	}
	if err = data.Close(); err != nil {
		return smtpOutcome(err)
	}
	return SendResult{Accepted: true, Detail: "SMTP 服务器已接受邮件"}
}
