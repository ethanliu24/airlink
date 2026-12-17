package security

import (
	"airlink/internal/metadata"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"fmt"
	"strings"
)

var ErrPeerTrustLookup = errors.New("read trusted peers")

type PeerFingerprintChangedError struct {
	PeerId metadata.PeerId
}

func (e *PeerFingerprintChangedError) Error() string {
	return "fingerprint changed for trusted peer"
}

type PeerIdentity struct {
	peerID      metadata.PeerId
	fingerprint [32]byte
}

func (p PeerIdentity) PeerID() metadata.PeerId {
	return p.peerID
}

func (p PeerIdentity) Fingerprint() [32]byte {
	return p.fingerprint
}

func NewPeerIdentity(peerId string, certificate *x509.Certificate) (*PeerIdentity, error) {
	if strings.TrimSpace(peerId) == "" {
		return nil, fmt.Errorf("peer identity: peer ID is empty")
	}

	if len(peerId) > metadata.MaxPeerIDLength {
		return nil, fmt.Errorf("peer identity: peer ID exceeds maximum length")
	}

	if certificate == nil {
		return nil, fmt.Errorf("peer identity: certificate is nil")
	}

	// validate the certificate before extracting its identity
	if err := ValidateCertificate(certificate); err != nil {
		return nil, fmt.Errorf("peer identity: invalid certificate: %w", err)
	}

	fingerprint := sha256.Sum256(certificate.RawSubjectPublicKeyInfo)

	return &PeerIdentity{
		peerID:      peerId,
		fingerprint: fingerprint,
	}, nil
}
