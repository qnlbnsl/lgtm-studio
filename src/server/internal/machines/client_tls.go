package machines

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"runtime"
	"time"
)

var errClientIdentity = errors.New("Studio could not load or save the private certificate for client access. Check the server data folder.")

// The machine signing identity and this listener's TLS identity are independent.
// Keep the key across address changes and renewal so existing clients keep their
// pin. Never replace unreadable material or bootstrap trust over the network.
func (a *ClientAccess) certificate(host string, create bool) (tls.Certificate, error) {
	path := a.path + ".pem"
	var key *ecdsa.PrivateKey
	now := time.Now()
	ip := net.ParseIP(host)
	if ip == nil {
		return tls.Certificate{}, errClientIdentity
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) && create {
		key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return tls.Certificate{}, errClientIdentity
		}
	} else {
		if err != nil || !info.Mode().IsRegular() || info.Size() > 8192 ||
			(runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
			return tls.Certificate{}, errClientIdentity
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return tls.Certificate{}, errClientIdentity
		}
		cert, err := tls.X509KeyPair(data, data)
		if err != nil || len(cert.Certificate) != 1 {
			return tls.Certificate{}, errClientIdentity
		}
		leaf, err := x509.ParseCertificate(cert.Certificate[0])
		if err != nil || now.Before(leaf.NotBefore) || leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) != nil {
			return tls.Certificate{}, errClientIdentity
		}
		var ok bool
		key, ok = cert.PrivateKey.(*ecdsa.PrivateKey)
		if !ok {
			return tls.Certificate{}, errClientIdentity
		}
		if leaf.VerifyHostname(host) == nil && now.Add(30*24*time.Hour).Before(leaf.NotAfter) {
			// A previous enable may have renamed this file and then failed
			// to sync its directory. Finish that step before saving the address.
			if create && a.syncDir(path) != nil {
				return tls.Certificate{}, errClientIdentity
			}
			cert.Leaf = leaf
			return cert, nil
		}
	}
	// Renew on startup or when the owner explicitly chooses a different address.
	template := &x509.Certificate{
		Subject:               pkix.Name{CommonName: "LGTM Studio client access"},
		IPAddresses:           []net.IP{ip},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.AddDate(5, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, errClientIdentity
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, errClientIdentity
	}
	secret, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return tls.Certificate{}, errClientIdentity
	}
	data := append(publicCertificate(leaf), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: secret})...)
	if err := a.saveFile(path, data); err != nil {
		return tls.Certificate{}, errClientIdentity
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, nil
}

// Export only the public leaf. The installation file also contains the key.
func publicCertificate(leaf *x509.Certificate) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Raw})
}

func clientPin(leaf *x509.Certificate) []byte {
	sum := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	return sum[:]
}
