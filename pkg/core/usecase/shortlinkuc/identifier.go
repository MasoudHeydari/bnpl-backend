package shortlinkuc

import (
	"crypto/rand"
	"fmt"
	"math/big"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func generateCode(length int) (string, error) {
	const op = "shortlinkuc.generateCode"

	if length <= 0 {
		return "", fmt.Errorf("%s: length must be positive", op)
	}

	alphabetSize := big.NewInt(int64(len(codeAlphabet)))
	buf := make([]byte, length)

	for i := 0; i < length; i++ {
		n, err := rand.Int(rand.Reader, alphabetSize)
		if err != nil {
			return "", fmt.Errorf("%s: read random: %w", op, err)
		}

		buf[i] = codeAlphabet[n.Int64()]
	}

	return string(buf), nil
}

func parseShortLinkID(raw string) (model.ShortLinkID, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return model.ShortLinkID{}, err
	}

	return model.ShortLinkID(id), nil
}
