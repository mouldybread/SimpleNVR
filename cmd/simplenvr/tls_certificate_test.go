package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOwnCertificateIsRenewedAtStartup(t *testing.T) {
	const day = 24 * time.Hour
	read := func(t *testing.T, path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	write := func(t *testing.T, path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// supplied is a self-signed certificate of the user's, already expired.
	supplied := func(t *testing.T, certPath, keyPath string) {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		cert := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "nvr.example"}, NotBefore: time.Now().Add(-2 * day), NotAfter: time.Now().Add(-day)}
		der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		write(t, certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
		write(t, keyPath, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	}
	for _, tc := range []struct {
		name    string
		left    time.Duration
		change  func(t *testing.T, certPath, keyPath string)
		renewed bool
	}{
		{name: "new", left: 365 * day},
		{name: "31 days left", left: 31 * day},
		{name: "29 days left", left: 29 * day, renewed: true},
		{name: "expired", left: -day, renewed: true},
		{name: "supplied by the user", left: -day, change: supplied},
		{name: "own certificate in a chain", left: -day, change: func(t *testing.T, certPath, _ string) {
			data := read(t, certPath)
			write(t, certPath, append(data, data...))
		}},
		{name: "key of another certificate", left: -day, change: func(t *testing.T, certPath, keyPath string) {
			own := read(t, certPath)
			supplied(t, certPath, keyPath)
			write(t, certPath, own)
		}},
		{name: "unreadable certificate", left: -day, change: func(t *testing.T, certPath, _ string) { write(t, certPath, []byte("broken")) }},
		{name: "certificate is a link", left: -day, change: func(t *testing.T, certPath, _ string) {
			if err := os.Rename(certPath, certPath+".real"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(certPath+".real", certPath); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			certPath, keyPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
			if err := ensureTLSCertificates(certPath, keyPath); err != nil {
				t.Fatal(err)
			}
			pair, err := tls.LoadX509KeyPair(certPath, keyPath)
			if err != nil {
				t.Fatal(err)
			}
			// The same key with a certificate made long ago.
			aged, err := newOwnCertificate(pair.PrivateKey.(*rsa.PrivateKey), time.Now().Add(tc.left-ownCertificateLifetime))
			if err != nil {
				t.Fatal(err)
			}
			write(t, certPath, aged)
			if tc.change != nil {
				tc.change(t, certPath, keyPath)
			}
			certBefore, keyBefore := read(t, certPath), read(t, keyPath)
			if err := ensureTLSCertificates(certPath, keyPath); err != nil {
				t.Fatal("startup stopped:", err)
			}
			certAfter := read(t, certPath)
			if !bytes.Equal(keyBefore, read(t, keyPath)) {
				t.Fatal("key changed")
			}
			if bytes.Equal(certBefore, certAfter) == tc.renewed {
				t.Fatalf("renewed=%v", !tc.renewed)
			}
			if !tc.renewed {
				return
			}
			if _, err := tls.LoadX509KeyPair(certPath, keyPath); err != nil {
				t.Fatal("the pair cannot be served", err)
			}
			cert := parseOwnCertificate(certAfter)
			if cert == nil || time.Until(cert.NotAfter) < 364*day {
				t.Fatalf("renewed certificate %+v", cert)
			}
			if info, err := os.Stat(certPath); err != nil || info.Mode().Perm() != 0o644 {
				t.Fatal("cert.pem is no longer readable by others", err)
			}
			if files, _ := os.ReadDir(dir); len(files) != 2 {
				t.Fatalf("%d files in the folder", len(files))
			}
		})
	}
}

func TestStartupContinuesWhenTheCertificateFolderIsReadOnly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores folder permissions")
	}
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err := ensureTLSCertificates(certPath, keyPath); err != nil {
		t.Fatal(err)
	}
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	expired, err := newOwnCertificate(pair.PrivateKey.(*rsa.PrivateKey), time.Now().Add(-2*ownCertificateLifetime))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(certPath, expired, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	if err := ensureTLSCertificates(certPath, keyPath); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(certPath); err != nil || !bytes.Equal(data, expired) {
		t.Fatal("old certificate lost", err)
	}
}
