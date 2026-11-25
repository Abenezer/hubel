package etrade

import (
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestBundledIntermediateParses guards the deployment bundle. The portal chain
// is incomplete, so a rotated or missing intermediate must fail loudly here
// rather than as a TLS error in the crawler.
func TestBundledIntermediateParses(t *testing.T) {
	path := filepath.Join("..", "..", "..", "..", "deploy", "certs", "gsgccr3evtlsca2025.crt")
	pemBytes, err := os.ReadFile(path)
	require.NoError(t, err)

	pool := x509.NewCertPool()
	require.True(t, pool.AppendCertsFromPEM(pemBytes), "bundle must contain at least one PEM certificate")
}
