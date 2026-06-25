// Пакет auth реализует хэширование паролей (HMAC-SHA512) и генерацию токенов сессий.
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"strings"
)

// UsernameKey возвращает ключ для хранения/поиска пользователя: только ToLower, без обрезки пробелов.
func UsernameKey(username string) string {
	return strings.ToLower(username)
}

const hashIterations = 100_000

// HashPassword хэширует пароль с помощью HMAC-SHA512 и случайной 32-байтовой последовательности.
// Возвращает строку формата "salt_hex:hash_hex".
func HashPassword(password string) (string, error) {
	saltBytes := make([]byte, 32)
	if _, err := rand.Read(saltBytes); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	hash := deriveKey([]byte(password), saltBytes)
	return hex.EncodeToString(saltBytes) + ":" + hex.EncodeToString(hash), nil
}

// CheckPassword проверяет соответствие пароля сохраненному хэшу в формате "salt_hex:hash_hex".
// Сравнение выполняется за постоянное время.
func CheckPassword(storedHash, password string) bool {
	parts := strings.SplitN(storedHash, ":", 2)
	if len(parts) != 2 {
		return false
	}
	saltBytes, err := hex.DecodeString(parts[0])
	if err != nil {
		return false
	}
	expectedBytes, err := hex.DecodeString(parts[1])
	if err != nil {
		return false
	}
	actual := deriveKey([]byte(password), saltBytes)
	return subtle.ConstantTimeCompare(actual, expectedBytes) == 1
}

// GenerateToken возвращает криптографически случайный 32-байтовый токен в hex-кодировке.
func GenerateToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return hex.EncodeToString(b), nil
}


// deriveKey выполняет HMAC-SHA512 hashIterations раз.
func deriveKey(password, salt []byte) []byte {
	mac := hmac.New(sha512.New, salt)
	mac.Write(password)
	key := mac.Sum(nil)
	for i := 1; i < hashIterations; i++ {
		mac.Reset()
		mac.Write(key)
		key = mac.Sum(nil)
	}
	return key
}
