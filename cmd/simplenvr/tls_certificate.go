package main

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"log"
	"math/big"
	"net"
	"os"
	"time"
)

const (
	ownCertificateOrganization = "SimpleNVR Self-Signed"
	ownCertificateName         = "SimpleNVR"
	ownCertificateLifetime     = 365 * 24 * time.Hour
	ownCertificateRenewal      = 30 * 24 * time.Hour // renewed at a start with less than this left
)

// ensureTLSCertificates runs before the server starts. It creates a missing pair and
// renews a certificate that SimpleNVR made itself.
func ensureTLSCertificates(certPath, keyPath string) error {
	_, certErr := os.Stat(certPath)
	_, keyErr := os.Stat(keyPath)
	if certErr == nil && keyErr == nil {
		// The old certificate still encrypts, so a failure must not stop recording.
		if err := renewOwnCertificate(certPath, keyPath, time.Now()); err != nil {
			log.Printf("The HTTPS certificate could not be renewed, and the old one stays in use: %v", err)
		}
		return nil
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return err
	}
	cert, err := newOwnCertificate(key, time.Now())
	if err != nil {
		return err
	}
	if err := os.WriteFile(certPath, cert, 0o644); err != nil {
		return err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	return os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600)
}

func newOwnCertificate(key crypto.Signer, now time.Time) ([]byte, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	cert := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{Organization: []string{ownCertificateOrganization}, CommonName: ownCertificateName},
		NotBefore:             now,
		NotAfter:              now.Add(ownCertificateLifetime),
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("0.0.0.0")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &cert, &cert, key.Public(), key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), nil
}

// renewOwnCertificate replaces only the certificate and keeps the key, so an
// interruption can never leave a certificate and a key that do not belong together.
// It does nothing to a certificate that SimpleNVR did not make.
func renewOwnCertificate(certPath, keyPath string, now time.Time) error {
	data, err := os.ReadFile(certPath)
	if err != nil {
		return err
	}
	old := parseOwnCertificate(data)
	if old == nil || old.NotAfter.Sub(now) >= ownCertificateRenewal {
		return nil
	}
	info, err := os.Lstat(certPath)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("cert.pem is not a regular file")
	}
	keyData, err := os.ReadFile(keyPath)
	if err != nil {
		return err
	}
	pair, err := tls.X509KeyPair(data, keyData)
	if err != nil {
		return err
	}
	key, ok := pair.PrivateKey.(crypto.Signer)
	if !ok {
		return errors.New("key.pem cannot sign")
	}
	renewed, err := newOwnCertificate(key, now)
	if err != nil {
		return err
	}
	if err := atomicWrite(certPath, renewed); err != nil {
		return err
	}
	// The write leaves the file readable by its owner only.
	if err := os.Chmod(certPath, info.Mode().Perm()); err != nil {
		return err
	}
	log.Printf("The HTTPS certificate was renewed and is valid until %s. Devices that trust the old one need the new cert.pem", now.Add(ownCertificateLifetime).UTC().Format(time.DateOnly))
	return nil
}

// parseOwnCertificate returns nil for anything SimpleNVR would not have written.
func parseOwnCertificate(data []byte) *x509.Certificate {
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
		return nil
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil || !bytes.Equal(cert.RawSubject, cert.RawIssuer) || cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature) != nil {
		return nil
	}
	if cert.Subject.CommonName != ownCertificateName || len(cert.Subject.Organization) != 1 || cert.Subject.Organization[0] != ownCertificateOrganization {
		return nil
	}
	return cert
}
