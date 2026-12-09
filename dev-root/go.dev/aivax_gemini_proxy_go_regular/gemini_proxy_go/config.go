package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"sync"
	"time"
)

type CertificateAuthority struct {
	Cert  *x509.Certificate
	Key   *rsa.PrivateKey
	mu    sync.Mutex
	cache map[string][]byte
}

func LoadCA(path string) (*CertificateAuthority, error) {
	if path == "" {
		return nil, fmt.Errorf("CA file is required; point --ca to mitmproxy-ca.pem")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cert *x509.Certificate
	var key *rsa.PrivateKey
	for len(b) > 0 {
		block, rest := pem.Decode(b)
		if block == nil {
			break
		}
		b = rest
		if block.Type == "CERTIFICATE" && cert == nil {
			cert, err = x509.ParseCertificate(block.Bytes)
			if err != nil {
				return nil, err
			}
		}
		if block.Type == "RSA PRIVATE KEY" {
			key, err = x509.ParsePKCS1PrivateKey(block.Bytes)
			if err != nil {
				return nil, err
			}
		}
		if block.Type == "PRIVATE KEY" {
			var k any
			k, err = x509.ParsePKCS8PrivateKey(block.Bytes)
			if err != nil {
				return nil, err
			}
			key, _ = k.(*rsa.PrivateKey)
		}
	}
	if cert == nil || key == nil {
		return nil, fmt.Errorf("PEM must contain CA CERTIFICATE and RSA PRIVATE KEY")
	}
	if !cert.IsCA {
		return nil, fmt.Errorf("provided certificate is not a CA")
	}
	return &CertificateAuthority{Cert: cert, Key: key, cache: make(map[string][]byte)}, nil
}

func (ca *CertificateAuthority) LeafPEM(host string) ([]byte, error) {
	ca.mu.Lock()
	defer ca.mu.Unlock()
	if b, ok := ca.cache[host]; ok {
		return b, nil
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial, Subject: ca.Cert.Subject,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(30 * 24 * time.Hour),
		DNSNames: []string{host}, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if ip := net.ParseIP(host); ip != nil {
		tmpl.IPAddresses = []net.IP{ip}
		tmpl.DNSNames = nil
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.Cert, &key.PublicKey, ca.Key)
	if err != nil {
		return nil, err
	}
	keyDER := x509.MarshalPKCS1PrivateKey(key)
	b := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	b = append(b, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: keyDER})...)
	ca.cache[host] = b
	return b, nil
}
