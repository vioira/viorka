package proxy

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"net"
	"slices"
	"strings"
	"time"
)

type CertificateError string

func (e CertificateError) Error() string { return string(e) }

const (
	CertInvalid          CertificateError = "certificate_invalid_pem"
	CertMismatch         CertificateError = "certificate_key_mismatch"
	CertExpired          CertificateError = "certificate_expired"
	CertRevoked          CertificateError = "certificate_revoked"
	CertChain            CertificateError = "certificate_chain_invalid"
	CertSNI              CertificateError = "certificate_sni_missing"
	CertMissing          CertificateError = "certificate_not_found"
	CertName             CertificateError = "certificate_name_conflict"
	CertStale            CertificateError = "certificate_version_stale"
	CertReadonly         CertificateError = "certificate_source_readonly"
	CertInUse            CertificateError = "certificate_in_use"
	CertNotGranted       CertificateError = "certificate_node_not_granted"
	CertPresetDomains    CertificateError = "certificate_preset_domains"
	CertPresetBinding    CertificateError = "certificate_preset_binding"
	CertSNIMismatch      CertificateError = "certificate_sni_mismatch"
	CertGrantInUse       CertificateError = "certificate_grant_in_use"
	CertUnsupported      CertificateError = "certificate_capability_unsupported"
	CertNoDirectory      CertificateError = "certificate_dir_unconfigured"
	CertScanning         CertificateError = "certificate_scan_running"
	CertDirectoryPresent CertificateError = "certificate_directory_present"
	CertScanIO           CertificateError = "certificate_scan_io"
	CertScanStale        CertificateError = "certificate_scan_settings_stale"
)

const MaxCertificateChainBytes = 64 << 10
const MaxCertificateKeyBytes = 16 << 10

// Private material never belongs to a response DTO.
type CertificateMaterial struct {
	Meta          CertificateVersionMeta
	Leaf          *x509.Certificate `json:"-"`
	Chain, Key    []byte            `json:"-"`
	ContentSHA256 string            `json:"-"`
}

// pem.Decode skips damaged or unrelated prefixes. Isolate each block first so
// invalid input cannot be silently discarded ahead of a later valid block.
func certificateBlock(raw []byte) (*pem.Block, []byte) {
	line, _, ok := bytes.Cut(raw, []byte("\n"))
	line = bytes.TrimSuffix(line, []byte("\r"))
	if !ok || !bytes.HasPrefix(line, []byte("-----BEGIN ")) || !bytes.HasSuffix(line, []byte("-----")) {
		return nil, nil
	}
	end := bytes.Replace(line, []byte("BEGIN "), []byte("END "), 1)
	i := bytes.Index(raw, append([]byte("\n"), end...))
	if i < 0 {
		return nil, nil
	}
	i += 1 + len(end)
	if i < len(raw) && raw[i] != '\r' && raw[i] != '\n' || bytes.Contains(raw[len(line):i], []byte("-----BEGIN ")) {
		return nil, nil
	}
	block, left := pem.Decode(raw[:i])
	if block == nil || len(left) != 0 || len(block.Headers) != 0 {
		return nil, nil
	}
	return block, bytes.TrimSpace(raw[i:])
}
func ParseCertificate(chain, key string, now time.Time, roots *x509.CertPool) (CertificateMaterial, error) {
	var m CertificateMaterial
	if len(chain) > MaxCertificateChainBytes || len(key) > MaxCertificateKeyBytes {
		return m, CertInvalid
	}
	pool := x509.NewCertPool()
	var prev *x509.Certificate
	rest := bytes.TrimSpace([]byte(chain))
	for count := 0; len(rest) > 0; count++ {
		block, next := certificateBlock(rest)
		if count >= 8 || block == nil || block.Type != "CERTIFICATE" {
			return m, CertInvalid
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return m, CertInvalid
		}
		if prev == nil {
			m.Leaf = cert
		} else {
			if prev.CheckSignatureFrom(cert) != nil {
				return m, CertChain
			}
			pool.AddCert(cert)
		}
		prev = cert
		m.Chain = append(m.Chain, pem.EncodeToMemory(block)...)
		rest = next
	}
	b, rest := certificateBlock(bytes.TrimSpace([]byte(key)))
	if m.Leaf == nil || b == nil || len(rest) != 0 {
		return m, CertInvalid
	}
	// The private key encoding can change during renewal. Normalize it so
	// switching between SEC1/PKCS#1 and PKCS#8 alone never restarts an engine.
	var privateKey any
	var err error
	switch b.Type {
	case "PRIVATE KEY":
		privateKey, err = x509.ParsePKCS8PrivateKey(b.Bytes)
	case "EC PRIVATE KEY":
		privateKey, err = x509.ParseECPrivateKey(b.Bytes)
	case "RSA PRIVATE KEY":
		privateKey, err = x509.ParsePKCS1PrivateKey(b.Bytes)
	default:
		return m, CertInvalid
	}
	if err != nil {
		return m, CertInvalid
	}
	der, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		return m, CertInvalid
	}
	m.Key = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if _, err := tls.X509KeyPair(m.Chain, m.Key); err != nil {
		return m, CertMismatch
	}
	leaf := m.Leaf
	if leaf.IsCA || len(leaf.DNSNames) == 0 {
		return m, CertChain
	}
	if now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
		return m, CertExpired
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: pool, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
		return m, CertChain
	}
	leafHash := sha256.Sum256(leaf.Raw)
	hash := sha256.New()
	hash.Write(m.Chain)
	hash.Write([]byte("\n"))
	hash.Write(m.Key)
	m.ContentSHA256 = hex.EncodeToString(hash.Sum(nil))
	domains := append([]string{}, leaf.DNSNames...)
	slices.Sort(domains)
	issuer := leaf.Issuer.CommonName
	if issuer == "" {
		issuer = strings.Join(leaf.Issuer.Organization, ", ")
	}
	m.Meta = CertificateVersionMeta{LeafSHA256: hex.EncodeToString(leafHash[:]), Issuer: issuer, SubjectCN: leaf.Subject.CommonName, SerialNumber: leaf.SerialNumber.Text(16), Domains: slices.Compact(domains), NotBefore: leaf.NotBefore.UTC().Format(time.RFC3339), NotAfter: leaf.NotAfter.UTC().Format(time.RFC3339)}
	return m, nil
}

