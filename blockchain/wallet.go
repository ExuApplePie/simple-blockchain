package blockchain

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"fmt"

	"github.com/btcsuite/btcutil/base58"
)

const (
	addressChecksumLen      = 4
	versionByte        byte = 0x01
	addressVersionLen       = 1
)

// Wallet contains an ECDSA key pair and its serialized public key.
type Wallet struct {
	PrivateKey ecdsa.PrivateKey
	PublicKey  []byte
}

type storedWallet struct {
	PrivateKey []byte `json:"privateKey"`
	PublicKey  []byte `json:"publicKey"`
}

func newKeyPair() (*Wallet, error) {
	curve := elliptic.P256()
	private, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate ECDSA private key: %w", err)
	}
	pubKey, err := private.PublicKey.Bytes()
	if err != nil {
		return nil, fmt.Errorf("serialize ECDSA public key: %w", err)
	}

	return &Wallet{PrivateKey: *private, PublicKey: pubKey}, nil
}

// NewWallet generates a new P-256 ECDSA wallet.
func NewWallet() (*Wallet, error) {
	wallet, err := newKeyPair()
	if err != nil {
		return nil, fmt.Errorf("create wallet key pair: %w", err)
	}
	return wallet, nil
}

// HashPubKey hashes a serialized public key for use in an address and output
// lock.
func HashPubKey(pubKey []byte) []byte {
	// Given that RIPEMD160 is deprecated and I have no legacy addresses that need public key shortening I will just use sha256
	sum := sha256.Sum256(pubKey)
	return sum[:]
}

func checksum(payload []byte) []byte {
	firstSHA := sha256.Sum256(payload)
	secondSHA := sha256.Sum256(firstSHA[:])

	return secondSHA[:addressChecksumLen]
}

// GetPubKeyHash returns the hash of the wallet's public key.
func (w Wallet) GetPubKeyHash() []byte {
	return HashPubKey(w.PublicKey)
}

// GetAddress returns the wallet's Base58Check-encoded address.
func (w Wallet) GetAddress() string {
	// Addresses contain a versioned public-key hash and a short checksum so they
	// are readable while still allowing malformed addresses to be rejected.
	pubKeyHash := w.GetPubKeyHash()

	versionedPayload := append([]byte{versionByte}, pubKeyHash...)
	checksum := checksum(versionedPayload)

	fullPayload := append(versionedPayload, checksum...)
	address := base58.Encode(fullPayload)

	return address
}

func ValidateAddress(address string) bool {
	pubKeyHash := base58.Decode(address)
	actualChecksum := pubKeyHash[len(pubKeyHash)-addressChecksumLen:]
	version := pubKeyHash[0]
	pubKeyHash = pubKeyHash[1 : len(pubKeyHash)-addressChecksumLen]
	targetChecksum := checksum(append([]byte{version}, pubKeyHash...))

	return bytes.Equal(actualChecksum, targetChecksum)
}
