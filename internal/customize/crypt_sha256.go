package customize

import (
	"crypto/rand"
	"crypto/sha256"
	"strings"
)

const sha256CryptAlphabet = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// HashPasswordSHA256Crypt hashes a plaintext Linux user password into `$5$<salt>$<hash>` format
// (Ulrich Drepper SHA-256 crypt specification, 5000 rounds), universally supported across
// Raspberry Pi OS (Bullseye, Bookworm, Trixie), Debian, and Ubuntu.
func HashPasswordSHA256Crypt(password string) string {
	if strings.HasPrefix(password, "$5$") || strings.HasPrefix(password, "$6$") || strings.HasPrefix(password, "$y$") {
		return password
	}
	var raw [12]byte
	_, _ = rand.Read(raw[:])
	var saltBuilder strings.Builder
	for _, b := range raw {
		saltBuilder.WriteByte(sha256CryptAlphabet[int(b)%len(sha256CryptAlphabet)])
	}
	return CryptSHA256WithSalt(password, saltBuilder.String())
}

// CryptSHA256WithSalt computes deterministic `$5$<salt>$<hash>` (5000 rounds) for a given salt (max 16 chars).
func CryptSHA256WithSalt(password, salt string) string {
	if len(salt) > 16 {
		salt = salt[:16]
	}
	key := []byte(password)
	saltBytes := []byte(salt)
	keyLen := len(key)
	saltLen := len(saltBytes)

	// Step 4-8: Compute alternate sum B = SHA256(key + salt + key)
	hB := sha256.New()
	hB.Write(key)
	hB.Write(saltBytes)
	hB.Write(key)
	sumB := hB.Sum(nil)

	// Step 1-3, 9-12: Compute digest A
	hA := sha256.New()
	hA.Write(key)
	hA.Write(saltBytes)
	for cnt := keyLen; cnt > 32; cnt -= 32 {
		hA.Write(sumB)
	}
	if rem := keyLen % 32; rem > 0 {
		hA.Write(sumB[:rem])
	} else if keyLen > 0 && keyLen%32 == 0 {
		hA.Write(sumB)
	}
	for cnt := keyLen; cnt > 0; cnt >>= 1 {
		if (cnt & 1) != 0 {
			hA.Write(sumB)
		} else {
			hA.Write(key)
		}
	}
	sumA := hA.Sum(nil)

	// Step 13-16: Compute byte sequence P of length keyLen from DP = SHA256(key repeated keyLen times)
	hDP := sha256.New()
	for i := 0; i < keyLen; i++ {
		hDP.Write(key)
	}
	sumDP := hDP.Sum(nil)
	seqP := make([]byte, 0, keyLen)
	for cnt := keyLen; cnt >= 32; cnt -= 32 {
		seqP = append(seqP, sumDP...)
	}
	if rem := keyLen % 32; rem > 0 {
		seqP = append(seqP, sumDP[:rem]...)
	}

	// Step 17-20: Compute byte sequence S of length saltLen from DS = SHA256(salt repeated 16 + A[0] times)
	hDS := sha256.New()
	reps := 16 + int(sumA[0])
	for i := 0; i < reps; i++ {
		hDS.Write(saltBytes)
	}
	sumDS := hDS.Sum(nil)
	seqS := make([]byte, 0, saltLen)
	for cnt := saltLen; cnt >= 32; cnt -= 32 {
		seqS = append(seqS, sumDS...)
	}
	if rem := saltLen % 32; rem > 0 {
		seqS = append(seqS, sumDS[:rem]...)
	}

	// Step 21: 5000 rounds
	cur := sumA
	for round := 0; round < 5000; round++ {
		hC := sha256.New()
		if (round & 1) != 0 {
			hC.Write(seqP)
		} else {
			hC.Write(cur)
		}
		if round%3 != 0 {
			hC.Write(seqS)
		}
		if round%7 != 0 {
			hC.Write(seqP)
		}
		if (round & 1) != 0 {
			hC.Write(cur)
		} else {
			hC.Write(seqP)
		}
		cur = hC.Sum(nil)
	}

	// Step 22: Encode transposed bytes
	var out strings.Builder
	out.WriteString("$5$")
	out.WriteString(salt)
	out.WriteByte('$')

	b64From24 := func(b2, b1, b0 byte, n int) {
		w := uint32(b2)<<16 | uint32(b1)<<8 | uint32(b0)
		for i := 0; i < n; i++ {
			out.WriteByte(sha256CryptAlphabet[w&0x3F])
			w >>= 6
		}
	}

	b64From24(cur[0], cur[10], cur[20], 4)
	b64From24(cur[21], cur[1], cur[11], 4)
	b64From24(cur[12], cur[22], cur[2], 4)
	b64From24(cur[3], cur[13], cur[23], 4)
	b64From24(cur[24], cur[4], cur[14], 4)
	b64From24(cur[15], cur[25], cur[5], 4)
	b64From24(cur[6], cur[16], cur[26], 4)
	b64From24(cur[27], cur[7], cur[17], 4)
	b64From24(cur[18], cur[28], cur[8], 4)
	b64From24(cur[9], cur[19], cur[29], 4)
	b64From24(0, cur[31], cur[30], 3)

	return out.String()
}
