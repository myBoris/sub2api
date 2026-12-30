package service

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
)

// Pinned by the build, never selected by a caller or by an unverified JWT.
var CloakIssuer = "https://auth.cloakai.cc/realms/cloakai"

const cloakSetting = "custom_cloakai_delegate_v1"

var cloakID = regexp.MustCompile(`^sub2api-([0-9a-f]{24}|0[1-4])$`)
var ErrCloakConflict = errors.New("node already bound")
var errCloakUnavailable = errors.New("node binding unavailable")

func (s *SettingService) cloakCipher() (cipher.AEAD, error) {
	if s == nil || s.cfg == nil || !s.cfg.Totp.EncryptionKeyConfigured {
		return nil, errCloakUnavailable
	}
	key, err := hex.DecodeString(s.cfg.Totp.EncryptionKey)
	if err != nil || len(key) != 32 {
		return nil, errCloakUnavailable
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// An empty ID means delegation is disabled. Never fall back on a read or decryption failure.
func (s *SettingService) CloakDelegate(ctx context.Context) (string, string, error) {
	if s == nil || s.settingRepo == nil {
		return "", "", errCloakUnavailable
	}
	value, err := s.settingRepo.GetValue(ctx, cloakSetting)
	if errors.Is(err, ErrSettingNotFound) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	aead, err := s.cloakCipher()
	if err != nil {
		return "", "", err
	}
	data, err := base64.RawStdEncoding.DecodeString(value)
	if err != nil {
		return "", "", errCloakUnavailable
	}
	plain, err := aead.Open(nil, nil, data, []byte(cloakSetting+"|"+CloakIssuer))
	if err != nil {
		return "", "", errCloakUnavailable
	}
	id, secret, ok := strings.Cut(string(plain), "\n")
	if !ok || !cloakID.MatchString(id) || len(secret) < 32 {
		return "", "", errCloakUnavailable
	}
	return id, secret, nil
}

func (s *SettingService) BindCloakDelegate(ctx context.Context, id, secret string) error {
	if !cloakID.MatchString(id) || len(secret) < 32 || len(secret) > 512 || strings.ContainsAny(secret, "\r\n") {
		return errCloakUnavailable
	}
	aead, err := s.cloakCipher()
	if err != nil {
		return err
	}
	existing, current, err := s.CloakDelegate(ctx)
	if err != nil {
		return err
	}
	if existing == "" {
		repo, ok := s.settingRepo.(interface {
			CreateCloakBinding(context.Context, string, string) error
		})
		if !ok {
			return errCloakUnavailable
		}
		sealed := aead.Seal(nil, nil, []byte(id+"\n"+secret), []byte(cloakSetting+"|"+CloakIssuer))
		if err = repo.CreateCloakBinding(ctx, cloakSetting, base64.RawStdEncoding.EncodeToString(sealed)); err != nil {
			return err
		}
		existing, current, err = s.CloakDelegate(ctx)
		if err != nil {
			return err
		}
	}
	if existing != id || current != secret {
		return ErrCloakConflict
	}
	return nil
}
