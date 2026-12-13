package crypto

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"sync"

	"filippo.io/age"
	"localdrive/internal/platform"
)

const (
	MasterKeyAccount = "master-session-key"
	driveKeyPrefix   = "drive-age-key:"
)

var (
	ErrEncryptionLocked  = errors.New("encryption identity is not unlocked")
	ErrWrongPassphrase   = errors.New("invalid recovery passphrase")
	ErrInvalidCiphertext = errors.New("invalid ciphertext")
)

type Service struct {
	keyring    platform.Keyring
	mu         sync.RWMutex
	identities map[string]*age.X25519Identity
}

func NewService(kr platform.Keyring) *Service {
	if kr == nil {
		kr = platform.OSKeyring{}
	}
	return &Service{
		keyring:    kr,
		identities: make(map[string]*age.X25519Identity),
	}
}

func (s *Service) Keyring() platform.Keyring {
	return s.keyring
}

func (s *Service) GetOrCreateMasterKey() ([]byte, error) {
	val, err := s.keyring.Get(platform.KeyringService, MasterKeyAccount)
	if err == nil {
		raw, decErr := base64.StdEncoding.DecodeString(val)
		if decErr != nil || len(raw) != 32 {
			return nil, errors.New("corrupted master key in OS keyring")
		}
		return raw, nil
	}
	if !errors.Is(err, platform.ErrKeyringNotFound) {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, err
	}
	if err := s.keyring.Set(platform.KeyringService, MasterKeyAccount, base64.StdEncoding.EncodeToString(key)); err != nil {
		return nil, err
	}
	return key, nil
}

func (s *Service) GetMasterKey() ([]byte, error) {
	val, err := s.keyring.Get(platform.KeyringService, MasterKeyAccount)
	if err != nil {
		return nil, err
	}
	raw, decErr := base64.StdEncoding.DecodeString(val)
	if decErr != nil || len(raw) != 32 {
		return nil, errors.New("corrupted master key in OS keyring")
	}
	return raw, nil
}

func (s *Service) DeleteMasterKey() error {
	return s.keyring.Delete(platform.KeyringService, MasterKeyAccount)
}

func (s *Service) SetupDriveEncryption(channelID, passphrase string) (*age.X25519Identity, []byte, error) {
	if len(passphrase) < 8 {
		return nil, nil, errors.New("recovery passphrase must be at least 8 characters")
	}
	id, err := age.GenerateX25519Identity()
	if err != nil {
		return nil, nil, err
	}
	envelope, err := SealRecoveryKey(id, passphrase)
	if err != nil {
		return nil, nil, err
	}
	if err := s.StoreDriveIdentity(channelID, id); err != nil {
		return nil, nil, err
	}
	return id, envelope, nil
}

func (s *Service) StoreDriveIdentity(channelID string, id *age.X25519Identity) error {
	if err := s.keyring.Set(platform.KeyringService, driveKeyPrefix+channelID, id.String()); err != nil {
		return err
	}
	s.mu.Lock()
	s.identities[channelID] = id
	s.mu.Unlock()
	return nil
}

func (s *Service) LoadDriveIdentity(channelID string) (*age.X25519Identity, error) {
	s.mu.RLock()
	if id, ok := s.identities[channelID]; ok {
		s.mu.RUnlock()
		return id, nil
	}
	s.mu.RUnlock()

	raw, err := s.keyring.Get(platform.KeyringService, driveKeyPrefix+channelID)
	if err != nil {
		return nil, err
	}
	id, err := age.ParseX25519Identity(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid encryption key in keyring: %w", err)
	}
	s.mu.Lock()
	s.identities[channelID] = id
	s.mu.Unlock()
	return id, nil
}

func (s *Service) RecoverDriveIdentity(channelID string, envelope []byte, passphrase string) (*age.X25519Identity, error) {
	id, err := UnsealRecoveryKey(envelope, passphrase)
	if err != nil {
		return nil, err
	}
	if err := s.StoreDriveIdentity(channelID, id); err != nil {
		return nil, err
	}
	return id, nil
}

func (s *Service) DeleteDriveIdentity(channelID string) error {
	s.mu.Lock()
	delete(s.identities, channelID)
	s.mu.Unlock()
	return s.keyring.Delete(platform.KeyringService, driveKeyPrefix+channelID)
}

func (s *Service) HasDriveIdentity(channelID string) bool {
	_, err := s.LoadDriveIdentity(channelID)
	return err == nil
}

func (s *Service) EncryptStream(channelID string, dst io.Writer) (io.WriteCloser, error) {
	id, err := s.LoadDriveIdentity(channelID)
	if err != nil {
		return nil, ErrEncryptionLocked
	}
	return age.Encrypt(dst, id.Recipient())
}

func (s *Service) DecryptStream(channelID string, src io.Reader) (io.Reader, error) {
	id, err := s.LoadDriveIdentity(channelID)
	if err != nil {
		return nil, ErrEncryptionLocked
	}
	return age.Decrypt(src, id)
}

func (s *Service) EncryptMetadata(channelID string, plain []byte) (string, error) {
	var buf bytes.Buffer
	w, err := s.EncryptStream(channelID, &buf)
	if err != nil {
		return "", err
	}
	if _, err := w.Write(plain); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	return "age1:" + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

func (s *Service) DecryptMetadata(channelID string, encoded string) ([]byte, error) {
	if len(encoded) < 5 || encoded[:5] != "age1:" {
		return nil, ErrInvalidCiphertext
	}
	raw, err := base64.StdEncoding.DecodeString(encoded[5:])
	if err != nil {
		return nil, ErrInvalidCiphertext
	}
	r, err := s.DecryptStream(channelID, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

func SealRecoveryKey(identity *age.X25519Identity, passphrase string) ([]byte, error) {
	rec, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	w, err := age.Encrypt(&buf, rec)
	if err != nil {
		return nil, err
	}
	if _, err := io.WriteString(w, identity.String()); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func UnsealRecoveryKey(envelope []byte, passphrase string) (*age.X25519Identity, error) {
	id, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return nil, ErrWrongPassphrase
	}
	r, err := age.Decrypt(bytes.NewReader(envelope), id)
	if err != nil {
		return nil, ErrWrongPassphrase
	}
	plain, err := io.ReadAll(r)
	if err != nil {
		return nil, ErrWrongPassphrase
	}
	parsed, err := age.ParseX25519Identity(string(bytes.TrimSpace(plain)))
	if err != nil {
		return nil, ErrWrongPassphrase
	}
	return parsed, nil
}

func EncryptWithKey(key, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plaintext, nil), nil
}

func DecryptWithKey(key, ciphertext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(ciphertext) < gcm.NonceSize() {
		return nil, ErrInvalidCiphertext
	}
	nonce := ciphertext[:gcm.NonceSize()]
	data := ciphertext[gcm.NonceSize():]
	return gcm.Open(nil, nonce, data, nil)
}
