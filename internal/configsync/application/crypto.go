package application

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	configsyncdomain "portico/internal/configsync/domain"

	"golang.org/x/crypto/scrypt"
)

const (
	kdfName   = "scrypt"
	kdfN      = 1 << 15
	kdfR      = 8
	kdfP      = 1
	kdfKeyLen = 32
	saltSize  = 16
	nonceSize = 12
)

type encryptedEnvelope struct {
	SchemaVersion int    `json:"schemaVersion"`
	UpdatedAt     string `json:"updatedAt"`
	DeviceName    string `json:"deviceName"`
	AppVersion    string `json:"appVersion"`
	KDF           string `json:"kdf"`
	Salt          string `json:"salt"`
	Nonce         string `json:"nonce"`
	Ciphertext    string `json:"ciphertext"`
}

func (e *encryptedEnvelope) snapshotMeta() configsyncdomain.RemoteSnapshotMeta {
	return configsyncdomain.RemoteSnapshotMeta{
		Exists:        true,
		UpdatedAt:     e.UpdatedAt,
		DeviceName:    e.DeviceName,
		AppVersion:    e.AppVersion,
		SchemaVersion: e.SchemaVersion,
	}
}

func (e encryptedEnvelope) metadata() []byte {
	if e.SchemaVersion < 3 {
		return nil
	}
	e.Ciphertext = ""
	data, _ := json.Marshal(e)
	return data
}

func EncryptSnapshot(
	snapshot configsyncdomain.ConfigSnapshot,
	passphrase string,
	deviceName string,
	appVersion string,
	now time.Time,
) ([]byte, configsyncdomain.RemoteSnapshotMeta, error) {
	payload, err := json.Marshal(snapshot)
	if err != nil {
		return nil, configsyncdomain.RemoteSnapshotMeta{}, err
	}
	if base64.StdEncoding.EncodedLen(len(payload)+16) > configsyncdomain.MaxSnapshotBytes {
		return nil, configsyncdomain.RemoteSnapshotMeta{}, ErrOversize
	}
	return sealEnvelope(payload, configsyncdomain.SchemaVersion, passphrase, deviceName, appVersion, now)
}

// schemaVersion 标识明文格式，解密端据此选择解码器。
func sealEnvelope(
	payload []byte,
	schemaVersion int,
	passphrase string,
	deviceName string,
	appVersion string,
	now time.Time,
) ([]byte, configsyncdomain.RemoteSnapshotMeta, error) {
	salt, err := randomBytes(saltSize)
	if err != nil {
		return nil, configsyncdomain.RemoteSnapshotMeta{}, err
	}
	nonce, err := randomBytes(nonceSize)
	if err != nil {
		return nil, configsyncdomain.RemoteSnapshotMeta{}, err
	}
	key, err := deriveKey(passphrase, salt)
	if err != nil {
		return nil, configsyncdomain.RemoteSnapshotMeta{}, err
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, configsyncdomain.RemoteSnapshotMeta{}, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, configsyncdomain.RemoteSnapshotMeta{}, err
	}

	updatedAt := now.UTC().Format(time.RFC3339Nano)
	envelope := encryptedEnvelope{
		SchemaVersion: schemaVersion,
		UpdatedAt:     updatedAt,
		DeviceName:    deviceName,
		AppVersion:    appVersion,
		KDF:           kdfName,
		Salt:          base64.StdEncoding.EncodeToString(salt),
		Nonce:         base64.StdEncoding.EncodeToString(nonce),
	}
	ciphertext := aead.Seal(nil, nonce, payload, envelope.metadata())
	envelope.Ciphertext = base64.StdEncoding.EncodeToString(ciphertext)
	data, err := json.Marshal(envelope)
	if len(data) > configsyncdomain.MaxSnapshotBytes {
		return nil, configsyncdomain.RemoteSnapshotMeta{}, ErrOversize
	}
	if err != nil {
		return nil, configsyncdomain.RemoteSnapshotMeta{}, err
	}
	return data, envelope.snapshotMeta(), nil
}

