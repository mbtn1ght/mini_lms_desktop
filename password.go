package main

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math/bits"
	"strconv"
	"strings"
)

const passwordRounds = 600_000

func randomToken() string {
	var data [32]byte
	rand.Read(data[:])
	return hex.EncodeToString(data[:])
}

func hashPassword(password string) (string, error) {
	salt := randomToken()
	key, err := pbkdf2.Key(sha256.New, password, []byte(salt), passwordRounds, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2:sha256:%d$%s$%x", passwordRounds, salt, key), nil
}

func checkPassword(password, stored string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 3 || len(parts[1]) > 128 {
		return false
	}
	expected, err := hex.DecodeString(parts[2])
	if err != nil {
		return false
	}
	method, salt := parts[0], []byte(parts[1])
	var key []byte
	switch {
	case method == "scrypt:32768:8:1" && len(expected) == 64:
		key, err = legacyScrypt(password, salt, 32768, 8, 64)
	case strings.HasPrefix(method, "pbkdf2:sha256:") && len(expected) == 32:
		rounds, parseErr := strconv.Atoi(strings.TrimPrefix(method, "pbkdf2:sha256:"))
		if parseErr != nil || rounds < 1 || rounds > 2_000_000 {
			return false
		}
		key, err = pbkdf2.Key(sha256.New, password, salt, rounds, 32)
	default:
		return false
	}
	return err == nil && subtle.ConstantTimeCompare(key, expected) == 1
}

// legacyScrypt verifies Werkzeug hashes already present in Flask databases.
// It implements the p=1 case of RFC 7914. New passwords use Go's crypto/pbkdf2.
func legacyScrypt(password string, salt []byte, blocks, r, length int) ([]byte, error) {
	buffer, err := pbkdf2.Key(sha256.New, password, salt, 1, 128*r)
	if err != nil {
		return nil, err
	}
	words := make([]uint32, len(buffer)/4)
	for i := range words {
		words[i] = binary.LittleEndian.Uint32(buffer[4*i:])
	}
	width := len(words)
	history := make([]uint32, blocks*width)
	scratch := make([]uint32, width)
	for i := 0; i < blocks; i++ {
		copy(history[i*width:], words)
		blockMix(words, scratch)
		words, scratch = scratch, words
	}
	for range blocks {
		index := int(words[width-16]) & (blocks - 1)
		for i := range words {
			words[i] ^= history[index*width+i]
		}
		blockMix(words, scratch)
		words, scratch = scratch, words
	}
	for i, word := range words {
		binary.LittleEndian.PutUint32(buffer[4*i:], word)
	}
	return pbkdf2.Key(sha256.New, password, buffer, 1, length)
}

func blockMix(in, out []uint32) {
	var state [16]uint32
	copy(state[:], in[len(in)-16:])
	blocks := len(in) / 16
	for i := 0; i < blocks; i++ {
		for j := range state {
			state[j] ^= in[i*16+j]
		}
		salsa8(&state)
		position := i/2 + (i%2)*(blocks/2)
		copy(out[position*16:], state[:])
	}
}

func salsa8(state *[16]uint32) {
	working := *state
	quarter := func(a, b, c, d int) {
		working[b] ^= bits.RotateLeft32(working[a]+working[d], 7)
		working[c] ^= bits.RotateLeft32(working[b]+working[a], 9)
		working[d] ^= bits.RotateLeft32(working[c]+working[b], 13)
		working[a] ^= bits.RotateLeft32(working[d]+working[c], 18)
	}
	for range 4 {
		quarter(0, 4, 8, 12)
		quarter(5, 9, 13, 1)
		quarter(10, 14, 2, 6)
		quarter(15, 3, 7, 11)
		quarter(0, 1, 2, 3)
		quarter(5, 6, 7, 4)
		quarter(10, 11, 8, 9)
		quarter(15, 12, 13, 14)
	}
	for i, word := range working {
		state[i] += word
	}
}
