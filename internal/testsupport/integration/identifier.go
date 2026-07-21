package integration

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"strconv"
	"sync/atomic"
	"time"
)

var identifierCounter atomic.Uint64

func uniqueIdentifier() string {
	var random [8]byte
	if _, err := rand.Read(random[:]); err == nil {
		return hex.EncodeToString(random[:])
	}

	return strconv.Itoa(os.Getpid()) + "_" +
		strconv.FormatInt(time.Now().UnixNano(), 36) + "_" +
		strconv.FormatUint(identifierCounter.Add(1), 36)
}
