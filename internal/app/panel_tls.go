package app

import (
	"crypto/tls"
	"sync/atomic"
)

// A handshake always sees a complete, validated key pair.
type panelCertificate struct {
	current atomic.Pointer[tls.Certificate]
}

func (c *panelCertificate) reload(certPath, keyPath string) error {
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return err
	}
	c.current.Store(&pair)
	return nil
}
func (c *panelCertificate) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	return c.current.Load(), nil
}