// CertificateDNSNames returns selectable DNS SANs, excluding addresses and malformed patterns.
func CertificateDNSNames(domains []string) []string {
	names := make([]string, 0, len(domains))
	for _, domain := range domains {
		domain = strings.ToLower(domain)
		host := strings.TrimPrefix(domain, "*.")
		if len(domain) <= 253 && validEndpointHost(host) && net.ParseIP(host) == nil {
			names = append(names, domain)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// A wildcard is contained only by the same wildcard. An exact name can also
// be covered by a wildcard for its immediate parent.
func CertificateDomainsWithin(names, allowed []string) bool {
	if len(names) == 0 || len(allowed) == 0 {
		return false
	}
	scope := &x509.Certificate{DNSNames: allowed}
	for _, name := range names {
		if strings.HasPrefix(name, "*.") {
			if !slices.Contains(allowed, name) {
				return false
			}
		} else if scope.VerifyHostname(name) != nil {
			return false
		}
	}
	return true
}

// ValidatePresetCertificate checks the preset scope separately from the node's actual version.
func ValidatePresetCertificate(p PresetConfig, service Service) error {
	if p.CertificateID == "" {
		return nil
	}
	if service.CertificateID != p.CertificateID {
		return CertPresetBinding
	}
	if (&x509.Certificate{DNSNames: p.CertificateDomains}).VerifyHostname(service.ServerName) != nil {
		return CertSNIMismatch
	}
	return nil
}

func (e CertificateError) Message() string {
	switch e {
	case CertInvalid:
		return "无法解析证书或私钥，请检查 PEM 格式和文件大小。"
	case CertMismatch:
		return "私钥与叶子证书不匹配，请选择同一对证书和私钥。"
	case CertExpired:
		return "证书尚未生效或已过期，请检查证书有效期。"
	case CertRevoked:
		return "此证书版本已吊销，请部署有效的替代版本。"
	case CertChain:
		return "请提供含 DNS SAN 的服务器证书及其完整受信任证书链。"
	case CertPresetDomains:
		return "新证书的域名须在原证书覆盖范围内，不能取消已绑定的默认证书。"
	case CertPresetBinding:
		return "此服务须使用协议配置绑定的面板证书，请刷新配置后重试。"
	case CertSNIMismatch:
		return "证书未覆盖此服务的 SNI，请选择匹配的证书。"
	case CertNotGranted:
		return "此节点未获证书授权，请联系管理员。"
	case CertSNI:
		return "新证书未覆盖全部引用服务的 SNI。"
	case CertMissing:
		return "证书、版本或关联节点不存在，请刷新后重试。"
	case CertName:
		return "证书名称已存在，请更换名称。"
	case CertStale:
		return "版本或影响范围已变化，请重新预览。"
	case CertReadonly:
		return "目录证书由扫描器管理，请更新源目录。"
	case CertInUse:
		return "证书仍被协议配置或服务引用，请先更换证书或移除引用。"
	case CertGrantInUse:
		return "节点上的服务仍引用此证书，请先移除引用。"
	case CertUnsupported:
		return "节点尚未协商集中证书能力，请升级 Agent 并等待重新连接。"
	case CertNoDirectory:
		return "请先配置 VIORKA_CERTIFICATES_DIR 并重启 Panel。"
	case CertScanning:
		return "已有证书扫描正在进行，请稍后刷新。"
	case CertDirectoryPresent:
		return "源目录仍然存在，请先移除该目录。"
	case CertScanIO:
		return "无法安全读取证书目录或文件，请检查文件类型、大小和读取权限。"
	case CertScanStale:
		return "扫描配置已变化，请刷新后重试。"
	}
	return "证书操作失败，请刷新后重试。"
}
