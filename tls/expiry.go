package tls

import (
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
)

// CertExpiryUnix parses the first PEM CERTIFICATE block in certFile and returns
// its NotAfter timestamp as Unix seconds.
func CertExpiryUnix(certFile string) (float64, error) {
	data, err := os.ReadFile(certFile)
	if err != nil {
		return 0, err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return 0, fmt.Errorf("no PEM block found in %q", certFile)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return 0, fmt.Errorf("parse certificate %q: %w", certFile, err)
	}
	return float64(cert.NotAfter.Unix()), nil
}