func DecryptSnapshot(data []byte, passphrase string) (configsyncdomain.ConfigSnapshot, configsyncdomain.RemoteSnapshotMeta, error) {
	envelope, err := decodeEnvelope(data)
	if err != nil {
		return configsyncdomain.ConfigSnapshot{}, configsyncdomain.RemoteSnapshotMeta{}, err
	}
	if envelope.SchemaVersion > configsyncdomain.SchemaVersion {
		return configsyncdomain.ConfigSnapshot{}, configsyncdomain.RemoteSnapshotMeta{}, ErrSnapshotFromNewerVersion
	}
	if envelope.KDF != kdfName {
		return configsyncdomain.ConfigSnapshot{}, configsyncdomain.RemoteSnapshotMeta{}, fmt.Errorf("暂不支持的加密算法")
	}

	salt, err := base64.StdEncoding.DecodeString(envelope.Salt)
	if err != nil || len(salt) != saltSize {
		return configsyncdomain.ConfigSnapshot{}, configsyncdomain.RemoteSnapshotMeta{}, ErrInvalid
	}
	nonce, err := base64.StdEncoding.DecodeString(envelope.Nonce)
	if err != nil || len(nonce) != nonceSize {
		return configsyncdomain.ConfigSnapshot{}, configsyncdomain.RemoteSnapshotMeta{}, ErrInvalid
	}
	ciphertext, err := base64.StdEncoding.DecodeString(envelope.Ciphertext)
	if err != nil {
		return configsyncdomain.ConfigSnapshot{}, configsyncdomain.RemoteSnapshotMeta{}, ErrInvalid
	}

	key, err := deriveKey(passphrase, salt)
	if err != nil {
		return configsyncdomain.ConfigSnapshot{}, configsyncdomain.RemoteSnapshotMeta{}, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return configsyncdomain.ConfigSnapshot{}, configsyncdomain.RemoteSnapshotMeta{}, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return configsyncdomain.ConfigSnapshot{}, configsyncdomain.RemoteSnapshotMeta{}, err
	}

	plaintext, err := aead.Open(nil, nonce, ciphertext, envelope.metadata())
	if err != nil {
		return configsyncdomain.ConfigSnapshot{}, configsyncdomain.RemoteSnapshotMeta{}, ErrPassphrase
	}

	var snapshot configsyncdomain.ConfigSnapshot
	if envelope.SchemaVersion == configsyncdomain.LegacySchemaVersionV1 {
		snapshot, err = decodeSnapshotV1(plaintext)
	} else {
		err = json.Unmarshal(plaintext, &snapshot)
	}
	if err != nil {
		return configsyncdomain.ConfigSnapshot{}, configsyncdomain.RemoteSnapshotMeta{}, ErrInvalid
	}
	if envelope.SchemaVersion < 3 {
		snapshot.Workspace = nil
	}
	return snapshot, envelope.snapshotMeta(), nil
}

func ReadEnvelopeMeta(data []byte) (configsyncdomain.RemoteSnapshotMeta, error) {
	envelope, err := decodeEnvelope(data)
	if err != nil {
		return configsyncdomain.RemoteSnapshotMeta{}, err
	}
	return envelope.snapshotMeta(), nil
}

func decodeEnvelope(data []byte) (encryptedEnvelope, error) {
	if len(data) > configsyncdomain.MaxSnapshotBytes {
		return encryptedEnvelope{}, ErrOversize
	}
	var envelope encryptedEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return encryptedEnvelope{}, ErrInvalid
	}
	if _, err := time.Parse(time.RFC3339Nano, envelope.UpdatedAt); err != nil || envelope.SchemaVersion < 1 || strings.TrimSpace(envelope.Ciphertext) == "" {
		return encryptedEnvelope{}, ErrInvalid
	}
	return envelope, nil
}

func deriveKey(passphrase string, salt []byte) ([]byte, error) {
	if strings.TrimSpace(passphrase) == "" {
		return nil, fmt.Errorf("请先保存同步口令")
	}
	return scrypt.Key([]byte(passphrase), salt, kdfN, kdfR, kdfP, kdfKeyLen)
}

func randomBytes(size int) ([]byte, error) {
	buf := make([]byte, size)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return nil, err
	}
	return buf, nil
}
