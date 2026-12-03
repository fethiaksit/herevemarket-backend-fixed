package handlers

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"backend/internal/models"
)

const (
	DeliveryCodeTTL            = 24 * time.Hour
	DeliveryCodeMaxAttempts    = 5
	DeliveryCodeLockDuration   = 15 * time.Minute
)

func deriveDeliveryCodeKey(secret string) []byte {
	h := sha256.Sum256([]byte("herevemarket:delivery-code:v1:" + strings.TrimSpace(secret)))
	return h[:]
}

func hashDeliveryCode(orderIDHex, code string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(orderIDHex) + ":" + strings.TrimSpace(code)))
	return hex.EncodeToString(sum[:])
}

// GenerateDeliveryCode creates a cryptographically random 6-digit single-use delivery verification code
// bound to the specific order ID and encrypted at rest. The plaintext code is NEVER logged.
func GenerateDeliveryCode(orderIDHex, secret string, now time.Time) (*models.OrderDeliveryCode, error) {
	if strings.TrimSpace(orderIDHex) == "" || strings.TrimSpace(secret) == "" {
		return nil, errors.New("missing orderID or secret for delivery code")
	}

	n, err := rand.Int(rand.Reader, big.NewInt(900000))
	if err != nil {
		return nil, err
	}
	code := fmt.Sprintf("%06d", 100000+n.Int64())

	encrypted, err := encryptDeliveryCode(code, secret)
	if err != nil {
		return nil, err
	}

	return &models.OrderDeliveryCode{
		CodeHash:       hashDeliveryCode(orderIDHex, code),
		EncryptedCode:  encrypted,
		CreatedAt:      now,
		ExpiresAt:      now.Add(DeliveryCodeTTL),
		FailedAttempts: 0,
	}, nil
}

func encryptDeliveryCode(plaintext, secret string) (string, error) {
	block, err := aes.NewCipher(deriveDeliveryCodeKey(secret))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ciphertext := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

// DecryptDeliveryCode decrypts the order's 6-digit code strictly for the authorized customer view.
func DecryptDeliveryCode(dc *models.OrderDeliveryCode, secret string) (string, error) {
	if dc == nil || strings.TrimSpace(dc.EncryptedCode) == "" {
		return "", errors.New("delivery code not available")
	}
	raw, err := base64.StdEncoding.DecodeString(dc.EncryptedCode)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(deriveDeliveryCodeKey(secret))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonceSize := gcm.NonceSize()
	if len(raw) < nonceSize {
		return "", errors.New("invalid encrypted delivery code")
	}
	plain, err := gcm.Open(nil, raw[:nonceSize], raw[nonceSize:], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// VerifyDeliveryCode checks candidate against the order-bound SHA-256 hash in constant time.
func VerifyDeliveryCode(orderIDHex string, dc *models.OrderDeliveryCode, candidate string) bool {
	if dc == nil || dc.CodeHash == "" {
		return false
	}
	cleaned := strings.TrimSpace(candidate)
	if len(cleaned) != 6 {
		return false
	}
	for _, r := range cleaned {
		if r < '0' || r > '9' {
			return false
		}
	}
	expected, err1 := hex.DecodeString(dc.CodeHash)
	actual, err2 := hex.DecodeString(hashDeliveryCode(orderIDHex, cleaned))
	if err1 != nil || err2 != nil || len(expected) != len(actual) {
		return false
	}
	return subtle.ConstantTimeCompare(expected, actual) == 1
}

// GenerateGuestTrackingToken generates a 256-bit high-entropy tracking token and its SHA-256 hash.
func GenerateGuestTrackingToken() (string, string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	plain := hex.EncodeToString(buf)
	sum := sha256.Sum256([]byte(plain))
	return plain, hex.EncodeToString(sum[:]), nil
}

func HashGuestTrackingToken(plain string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(plain)))
	return hex.EncodeToString(sum[:])
}
