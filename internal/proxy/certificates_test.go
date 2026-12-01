package proxy

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"
)

func TestCertificatePEMValidation(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	makeKey := func() *ecdsa.PrivateKey {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	caKey, leafKey := makeKey(), makeKey()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test CA"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(48 * time.Hour)}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "edge.test"}, DNSNames: []string{"edge.test"}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	issue := func(template *x509.Certificate, key *ecdsa.PrivateKey) []byte {
		der, err := x509.CreateCertificate(rand.Reader, template, ca, &key.PublicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}
		return der
	}
	caDER := issue(ca, caKey)
	root, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(root)
	wrap := func(label string, der []byte) string {
		return string(pem.EncodeToMemory(&pem.Block{Type: label, Bytes: der}))
	}
	encodeKey := func(k *ecdsa.PrivateKey) string {
		der, err := x509.MarshalPKCS8PrivateKey(k)
		if err != nil {
			t.Fatal(err)
		}
		return wrap("PRIVATE KEY", der)
	}
	leafPEM, rootPEM, key := wrap("CERTIFICATE", issue(leaf, leafKey)), wrap("CERTIFICATE", caDER), encodeKey(leafKey)
	chain := leafPEM + rootPEM
	valid, err := ParseCertificate(chain, key, now, roots)
	if err != nil || valid.Meta.LeafSHA256 == "" || valid.Leaf.VerifyHostname("edge.test") != nil {
		t.Fatal("valid server chain", err)
	}
	canonical, err := ParseCertificate(strings.ReplaceAll(chain, "\n", "\r\n"), key+"\n", now, roots)
	if err != nil || valid.ContentSHA256 != canonical.ContentSHA256 {
		t.Fatal("PEM whitespace changes content digest", err)
	}
	sec1, err := x509.MarshalECPrivateKey(leafKey)
	if err != nil {
		t.Fatal(err)
	}
	reencoded, err := ParseCertificate(chain, wrap("EC PRIVATE KEY", sec1), now, roots)
	if err != nil || reencoded.ContentSHA256 != valid.ContentSHA256 {
		t.Fatal("key encoding created a spurious renewal", err)
	}
	for _, tc := range []struct {
		chain, key string
		at         time.Time
		roots      *x509.CertPool
		want       error
	}{
		{chain, encodeKey(caKey), now, roots, CertMismatch},
		{rootPEM, encodeKey(caKey), now, roots, CertChain},
		{strings.TrimSpace(leafPEM) + rootPEM, key, now, roots, CertInvalid},
		{chain, key, now.Add(2 * time.Hour), roots, CertExpired},
		{chain, key, now, x509.NewCertPool(), CertChain},
		{"junk\n" + chain, key, now, roots, CertInvalid},
		{leafPEM + "-----BEGIN CERTIFICATE-----\nbroken\n" + rootPEM, key, now, roots, CertInvalid},
		{leafPEM + key, key, now, roots, CertInvalid},
		{chain, key + key, now, roots, CertInvalid},
		{strings.Repeat("a", MaxCertificateChainBytes+1), key, now, roots, CertInvalid},
	} {
		if _, err := ParseCertificate(tc.chain, tc.key, tc.at, tc.roots); !errors.Is(err, tc.want) {
			t.Fatalf("got %v want %v", err, tc.want)
		}
	}
}
