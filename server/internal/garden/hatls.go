package garden

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
)

// A home server often has a certificate no public authority signed. The owner
// may trust exactly that one by its fingerprint; nothing else gets through,
// not even a renewed certificate, until the owner looks again.

func normalizeFingerprint(v string) (string, error) {
	v = strings.ToLower(strings.NewReplacer(":", "", " ", "", "\n", "", "\t", "").Replace(v))
	if v == "" {
		return "", nil
	}
	if raw, err := hex.DecodeString(v); err != nil || len(raw) != sha256.Size {
		return "", invalid("certificateFingerprint", "Paste the whole SHA-256 fingerprint: 64 hexadecimal characters.")
	}
	return v, nil
}

func showFingerprint(v string) string {
	parts := []string{}
	for i := 0; i+2 <= len(v); i += 2 {
		parts = append(parts, strings.ToUpper(v[i:i+2]))
	}
	return strings.Join(parts, ":")
}

func pin(t *http.Transport, fingerprint string) {
	t.TLSClientConfig = &tls.Config{
		MinVersion: tls.VersionTLS12,
		// Chain checks are replaced, not dropped: VerifyConnection accepts one
		// exact certificate and also runs on resumed sessions.
		InsecureSkipVerify: true, //nolint:gosec
		VerifyConnection: func(c tls.ConnectionState) error {
			if len(c.PeerCertificates) == 0 || fingerprintOf(c.PeerCertificates[0]) != fingerprint {
				return errPinned
			}
			return nil
		},
	}
}

var errPinned = errors.New("the certificate is not the trusted one")

func fingerprintOf(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	return hex.EncodeToString(sum[:])
}

// tlsProblem turns certificate failures into something the owner can act on.
func tlsProblem(err error) error {
	if errors.Is(err, errPinned) {
		return invalid("certificateFingerprint", "Home Assistant now shows a different certificate from the one you trusted. If you renewed it, remove the old fingerprint and test again.")
	}
	var verify *tls.CertificateVerificationError
	if errors.As(err, &verify) && len(verify.UnverifiedCertificates) > 0 {
		return invalid("certificateFingerprint", "Canopy cannot verify this address's certificate, which is normal for a self-signed one. Its SHA-256 fingerprint is "+showFingerprint(fingerprintOf(verify.UnverifiedCertificates[0]))+". If that matches your Home Assistant, paste it below to trust it.")
	}
	var record tls.RecordHeaderError
	if errors.As(err, &record) {
		return invalid("baseUrl", "This address does not use HTTPS. Try http:// instead.")
	}
	return nil
}
