package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

const saltLength = 16
const memory = 64 * 1024
const iterations = 3
const parallelism = 2
const keyLength = 32

type parameters struct {
	memory      int
	iterations  int
	parallelism int
}

// Hash takes a string and returns a build string in argon2id format
func Hash(plain string) (string, error) {
	salt := make([]byte, saltLength)
	// rand.Read can't fail since go 1.24. catching an error won't help because runtime dies before this line fails.
	_, _ = rand.Read(salt)

	hash := argon2.IDKey([]byte(plain), salt, iterations, memory, parallelism, keyLength)

	b64salt := base64.RawStdEncoding.EncodeToString(salt)
	b64hash := base64.RawStdEncoding.EncodeToString(hash)

	bhash := fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", memory, iterations, parallelism, b64salt, b64hash)

	return bhash, nil
}

// Verify gets a string and saved hash and verifies them against each other
func Verify(plain string, phcString string) (bool, error) {
	var err error
	dbArray := strings.Split(phcString, "$")

	if len(dbArray) != 6 {
		return false, fmt.Errorf("auth_Verify: array length not correct; expected: 6; got: %d", len(dbArray))
	}

	err = parseAlgorithm(dbArray[1])
	if err != nil {
		return false, fmt.Errorf("auth_Verify: parse algorithm failed: %w", err)
	}

	err = parseVersion(dbArray[2])
	if err != nil {
		return false, fmt.Errorf("auth_Verify: parse version failed: %w", err)
	}

	params, err := parsePHCParams(dbArray[3])
	if err != nil {
		return false, fmt.Errorf("auth_Verify: failed to parse phc parameters; %w", err)
	}

	var decSalt, decHash []byte
	if dbArray[4] != "" {
		decSalt, err = base64.RawStdEncoding.DecodeString(dbArray[4])
		if err != nil {
			return false, fmt.Errorf("auth_Verify: salt cant be decoded: %w", err)
		}
	} else {
		return false, fmt.Errorf("auth_Verify: salt is empty")
	}

	if dbArray[5] != "" {
		decHash, err = base64.RawStdEncoding.DecodeString(dbArray[5])
		if err != nil {
			return false, fmt.Errorf("auth_Verify: hash cant be decoded: %w", err)
		}
		if len(decHash) != keyLength {
			return false, fmt.Errorf("auth_Verify: hash hash wrong length")
		}
	} else {
		return false, fmt.Errorf("auth_Verify: hash is empty")
	}

	reKey := argon2.IDKey([]byte(plain), decSalt, uint32(params.iterations), uint32(params.memory), uint8(params.parallelism), keyLength)

	same := subtle.ConstantTimeCompare(decHash, reKey)
	if same == 1 {
		return true, nil
	}
	return false, nil
}

func parseAlgorithm(algorithm string) error {
	switch algorithm {
	case "argon2id":
		// do nothing on correct case
	case "argon2i":
		return fmt.Errorf("auth_parseAlgorithm: argon2i is not allowed")
	case "argon2d":
		return fmt.Errorf("auth_parseAlgorithm: argon2d is not allowed")
	default:
		return fmt.Errorf("auth_parseAlgorithm: not a recognized algorithm; expected: argon2id; got: %s", algorithm)
	}
	return nil
}

func parseVersion(version string) error {
	if version != "v=19" {
		return fmt.Errorf("auth_parseVersion: not a recognized version; expected: v=19; got: %s", version)
	}
	return nil
}

func parsePHCParams(paramString string) (*parameters, error) {
	paramArray := strings.Split(paramString, ",")
	var params parameters
	for _, param := range paramArray {
		kv := strings.Split(param, "=")
		if len(kv) != 2 {
			return nil, fmt.Errorf("auth_parsePHCParams: expected two values, got: %s", kv)
		}
		if kv[0] == "" || kv[1] == "" {
			return nil, fmt.Errorf("auth_parsePHCParams: parameters malformed: %s;%s", kv[0], kv[1])
		}
		err := parseKVPair(&params, kv)
		if err != nil {
			return nil, fmt.Errorf("auth_parsePHCParams: failed to parse parameter: %s;%s: %w", kv[0], kv[1], err)
		}
	}
	if params.memory == 0 {
		return nil, fmt.Errorf("auth_parsePHCParams: memory param not present")
	}
	if params.iterations == 0 {
		return nil, fmt.Errorf("auth_parsePHCParams: iter param not present")
	}
	if params.parallelism == 0 {
		return nil, fmt.Errorf("auth_parsePHCParams: parallelism param not present")
	}
	return &params, nil
}

func parseKVPair(p *parameters, kv []string) error {
	var err error
	switch kv[0] {
	case "m":
		p.memory, err = strconv.Atoi(kv[1])
		if err != nil {
			return fmt.Errorf("auth_parseKVPair: memory param not convertable to int: %w", err)
		}
		if p.memory != memory {
			return fmt.Errorf("auth_parseKVPair: memory param wrong; expected: %d; got: %d", memory, p.memory)
		}
	case "t":
		p.iterations, err = strconv.Atoi(kv[1])
		if err != nil {
			return fmt.Errorf("auth_parseKVPair: iterations param not convertable to int: %w", err)
		}
		if p.iterations != iterations {
			return fmt.Errorf("auth_parseKVPair: iterations wrong; expected: %d; got: %d", iterations, p.iterations)
		}
	case "p":
		p.parallelism, err = strconv.Atoi(kv[1])
		if err != nil {
			return fmt.Errorf("auth_parseKVPair: parallelism param not convertable to int: %w", err)
		}
		if p.parallelism != parallelism {
			return fmt.Errorf("auth_parseKVPair: parallelism param wrong; expected: %d; got: %d", parallelism, p.parallelism)
		}
	default:
		return fmt.Errorf("auth_parseKVPair: parameter not recognized; expected: (m,t,p); got: %s", kv[0])
	}
	return nil
}
