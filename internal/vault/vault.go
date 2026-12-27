// Package vault protects the credentials for the hosts. The web part only
// has the public key of the collector: it can encrypt a new SSH key or
// password, but never read one. Only the collector, a process of its own,
// has the private key (a file outside the database).
//
// HPKE (RFC 9180) in base mode with X-Wing (ML-KEM-768 and X25519, so
// recorded data stays closed to future quantum computers), HKDF-SHA256 and
// AES-256-GCM. The name of the secret is authenticated too: a value
// moved to another row does not open.
package vault

import (
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/hpke"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/ssh"
)

const info = "serverinventory credential v1"

// ErrValue: the value is damaged, was encrypted for another collector key or
// belongs to another credential.
var ErrValue = errors.New("vault: value cannot be opened")

// Secret is one secret of a credential.
type Secret struct {
	Value string `json:"value"` // a private key (OpenSSH format, no passphrase) or a password
	// A password reaches the host it is sent to. So it is bound to a user name and to address
	// ranges in here, where only the person who entered it had a say: whoever changes them in the
	// database later does not get the collector to send the password elsewhere.
	Bound    bool     `json:"bound,omitempty"`
	Username string   `json:"username,omitempty"`
	Networks []string `json:"networks,omitempty"`
	URL      string   `json:"url,omitempty"` // of the repository the password is for
}

// LoginID and SudoID name the two secrets of a credential.
func LoginID(credential int64) string { return fmt.Sprintf("credential:%d:login", credential) }

// SudoID is the name of the password for sudo.
func SudoID(credential int64) string { return fmt.Sprintf("credential:%d:sudo", credential) }

// SourceID is the name of the login of a source.
func SourceID(source int64) string { return fmt.Sprintf("source:%d:login", source) }

func suite() (hpke.KDF, hpke.AEAD) { return hpke.HKDFSHA256(), hpke.AES256GCM() }

// PublicKey encrypts for one collector, or for one outpost that logs in itself.
type PublicKey struct{ k hpke.PublicKey }

// ParsePublic reads the bytes of a public key.
func ParsePublic(b []byte) (*PublicKey, error) {
	k, err := hpke.MLKEM768X25519().NewPublicKey(b)
	if err != nil {
		return nil, fmt.Errorf("vault: public key: %w", err)
	}
	return &PublicKey{k}, nil
}

// Bytes returns the encoded key.
func (p *PublicKey) Bytes() []byte { return p.k.Bytes() }

// Fingerprint names the key, in the form SSH uses.
func (p *PublicKey) Fingerprint() string {
	sum := sha256.Sum256(p.k.Bytes())
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

// Seal encrypts a secret under its name (LoginID, SudoID).
func (p *PublicKey) Seal(id string, s Secret) ([]byte, error) {
	plain, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	kdf, aead := suite()
	enc, sender, err := hpke.NewSender(p.k, kdf, aead, []byte(info))
	if err != nil {
		return nil, err
	}
	ct, err := sender.Seal([]byte(id), plain)
	if err != nil {
		return nil, err
	}
	return append(enc, ct...), nil
}

// PrivateKey belongs to the collector, or to an outpost.
type PrivateKey struct {
	k   hpke.PrivateKey
	enc int // length of the encapsulated key
}

func private(k hpke.PrivateKey) (*PrivateKey, error) {
	kdf, aead := suite()
	enc, _, err := hpke.NewSender(k.PublicKey(), kdf, aead, []byte(info))
	if err != nil {
		return nil, err
	}
	return &PrivateKey{k: k, enc: len(enc)}, nil
}

// Generate makes a new key.
func Generate() (*PrivateKey, error) {
	k, err := hpke.MLKEM768X25519().GenerateKey()
	if err != nil {
		return nil, err
	}
	return private(k)
}

// Public returns the public part.
func (p *PrivateKey) Public() *PublicKey { return &PublicKey{p.k.PublicKey()} }

// Open decrypts the secret with this name.
func (p *PrivateKey) Open(id string, sealed []byte) (Secret, error) {
	var s Secret
	if len(sealed) <= p.enc {
		return s, ErrValue
	}
	kdf, aead := suite()
	r, err := hpke.NewRecipient(sealed[:p.enc], p.k, kdf, aead, []byte(info))
	if err != nil {
		return s, ErrValue
	}
	plain, err := r.Open([]byte(id), sealed[p.enc:])
	if err != nil {
		return s, ErrValue
	}
	if err := json.Unmarshal(plain, &s); err != nil {
		return s, ErrValue
	}
	return s, nil
}

// Signer is the key with which the collector logs in to outposts. It follows
// from the private key, so there is no second secret to keep.
func (p *PrivateKey) Signer() (ssh.Signer, error) {
	raw, err := p.k.Bytes()
	if err != nil {
		return nil, err
	}
	seed, err := hkdf.Key(sha256.New, raw, nil, "serverinventory outpost login v1", ed25519.SeedSize)
	if err != nil {
		return nil, err
	}
	return ssh.NewSignerFromKey(ed25519.NewKeyFromSeed(seed))
}

const prefix = "serverinventory-collector-key-v1:"

// Load reads the key file of the collector. Other people must not be able to read it.
func Load(path string) (*PrivateKey, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Mode().Perm()&0o007 != 0 {
		return nil, fmt.Errorf("%s can be read by everybody; run: chmod 600 %s", path, path)
	}
	b, err := os.ReadFile(path) // #nosec G304 -- path from the administrator's environment
	if err != nil {
		return nil, err
	}
	k, err := Parse(string(b))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return k, nil
}

// Text is the key as it is kept in a file.
func (p *PrivateKey) Text() (string, error) {
	raw, err := p.k.Bytes()
	return prefix + base64.StdEncoding.EncodeToString(raw), err
}

// Parse reads what Text wrote.
func Parse(text string) (*PrivateKey, error) {
	text, ok := strings.CutPrefix(strings.TrimSpace(text), prefix)
	if !ok {
		return nil, errors.New("this is no collector key")
	}
	raw, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil, errors.New("the key is damaged")
	}
	k, err := hpke.MLKEM768X25519().NewPrivateKey(raw)
	if err != nil {
		return nil, fmt.Errorf("the key is damaged: %w", err)
	}
	return private(k)
}

// Create writes a new key file; an existing file is never replaced.
func Create(path string) (*PrivateKey, error) {
	k, err := Generate()
	if err != nil {
		return nil, err
	}
	text, err := k.Text()
	if err != nil {
		return nil, err
	}
	// first complete under another name, so a crash leaves no half key
	f, err := os.CreateTemp(filepath.Dir(path), ".collector-key-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.WriteString(text + "\n")
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return nil, err
	}
	if err := os.Link(f.Name(), path); err != nil { // fails when path exists
		return nil, err
	}
	return k, nil
}
