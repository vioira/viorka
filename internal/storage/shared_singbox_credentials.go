package storage

import (
	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// The credential contains only personal material. In particular, the shared
// SS2022 identity key remains with the service's encrypted published target.
type singboxSharedCredential struct {
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	UUID     string `json:"uuid,omitempty"`
}

func newSingboxSharedCredential(service *v1.EngineService) (singboxSharedCredential, error) {
	if service == nil || !service.SharedUsers || !v1.SingboxSharedServiceSupported(service.Protocol, service.Method) {
		return singboxSharedCredential{}, proxy.ErrInvalid
	}
	var credential singboxSharedCredential
	var err error
	switch service.Protocol {
	case "":
		credential.UUID, err = randomServiceUUID()
	case "hysteria2", "tuic":
		var secret engineCredential
		secret, err = quicCredential(service.Protocol, engineCredential{})
		credential.UUID, credential.Password = secret.UUID, secret.Password
	case "http", "socks5":
		credential.Username, err = subscriptionRandom()
		if err == nil {
			credential.Password, err = subscriptionRandom()
		}
	case "shadowsocks":
		var secret engineCredential
		secret, err = shadowsocksCredential(service.Method, engineCredential{})
		credential.Password = secret.Password
	}
	if err != nil {
		return singboxSharedCredential{}, err
	}
	if !v1.ValidSingboxSharedCredentials(service, &v1.EngineSingboxGrantChange{
		Username: credential.Username, Password: credential.Password, Uuid: credential.UUID,
	}) {
		return singboxSharedCredential{}, proxy.ErrInvalid
	}
	return credential, nil
}
